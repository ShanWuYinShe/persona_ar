package pay

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"sort"
	"time"
)

const (
	RefundProcessing = "processing"
	RefundSuccess    = "success"
	RefundFailed     = "failed"
)

var (
	ErrAlreadyRefunded              = errors.New("订单已全额退款")
	ErrRefundInProgress             = errors.New("订单有退款正在处理中")
	ErrInsufficientBalanceForRefund = errors.New("账号余额不足以退款")
	ErrRefundNotFound               = errors.New("退款记录不存在")
	ErrRefundNotPending             = errors.New("退款不在处理中状态")
	ErrProviderRefundFailed         = errors.New("渠道退款失败")
)

// RefundRecord 一笔退款（整单或部分）记录，随订单一并持久化在 orders.json。
type RefundRecord struct {
	RefundNo         string     `json:"refund_no"`
	AmountFen        int64      `json:"amount_fen"`
	Status           string     `json:"status"`
	Reason           string     `json:"reason,omitempty"`
	FailureReason    string     `json:"failure_reason,omitempty"`
	ProviderRefundNo string     `json:"provider_refund_no,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	FinishedAt       *time.Time `json:"finished_at,omitempty"`
}

// RefundOutcome 渠道退款调用结果。Status 取 processing/success/failed/already_refunded。
type RefundOutcome struct {
	Status           string
	ProviderRefundNo string
	Message          string
}

// RefundProvider 可退款渠道（在 Provider 之外实现）。
type RefundProvider interface {
	Refund(ctx context.Context, order *Order, rec *RefundRecord, reason string) (RefundOutcome, error)
}

// DebitFunc 退款结算扣款回调（适配层固定 ledger type=payment_refund）。
type DebitFunc func(accountID string, amountFen int64, note string) (int64, error)

func newRefundNo() string {
	b := make([]byte, 10)
	_, _ = rand.Read(b)
	return "rf_" + hex.EncodeToString(b)
}

func pendingRefundSum(o *Order) int64 {
	var sum int64
	for _, r := range o.Refunds {
		if r.Status == RefundProcessing {
			sum += r.AmountFen
		}
	}
	return sum
}

// RefundableAmount 当前仍可退金额（总额 − 已结算 − 处理中预留）。
func RefundableAmount(o *Order) int64 {
	return o.AmountFen - o.RefundedFen - pendingRefundSum(o)
}

// AppendRefund 在锁内复核退款资格（已付/未全额退/无处理中/金额不超剩余可退）后落一笔 processing 记录，防并发超退。
func (s *Store) AppendRefund(orderID string, rec RefundRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.orders[orderID]
	if !ok {
		return ErrOrderNotFound
	}
	if o.Status != OrderPaid {
		return ErrOrderNotPending
	}
	if o.RefundedFen >= o.AmountFen {
		return ErrAlreadyRefunded
	}
	if pendingRefundSum(o) > 0 {
		return ErrRefundInProgress
	}
	if rec.AmountFen <= 0 || rec.AmountFen > o.AmountFen-o.RefundedFen {
		return ErrInvalidAmount
	}
	for _, existing := range o.Refunds {
		if existing.RefundNo == rec.RefundNo {
			return fmt.Errorf("退款号重复: %s", rec.RefundNo)
		}
	}
	o.Refunds = append(o.Refunds, rec)
	o.RefundNo = rec.RefundNo
	o.RefundStatus = rec.Status
	s.saveLocked()
	return nil
}

// FindRefund 按订单号+退款号查记录副本。
func (s *Store) FindRefund(orderID, refundNo string) (*Order, *RefundRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.orders[orderID]
	if !ok {
		return nil, nil, false
	}
	for i := range o.Refunds {
		if o.Refunds[i].RefundNo == refundNo {
			orderCopy := *o
			recCopy := o.Refunds[i]
			return &orderCopy, &recCopy, true
		}
	}
	return nil, nil, false
}

// FindRefundByNo 按退款号全局查（支付宝退款通知只有 out_biz_no 时用）。
func (s *Store) FindRefundByNo(refundNo string) (*Order, *RefundRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range s.orders {
		for i := range o.Refunds {
			if o.Refunds[i].RefundNo == refundNo {
				orderCopy := *o
				recCopy := o.Refunds[i]
				return &orderCopy, &recCopy, true
			}
		}
	}
	return nil, nil, false
}

// CompleteRefund 在锁内结算一笔 processing 退款：先扣款（失败回滚保持 processing 等重试），成功才累计已退金额并落盘。
func (s *Store) CompleteRefund(orderID, refundNo, providerRefundNo string, debit func(*Order, *RefundRecord) error) (alreadySettled bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.orders[orderID]
	if !ok {
		return false, ErrOrderNotFound
	}
	idx := -1
	for i := range o.Refunds {
		if o.Refunds[i].RefundNo == refundNo {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false, ErrRefundNotFound
	}
	rec := &o.Refunds[idx]
	if rec.Status == RefundSuccess {
		return true, nil
	}
	if rec.Status != RefundProcessing {
		return false, ErrRefundNotPending
	}
	orderCopy := *o
	recCopy := *rec
	if debit != nil {
		if derr := debit(&orderCopy, &recCopy); derr != nil {
			return false, derr
		}
	}
	now := s.now()
	rec.Status = RefundSuccess
	rec.ProviderRefundNo = providerRefundNo
	rec.FinishedAt = &now
	o.RefundedFen += rec.AmountFen
	o.RefundedAt = &now
	o.RefundStatus = RefundSuccess
	o.RefundNo = rec.RefundNo
	s.saveLocked()
	return false, nil
}

// MarkRefundFailed 把 processing 退款标记失败（已成功的不回退），不扣款。
func (s *Store) MarkRefundFailed(orderID, refundNo, reason string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.orders[orderID]
	if !ok {
		return false
	}
	for i := range o.Refunds {
		if o.Refunds[i].RefundNo != refundNo {
			continue
		}
		if o.Refunds[i].Status != RefundProcessing {
			return false
		}
		o.Refunds[i].Status = RefundFailed
		o.Refunds[i].FailureReason = reason
		now := s.now()
		o.Refunds[i].FinishedAt = &now
		o.RefundStatus = RefundFailed
		o.RefundNo = refundNo
		s.saveLocked()
		return true
	}
	return false
}

// AllOrders 返回全部订单副本（对账用）。
func (s *Store) AllOrders() []Order {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Order, 0, len(s.orders))
	for _, o := range s.orders {
		cp := *o
		out = append(out, cp)
	}
	return out
}

// RefundListItem 退款列表行（管理后台）。
type RefundListItem struct {
	OrderID          string
	AccountID        string
	Provider         string
	RefundNo         string
	AmountFen        int64
	Status           string
	Reason           string
	FailureReason    string
	ProviderRefundNo string
	CreatedAt        time.Time
	FinishedAt       *time.Time
}

// ListRefunds 跨订单汇总退款记录，按创建时间倒序取 limit 条。
func (s *Store) ListRefunds(limit int) []RefundListItem {
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	s.mu.Lock()
	items := make([]RefundListItem, 0)
	for _, o := range s.orders {
		for _, r := range o.Refunds {
			items = append(items, RefundListItem{OrderID: o.ID, AccountID: o.AccountID, Provider: o.Provider, RefundNo: r.RefundNo, AmountFen: r.AmountFen, Status: r.Status, Reason: r.Reason, FailureReason: r.FailureReason, ProviderRefundNo: r.ProviderRefundNo, CreatedAt: r.CreatedAt, FinishedAt: r.FinishedAt})
		}
	}
	s.mu.Unlock()
	sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt.After(items[j].CreatedAt) })
	if len(items) > limit {
		items = items[:limit]
	}
	return items
}

// RefundResult 管理退款发起结果。
type RefundResult struct {
	RefundNo   string
	OrderID    string
	AmountFen  int64
	Status     string
	BalanceFen int64
}

func (svc *Service) balanceNow(accountID string) int64 {
	if svc.balanceOf == nil {
		return 0
	}
	b, _ := svc.balanceOf(accountID)
	return b
}

// SettleRefund 结算一笔退款（扣款+累计已退），幂等：已结算直接返回 already=true。
func (svc *Service) SettleRefund(orderID, refundNo, providerRefundNo string) (bool, error) {
	if svc.atomic != nil {
		return svc.atomic.CompleteRefundAtomic(orderID, refundNo, providerRefundNo)
	}
	return svc.store.CompleteRefund(orderID, refundNo, providerRefundNo, func(o *Order, rec *RefundRecord) error {
		if svc.debit == nil {
			return nil
		}
		_, err := svc.debit(o.AccountID, rec.AmountFen, o.Provider+":"+providerRefundNo+":"+refundNo)
		return err
	})
}

// CreateRefund 管理端发起退款：守卫（已付/未全额/无处理中/金额/余额）→ 落 processing 记录 → 渠道退款 → 同步成功立即结算、处理中等待回调、失败标记 failed 不扣款。
func (svc *Service) CreateRefund(ctx context.Context, orderID string, amountFen int64, hasAmount bool, reason string) (*RefundResult, error) {
	o, ok := svc.store.Get(orderID)
	if !ok {
		return nil, ErrOrderNotFound
	}
	if o.Status != OrderPaid {
		return nil, ErrOrderNotPending
	}
	if o.RefundedFen >= o.AmountFen {
		return nil, ErrAlreadyRefunded
	}
	if pendingRefundSum(o) > 0 {
		return nil, ErrRefundInProgress
	}
	amount := amountFen
	if !hasAmount {
		amount = o.AmountFen - o.RefundedFen
	}
	if amount <= 0 || amount > o.AmountFen-o.RefundedFen {
		return nil, ErrInvalidAmount
	}
	if svc.balanceOf != nil {
		bal, exists := svc.balanceOf(o.AccountID)
		if !exists || bal < amount {
			return nil, ErrInsufficientBalanceForRefund
		}
	}
	p, ok := svc.providers[o.Provider]
	if !ok {
		return nil, ErrUnknownProvider
	}
	rp, isRefundProvider := p.(RefundProvider)
	if !isRefundProvider || !p.Enabled() {
		return nil, ErrProviderUnavailable
	}
	rec := RefundRecord{RefundNo: newRefundNo(), AmountFen: amount, Status: RefundProcessing, Reason: reason, CreatedAt: time.Now()}
	if err := svc.store.AppendRefund(orderID, rec); err != nil {
		return nil, err
	}
	outcome, err := rp.Refund(ctx, o, &rec, reason)
	if err != nil {
		svc.store.MarkRefundFailed(orderID, rec.RefundNo, err.Error())
		return nil, fmt.Errorf("%w: %v", ErrProviderRefundFailed, err)
	}
	switch outcome.Status {
	case RefundSuccess, "already_refunded":
		if _, serr := svc.SettleRefund(orderID, rec.RefundNo, outcome.ProviderRefundNo); serr != nil {
			log.Printf("[pay][warn] 退款同步成功但结算暂未完成 order=%s refund_no=%s err=%v", orderID, rec.RefundNo, serr)
			return &RefundResult{RefundNo: rec.RefundNo, OrderID: orderID, AmountFen: amount, Status: RefundProcessing, BalanceFen: svc.balanceNow(o.AccountID)}, nil
		}
		return &RefundResult{RefundNo: rec.RefundNo, OrderID: orderID, AmountFen: amount, Status: RefundSuccess, BalanceFen: svc.balanceNow(o.AccountID)}, nil
	case RefundProcessing:
		return &RefundResult{RefundNo: rec.RefundNo, OrderID: orderID, AmountFen: amount, Status: RefundProcessing, BalanceFen: svc.balanceNow(o.AccountID)}, nil
	default:
		svc.store.MarkRefundFailed(orderID, rec.RefundNo, outcome.Message)
		return nil, fmt.Errorf("%w: %s", ErrProviderRefundFailed, outcome.Message)
	}
}

// AllOrders 返回全部订单副本（对账用，Service 转发）。
func (svc *Service) AllOrders() []Order { return svc.store.AllOrders() }

// ListRefunds 最近退款记录（Service 转发）。
func (svc *Service) ListRefunds(limit int) []RefundListItem { return svc.store.ListRefunds(limit) }

// GetOrderAny 按 ID 查订单（管理员查单用，不校验归属）。
func (svc *Service) GetOrderAny(id string) (*Order, bool) { return svc.store.Get(id) }

// Refund Mock 渠道即时成功。
func (m *MockProvider) Refund(_ context.Context, _ *Order, rec *RefundRecord, _ string) (RefundOutcome, error) {
	if !m.Enabled() {
		return RefundOutcome{}, ErrProviderUnavailable
	}
	return RefundOutcome{Status: RefundSuccess, ProviderRefundNo: "MOCKR-" + rec.RefundNo}, nil
}

var shanghaiLocForRecon = func() *time.Location {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return time.FixedZone("Asia/Shanghai", 8*3600)
	}
	return loc
}()

func shanghaiDayOf(t time.Time) string {
	return t.In(shanghaiLocForRecon).Format("2006-01-02")
}

// ReconciliationResult 订单侧对账汇总（按 Asia/Shanghai 自然日）。
type ReconciliationResult struct {
	Date              string
	PaidOrders        int
	RefundedOrders    int
	PaidAmountFen     int64
	RefundedAmountFen int64
	NetAmountFen      int64
}

// Reconciliation 按订单 paid_at 与退款完成时间当日统计（与 ledger 比对在 API 层完成）。
func (svc *Service) Reconciliation(date string) ReconciliationResult {
	res := ReconciliationResult{Date: date}
	for _, o := range svc.store.AllOrders() {
		if o.PaidAt != nil && shanghaiDayOf(*o.PaidAt) == date {
			res.PaidOrders++
			res.PaidAmountFen += o.AmountFen
		}
		refundedToday := false
		for _, r := range o.Refunds {
			if r.Status == RefundSuccess && r.FinishedAt != nil && shanghaiDayOf(*r.FinishedAt) == date {
				res.RefundedAmountFen += r.AmountFen
				refundedToday = true
			}
		}
		if refundedToday {
			res.RefundedOrders++
		}
	}
	res.NetAmountFen = res.PaidAmountFen - res.RefundedAmountFen
	return res
}
