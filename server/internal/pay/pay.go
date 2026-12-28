package pay

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	ProviderWechat = "wechat"
	ProviderAlipay = "alipay"
	ProviderMock   = "mock"

	OrderPending = "pending"
	OrderPaid    = "paid"
	OrderClosed  = "closed"
	OrderFailed  = "failed"

	MinAmountFen int64 = 100
	MaxAmountFen int64 = 100000
)

// PresetAmounts 充值预设金额（分）。
var PresetAmounts = []int64{100, 500, 1000, 5000}

var (
	ErrOrderNotFound       = errors.New("订单不存在")
	ErrOrderExpired        = errors.New("订单已过期")
	ErrOrderNotPending     = errors.New("订单不在待支付状态")
	ErrInvalidAmount       = errors.New("金额不合法")
	ErrUnknownProvider     = errors.New("未知支付渠道")
	ErrProviderUnavailable = errors.New("支付渠道未配置")
	ErrAmountMismatch      = errors.New("回调金额与订单不一致")
	ErrMerchantMismatch    = errors.New("回调商户信息不一致")
	ErrNotifyValidation    = errors.New("回调验签或格式不合法")
)

// Order 一张充值订单，存 data/billing/orders.json。ID 同时作为各渠道的 out_trade_no。
type Order struct {
	ID              string         `json:"id"`
	AccountID       string         `json:"account_id"`
	Provider        string         `json:"provider"`
	AmountFen       int64          `json:"amount_fen"`
	Status          string         `json:"status"`
	ProviderTradeNo string         `json:"provider_trade_no,omitempty"`
	PayURL          string         `json:"pay_url,omitempty"`
	CreatedAt       time.Time      `json:"created_at"`
	PaidAt          *time.Time     `json:"paid_at,omitempty"`
	ExpiresAt       time.Time      `json:"expires_at"`
	RefundedFen     int64          `json:"refunded_fen"`
	RefundStatus    string         `json:"refund_status,omitempty"`
	RefundNo        string         `json:"refund_no,omitempty"`
	RefundedAt      *time.Time     `json:"refunded_at,omitempty"`
	Refunds         []RefundRecord `json:"refunds,omitempty"`
}

// Store 订单存储（单 mutex + orders.json 原子写）。
type Store struct {
	mu     sync.Mutex
	path   string
	orders map[string]*Order
	now    func() time.Time
}

func NewStore(dir string) *Store {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("[pay] 创建订单目录失败 dir=%s err=%v", dir, err)
	}
	s := &Store{path: filepath.Join(dir, "orders.json"), orders: make(map[string]*Order), now: time.Now}
	s.load()
	return s
}

