package billing

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
)

const (
	LedgerLLMCharge          = "llm_charge"
	LedgerSignupBonus        = "signup_bonus"
	LedgerRedeem             = "redeem"
	LedgerTopup              = "topup"
	LedgerAdminAdjust        = "admin_adjust"
	LedgerPaymentRecharge    = "payment_recharge"
	LedgerPaymentRefund      = "payment_refund"
	LedgerCheckinBonus       = "checkin_bonus"
	LedgerInviteBonus        = "invite_bonus"
	LedgerMembershipPurchase = "membership_purchase"
	LedgerAdminMembership    = "admin_membership"
)

var (
	ErrUsernameTaken       = errors.New("用户名已存在")
	ErrUserNotFound        = errors.New("用户不存在")
	ErrInvalidCredentials  = errors.New("用户名或密码不正确")
	ErrInvalidUsername     = errors.New("用户名需为 3-32 位字母、数字或下划线")
	ErrInvalidPassword     = errors.New("密码需为 8-64 位")
	ErrInvalidAmount       = errors.New("金额不合法")
	ErrInvalidCode         = errors.New("兑换码无效")
	ErrCodeUsed            = errors.New("兑换码已被使用")
	ErrInvalidToken        = errors.New("登录凭证无效")
	ErrTokenExpired        = errors.New("登录已过期")
	ErrTokenRevoked        = errors.New("登录凭证已失效")
	ErrAccountBanned       = errors.New("账号已被封禁")
	ErrInvalidInviteCode   = errors.New("邀请码无效")
	ErrSamePassword        = errors.New("新密码不能与旧密码相同")
	ErrAlreadyCheckedIn    = errors.New("今日已签到")
	ErrInsufficientBalance = errors.New("余额不足")
)

// Account 账号（持久化到 accounts.json，含密码哈希，绝不回显给客户端）。
type Account struct {
	ID           string    `json:"id"`
	Username     string    `json:"username"`
	PasswordHash string    `json:"password_hash"`
	BalanceFen   int64     `json:"balance_fen"`
	CreatedAt    time.Time `json:"created_at"`
	// TokenVersion 令牌版本：改密/登出后递增使旧 token 全失效；旧账号迁移时补 1。
	TokenVersion int    `json:"token_version"`
	Banned       bool   `json:"banned"`
	InviteCode   string `json:"invite_code,omitempty"`
	InvitedBy    string `json:"invited_by,omitempty"`
	// LastCheckinDay 最近签到日（Asia/Shanghai 的 YYYY-MM-DD），空表示从未签到。
	LastCheckinDay string `json:"last_checkin_day,omitempty"`
	CheckinStreak  int    `json:"checkin_streak,omitempty"`
	// MembershipPlan 会员套餐（vip30）；MembershipExpiresAt 到期时间，空/过期即非会员。
	MembershipPlan      string     `json:"membership_plan,omitempty"`
	MembershipExpiresAt *time.Time `json:"membership_expires_at,omitempty"`
}

// PublicAccount 对外账号视图（不含密码哈希）。金额单位：分。
type PublicAccount struct {
	ID                  string     `json:"id"`
	Username            string     `json:"username"`
	BalanceFen          int64      `json:"balance_fen"`
	CreatedAt           time.Time  `json:"created_at"`
	InviteCode          string     `json:"invite_code,omitempty"`
	Banned              bool       `json:"banned"`
	MembershipPlan      string     `json:"membership_plan,omitempty"`
	MembershipExpiresAt *time.Time `json:"membership_expires_at,omitempty"`
}

func (a *Account) Public() PublicAccount {
	return PublicAccount{ID: a.ID, Username: a.Username, BalanceFen: a.BalanceFen, CreatedAt: a.CreatedAt, InviteCode: a.InviteCode, Banned: a.Banned, MembershipPlan: a.MembershipPlan, MembershipExpiresAt: a.MembershipExpiresAt}
}