func (s *Store) load() {
	data, err := os.ReadFile(s.path)
	if err != nil || len(data) == 0 {
		return
	}
	var payload struct {
		Orders []*Order `json:"orders"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		log.Printf("[pay][warn] orders.json 解析失败，订单按空恢复：%v", err)
		return
	}
	for _, o := range payload.Orders {
		if o != nil {
			s.orders[o.ID] = o
		}
	}
}

func (s *Store) saveLocked() {
	list := make([]*Order, 0, len(s.orders))
	for _, o := range s.orders {
		list = append(list, o)
	}
	data, err := json.MarshalIndent(map[string]interface{}{"orders": list}, "", "  ")
	if err != nil {
		log.Printf("[pay][warn] orders.json 序列化失败：%v", err)
		return
	}
	tmp := s.path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		log.Printf("[pay][warn] 保存 orders.json 失败：%v", err)
		return
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		log.Printf("[pay][warn] 保存 orders.json 失败：%v", err)
		return
	}
	_ = f.Sync()
	_ = f.Close()
	if err := os.Rename(tmp, s.path); err != nil {
		log.Printf("[pay][warn] 保存 orders.json 失败：%v", err)
	}
}

func randomID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "pay_" + hex.EncodeToString(b)
}

// Create 落库一张待支付订单。
func (s *Store) Create(accountID, provider string, amountFen int64, ttl time.Duration) *Order {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	order := &Order{
		ID:        randomID(),
		AccountID: accountID,
		Provider:  provider,
		AmountFen: amountFen,
		Status:    OrderPending,
		CreatedAt: now,
		ExpiresAt: now.Add(ttl),
	}
	s.orders[order.ID] = order
	s.saveLocked()
	cp := *order
	return &cp
}

// Get 取订单副本；待支付且已过期时惰性转 closed 并落盘。
func (s *Store) Get(id string) (*Order, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.orders[id]
	if !ok {
		return nil, false
	}
	if o.Status == OrderPending && s.now().After(o.ExpiresAt) {
		o.Status = OrderClosed
		s.saveLocked()
	}
	cp := *o
	return &cp, true
}

func (s *Store) SetPayURL(id, payURL string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if o, ok := s.orders[id]; ok {
		o.PayURL = payURL
		s.saveLocked()
	}
}

func (s *Store) MarkFailed(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if o, ok := s.orders[id]; ok && o.Status == OrderPending {
		o.Status = OrderFailed
		s.saveLocked()
	}
}

// CompletePaid 在锁内完成校验→入账→落 paid：只有第一个调用者真正入账，重复回调返回 alreadyPaid 且不重复加钱。入账失败回滚为 pending 等待重试。
func (s *Store) CompletePaid(id, tradeNo string, credit func(*Order) error) (alreadyPaid bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.orders[id]
	if !ok {
		return false, ErrOrderNotFound
	}
	if o.Status == OrderPaid {
		return true, nil
	}
	if o.Status != OrderPending {
		return false, ErrOrderNotPending
	}
	if s.now().After(o.ExpiresAt) {
		o.Status = OrderClosed
		s.saveLocked()
		return false, ErrOrderExpired
	}
	o.Status = OrderPaid
	o.ProviderTradeNo = tradeNo
	now := s.now()
	o.PaidAt = &now
	cp := *o
	if credit != nil {
		if cerr := credit(&cp); cerr != nil {
			o.Status = OrderPending
			o.ProviderTradeNo = ""
			o.PaidAt = nil
			return false, cerr
		}
	}
	s.saveLocked()
	return false, nil
}

// ProviderInfo 渠道展示信息（GET /pay/providers）。
type ProviderInfo struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Enabled bool   `json:"enabled"`
}

// Provider 支付渠道：下单生成收银台 URL；回调验签在各渠道实现上（Service 编排）。
type Provider interface {
	Info() ProviderInfo
	Enabled() bool
	CreatePayURL(ctx context.Context, order *Order, payerIP string) (string, error)
}

// CreditFunc 入账回调：把订单金额记入账号余额（流水类型由适配层固定为 payment_recharge）。
type CreditFunc func(accountID string, amountFen int64, note string) (int64, error)

// Service 支付编排：下单、查单、回调确认入账。
type Service struct {
	store     Backend
	atomic    AtomicSettlementBackend
	credit    CreditFunc
	debit     DebitFunc
	balanceOf func(string) (int64, bool)
	providers map[string]Provider
	order     []string
	ttl       time.Duration
}

func NewService(store Backend, credit CreditFunc, providers []Provider, ttl time.Duration) *Service {
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	svc := &Service{store: store, credit: credit, providers: make(map[string]Provider), ttl: ttl}
	for _, p := range providers {
		if p == nil {
			continue
		}
		info := p.Info()
		svc.providers[info.ID] = p
		svc.order = append(svc.order, info.ID)
	}
	return svc
}

// SetDebitFunc 注入退款结算扣款（api 层接 billing.DebitByAccountID）。
func (svc *Service) SetDebitFunc(fn DebitFunc) { svc.debit = fn }

// SetBalanceFunc 注入余额读取（退款前校验用）。
func (svc *Service) SetBalanceFunc(fn func(string) (int64, bool)) { svc.balanceOf = fn }

// EnableAtomicSettlement 在订单与账务共享同一数据库时启用原子结算。
// 文件 Store 等不支持该能力的后端返回 false，并继续使用注入的 credit/debit 回调。
func (svc *Service) EnableAtomicSettlement() bool {
	atomic, ok := svc.store.(AtomicSettlementBackend)
	if !ok {
		svc.atomic = nil
		return false
	}
	svc.atomic = atomic
	return true
}

func (svc *Service) AtomicSettlementEnabled() bool { return svc.atomic != nil }

func (svc *Service) Providers() []ProviderInfo {
	out := make([]ProviderInfo, 0, len(svc.order))
	for _, id := range svc.order {
		out = append(out, svc.providers[id].Info())
	}
	return out
}

// CreateOrder 校验金额与渠道可用性，落单后向渠道下单取收银台 URL；渠道失败则订单置 failed。
func (svc *Service) CreateOrder(ctx context.Context, accountID, providerID string, amountFen int64, payerIP string) (*Order, error) {
	if amountFen < MinAmountFen || amountFen > MaxAmountFen {
		return nil, ErrInvalidAmount
	}
	p, ok := svc.providers[providerID]
	if !ok {
		return nil, ErrUnknownProvider
	}
	if !p.Enabled() {
		return nil, ErrProviderUnavailable
	}
	order := svc.store.Create(accountID, providerID, amountFen, svc.ttl)
	payURL, err := p.CreatePayURL(ctx, order, payerIP)
	if err != nil {
		svc.store.MarkFailed(order.ID)
		return nil, fmt.Errorf("渠道下单失败: %w", err)
	}
	svc.store.SetPayURL(order.ID, payURL)
	order.PayURL = payURL
	return order, nil
}

// GetOwnOrder 只允许订单所属账号查单，他人视角按不存在处理。
func (svc *Service) GetOwnOrder(id, accountID string) (*Order, error) {
	o, ok := svc.store.Get(id)
	if !ok || o.AccountID != accountID {
		return nil, ErrOrderNotFound
	}
	return o, nil
}

// PaidCount 已支付订单数（管理后台统计）。
func (s *Store) PaidCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	count := 0
	for _, o := range s.orders {
		if o.Status == OrderPaid {
			count++
		}
	}
	return count
}

// PaidOrdersCount 已支付订单数（Service 转发）。
func (svc *Service) PaidOrdersCount() int { return svc.store.PaidCount() }

// HandlePaid 确认订单支付成功并入账（幂等）：已 paid 直接返回 alreadyPaid=true。
func (svc *Service) HandlePaid(orderID, tradeNo string) (bool, error) {
	if svc.atomic != nil {
		return svc.atomic.CompletePaidAtomic(orderID, tradeNo)
	}
	return svc.store.CompletePaid(orderID, tradeNo, func(o *Order) error {
		if svc.credit == nil {
			return nil
		}
		_, err := svc.credit(o.AccountID, o.AmountFen, o.Provider+":"+tradeNo)
		return err
	})
}

// MockProvider 仅本地/CI 联调的模拟渠道：下单返回站内 mock 支付路径，确认支付走 HandlePaid 同一路径入账。
type MockProvider struct{ EnabledFlag bool }

func (m *MockProvider) Info() ProviderInfo {
	return ProviderInfo{ID: ProviderMock, Label: "模拟支付（本地联调）", Enabled: m.Enabled()}
}

func (m *MockProvider) Enabled() bool { return m.EnabledFlag }

func (m *MockProvider) CreatePayURL(_ context.Context, order *Order, _ string) (string, error) {
	return "/api/v1/pay/mock/" + order.ID + "/pay", nil
}

// HandleMockPay 模拟支付成功：订单须为 mock 渠道且归属当前账号，复用 HandlePaid 入账语义。
func (svc *Service) HandleMockPay(orderID, accountID string) (*Order, bool, error) {
	o, err := svc.GetOwnOrder(orderID, accountID)
	if err != nil {
		return nil, false, err
	}
	if o.Provider != ProviderMock {
		return nil, false, ErrUnknownProvider
	}
	already, err := svc.HandlePaid(orderID, "MOCK-"+orderID)
	if err != nil {
		return nil, false, err
	}
	updated, _ := svc.store.Get(orderID)
	return updated, already, nil
}