// RedeemCode 一次性兑换码（明文只在生成时返回一次，落盘 codes.json）。
type RedeemCode struct {
	Code      string     `json:"code"`
	AmountFen int64      `json:"amount_fen"`
	Used      bool       `json:"used"`
	UsedBy    string     `json:"used_by,omitempty"`
	UsedAt    *time.Time `json:"used_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

// LedgerEntry 一条流水（ledger.jsonl 每行一条）。DeltaFen 带符号，CostFen 为 llm_charge 的实际扣款额。
type LedgerEntry struct {
	TS               time.Time `json:"ts"`
	RequestID        string    `json:"request_id,omitempty"`
	AccountID        string    `json:"account_id"`
	Username         string    `json:"username"`
	Type             string    `json:"type"`
	Model            string    `json:"model,omitempty"`
	PromptTokens     int       `json:"prompt_tokens,omitempty"`
	CompletionTokens int       `json:"completion_tokens,omitempty"`
	CostFen          int64     `json:"cost_fen,omitempty"`
	DeltaFen         int64     `json:"delta_fen"`
	BalanceAfter     int64     `json:"balance_after"`
	OverdraftFen     int64     `json:"overdraft_fen,omitempty"`
	Note             string    `json:"note,omitempty"`
	DiscountPercent  int       `json:"discount_percent,omitempty"`
}

// Store 账号+兑换码+流水的进程内存储：单 mutex 保证扣费原子、多实例不共享（单实例部署）。
type Store struct {
	mu             sync.Mutex
	dir            string
	secret         []byte
	signupBonusFen int64
	accounts       map[string]*Account
	byUsername     map[string]string
	order          []string
	codes          map[string]*RedeemCode
	inviteByCode   map[string]string
	ledger         []LedgerEntry
	now            func() time.Time
	dummyHash      string
	announcements  []Announcement
}

// DefaultStore 全局默认存储（HTTP 接口与引擎计费共用同一实例）。
// 类型为 Backend 接口，便于 Phase 1 后续切换到 Postgres 实现。
var DefaultStore Backend

func init() {
	if config.Settings.NormalizedStorageBackend() != "file" {
		return
	}
	DefaultStore = NewDefaultStore()
}

func NewDefaultStore() *Store {
	dir, secret := "", ""
	bonus := int64(100)
	if config.Settings != nil {
		dir = config.Settings.BillingDir
		secret = config.Settings.AuthSecret
		if config.Settings.SignupBonusFen > 0 {
			bonus = int64(config.Settings.SignupBonusFen)
		}
	}
	if dir == "" {
		cwd, _ := os.Getwd()
		dir = filepath.Join(cwd, "data", "billing")
	}
	return NewStore(dir, secret, bonus)
}

func resolveSecret(dir, secret string) []byte {
	if strings.TrimSpace(secret) != "" {
		return []byte(secret)
	}
	path := filepath.Join(dir, "auth_secret")
	if data, err := os.ReadFile(path); err == nil {
		if v := strings.TrimSpace(string(data)); len(v) >= 16 {
			return []byte(v)
		}
	}
	encoded := randomHex(32)
	if err := os.WriteFile(path, []byte(encoded), 0o600); err != nil {
		log.Printf("[billing][warn] 生成 auth_secret 落盘失败 path=%s err=%v（重启后已登录 token 将失效）", path, err)
	} else {
		log.Printf("[billing][warn] AUTH_SECRET 未设置，已生成并持久化到 %s（0600），生产环境请改用环境变量注入", path)
	}
	return []byte(encoded)
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		log.Printf("[billing] 随机源读取失败: %v", err)
	}
	return hex.EncodeToString(b)
}

// NewRequestID 生成流水请求 ID（随机十六进制）。
func NewRequestID() string { return randomHex(16) }

// inviteCodeAlphabet 邀请码字符集：大写字母+数字，避开 I/L/O/0/1 等易混字符。
const inviteCodeAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

// generateInviteCodeLocked 生成唯一邀请码（8 位）；调用方须持有 mu（load 阶段除外，此时 Store 尚未发布）。
func (s *Store) generateInviteCodeLocked() string {
	for {
		raw := make([]byte, 8)
		_, _ = rand.Read(raw)
		code := make([]byte, 8)
		for i, b := range raw {
			code[i] = inviteCodeAlphabet[int(b)%len(inviteCodeAlphabet)]
		}
		candidate := string(code)
		if _, exists := s.inviteByCode[candidate]; !exists {
			return candidate
		}
	}
}

// Dir 返回账单数据目录（支付订单等同目录落盘）。
func (s *Store) Dir() string { return s.dir }

func (s *Store) accountsPath() string { return filepath.Join(s.dir, "accounts.json") }
func (s *Store) codesPath() string    { return filepath.Join(s.dir, "codes.json") }
func (s *Store) ledgerPath() string   { return filepath.Join(s.dir, "ledger.jsonl") }

func (s *Store) load() {
	s.loadAnnouncementsLocked()
	if data, err := os.ReadFile(s.accountsPath()); err == nil && len(data) > 0 {
		var payload struct {
			Accounts []*Account `json:"accounts"`
		}
		if err := json.Unmarshal(data, &payload); err == nil {
			for _, acc := range payload.Accounts {
				if acc == nil {
					continue
				}
				s.accounts[acc.ID] = acc
				s.byUsername[acc.Username] = acc.ID
				s.order = append(s.order, acc.ID)
			}
		} else {
			log.Printf("[billing][warn] accounts.json 解析失败，账号按空恢复：%v", err)
		}
	}
	// 迁移：旧账号补 token_version=1 与唯一邀请码，变更后落盘一次（旧 token 无 ver 字段将因版本不一致被拒，需重新登录）。
	migrated := false
	for _, acc := range s.accounts {
		if acc.TokenVersion <= 0 {
			acc.TokenVersion = 1
			migrated = true
		}
		if acc.InviteCode != "" {
			if _, dup := s.inviteByCode[acc.InviteCode]; dup {
				acc.InviteCode = ""
			} else {
				s.inviteByCode[acc.InviteCode] = acc.ID
			}
		}
	}
	for _, id := range s.order {
		acc, ok := s.accounts[id]
		if !ok {
			continue
		}
		if acc.InviteCode == "" {
			acc.InviteCode = s.generateInviteCodeLocked()
			s.inviteByCode[acc.InviteCode] = acc.ID
			migrated = true
		}
	}
	if migrated && len(s.accounts) > 0 {
		s.saveAccountsLocked()
	}
	if data, err := os.ReadFile(s.codesPath()); err == nil && len(data) > 0 {
		var payload struct {
			Codes []*RedeemCode `json:"codes"`
		}
		if err := json.Unmarshal(data, &payload); err == nil {
			for _, c := range payload.Codes {
				if c != nil {
					s.codes[c.Code] = c
				}
			}
		} else {
			log.Printf("[billing][warn] codes.json 解析失败，兑换码按空恢复：%v", err)
		}
	}
	f, err := os.Open(s.ledgerPath())
	if err != nil {
		return
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var entry LedgerEntry
		if err := json.Unmarshal([]byte(line), &entry); err == nil {
			s.ledger = append(s.ledger, entry)
		}
	}
}

func writeJSONAtomic(path string, v interface{}) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (s *Store) saveAccountsLocked() {
	list := make([]*Account, 0, len(s.order))
	for _, id := range s.order {
		if acc, ok := s.accounts[id]; ok {
			list = append(list, acc)
		}
	}
	payload := map[string]interface{}{"accounts": list}
	if err := writeJSONAtomic(s.accountsPath(), payload); err != nil {
		log.Printf("[billing][warn] 保存 accounts.json 失败：%v", err)
	}
}

func (s *Store) saveCodesLocked() {
	list := make([]*RedeemCode, 0, len(s.codes))
	for _, c := range s.codes {
		list = append(list, c)
	}
	payload := map[string]interface{}{"codes": list}
	if err := writeJSONAtomic(s.codesPath(), payload); err != nil {
		log.Printf("[billing][warn] 保存 codes.json 失败：%v", err)
	}
}

// applyDeltaLocked 在持有 mu 时调整余额并写流水（内存+文件追加 Sync）。
func (s *Store) applyDeltaLocked(acc *Account, delta int64, entry LedgerEntry) {
	acc.BalanceFen += delta
	if acc.BalanceFen < 0 {
		acc.BalanceFen = 0
	}
	entry.TS = s.now()
	entry.AccountID = acc.ID
	entry.Username = acc.Username
	entry.DeltaFen = delta
	entry.BalanceAfter = acc.BalanceFen
	s.ledger = append(s.ledger, entry)
	data, err := json.Marshal(entry)
	if err != nil {
		log.Printf("[billing][warn] 流水序列化失败：%v", err)
		return
	}
	f, err := os.OpenFile(s.ledgerPath(), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		log.Printf("[billing][warn] 打开 ledger.jsonl 失败：%v", err)
		return
	}
	if _, err := f.Write(append(data, byte(10))); err != nil {
		log.Printf("[billing][warn] 写 ledger.jsonl 失败：%v", err)
	}
	if err := f.Sync(); err != nil {
		log.Printf("[billing][warn] 同步 ledger.jsonl 失败：%v", err)
	}
	_ = f.Close()
}

func prices() (inputFenPer1K, outputFenPer1K float64) {
	if config.Settings != nil {
		return config.Settings.LLMPriceInputFenPer1K, config.Settings.LLMPriceOutputFenPer1K
	}
	return 0.2, 0.6
}

// CostFen 按当前配置单价计算一次调用费用（分）：向上取整，每次调用最低 1 分。
func CostFen(promptTokens, completionTokens int) int64 {
	priceIn, priceOut := prices()
	return CostFenWithPrices(promptTokens, completionTokens, priceIn, priceOut)
}

func CostFenWithPrices(promptTokens, completionTokens int, priceInFenPer1K, priceOutFenPer1K float64) int64 {
	if promptTokens < 0 {
		promptTokens = 0
	}
	if completionTokens < 0 {
		completionTokens = 0
	}
	raw := (float64(promptTokens)*priceInFenPer1K + float64(completionTokens)*priceOutFenPer1K) / 1000
	c := int64(math.Ceil(raw))
	if c < 1 {
		return 1
	}
	return c
}

// EstimateCostFen 预授权估算费用：估算输入 token 与输出上限 token 按单价计，向上取整最低 1 分。
func EstimateCostFen(estPromptTokens, maxOutputTokens int) int64 {
	return CostFen(estPromptTokens, maxOutputTokens)
}
