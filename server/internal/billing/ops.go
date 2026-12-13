package billing

import (
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// NewStore 在 dir 下建存储：解析/生成 HMAC 密钥，并从 accounts/codes/ledger 文件恢复状态。
// 文件读写失败只记日志不阻断启动（内存态继续服务，落盘错误会持续 warn）。
func NewStore(dir, secret string, signupBonusFen int64) *Store {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("[billing] 创建数据目录失败 dir=%s err=%v", dir, err)
	}
	s := &Store{
		dir:            dir,
		secret:         resolveSecret(dir, secret),
		signupBonusFen: signupBonusFen,
		accounts:       make(map[string]*Account),
		byUsername:     make(map[string]string),
		codes:          make(map[string]*RedeemCode),
		now:            time.Now,
	}
	s.load()
	// 未知用户名登录时也要走一次 bcrypt 比较，避免用响应耗时枚举用户名是否存在。
	if h, err := bcrypt.GenerateFromPassword([]byte(randomHex(16)), bcrypt.DefaultCost); err == nil {
		s.dummyHash = string(h)
	}
	return s
}

// Register 注册新账号并赠送注册金，返回账号副本与登录 token。重名返回 ErrUsernameTaken。
func (s *Store) Register(username, password string) (*Account, string, error) {
	if err := ValidateUsername(username); err != nil {
		return nil, "", err
	}
	if err := ValidatePassword(password); err != nil {
		return nil, "", err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, "", fmt.Errorf("密码哈希失败: %w", err)
	}
	s.mu.Lock()
	if _, exists := s.byUsername[username]; exists {
		s.mu.Unlock()
		return nil, "", ErrUsernameTaken
	}
	acc := &Account{
		ID:           "acct_" + randomHex(8),
		Username:     username,
		PasswordHash: string(hash),
		CreatedAt:    s.now(),
	}
	s.accounts[acc.ID] = acc
	s.byUsername[username] = acc.ID
	s.order = append(s.order, acc.ID)
	if s.signupBonusFen > 0 {
		s.applyDeltaLocked(acc, s.signupBonusFen, LedgerEntry{Type: LedgerSignupBonus})
	}
	s.saveAccountsLocked()
	copied := *acc
	s.mu.Unlock()
	return &copied, s.IssueToken(&copied), nil
}

// Authenticate 校验密码并签发新 token；用户不存在与密码错误返回同一错误，防枚举。
func (s *Store) Authenticate(username, password string) (*Account, string, error) {
	s.mu.Lock()
	id, exists := s.byUsername[username]
	var hash string
	var copied Account
	if exists {
		if acc, ok := s.accounts[id]; ok {
			hash = acc.PasswordHash
			copied = *acc
		} else {
			exists = false
		}
	}
	s.mu.Unlock()
	if !exists {
		if s.dummyHash != "" {
			_ = bcrypt.CompareHashAndPassword([]byte(s.dummyHash), []byte(password))
		}
		return nil, "", ErrInvalidCredentials
	}
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)); err != nil {
		return nil, "", ErrInvalidCredentials
	}
	return &copied, s.IssueToken(&copied), nil
}

func (s *Store) AccountByID(id string) (*Account, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	acc, ok := s.accounts[id]
	if !ok {
		return nil, false
	}
	copied := *acc
	return &copied, true
}

func (s *Store) AccountByUsername(username string) (*Account, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.byUsername[username]
	if !ok {
		return nil, false
	}
	acc, ok := s.accounts[id]
	if !ok {
		return nil, false
	}
	copied := *acc
	return &copied, true
}

// Balance 读取账号当前余额（分）。
func (s *Store) Balance(accountID string) (int64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	acc, ok := s.accounts[accountID]
	if !ok {
		return 0, false
	}
	return acc.BalanceFen, true
}

// CheckAfford 判断余额是否足以承担预授权估算成本。
func (s *Store) CheckAfford(accountID string, estCostFen int64) (balance int64, ok bool) {
	balance, exists := s.Balance(accountID)
	if !exists {
		return 0, false
	}
	return balance, balance >= estCostFen
}

// ListUsers 按注册顺序返回账号列表（limit<=0 回退 50，上限 1000）。
func (s *Store) ListUsers(limit int) []PublicAccount {
	if limit <= 0 {
		limit = 50
	}
	if limit > 1000 {
		limit = 1000
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]PublicAccount, 0, limit)
	for _, id := range s.order {
		if len(out) >= limit {
			break
		}
		if acc, ok := s.accounts[id]; ok {
			out = append(out, acc.Public())
		}
	}
	return out
}

// TopUp 管理端加余额并写流水。
func (s *Store) TopUp(username string, amountFen int64, note string) (*Account, error) {
	if amountFen <= 0 {
		return nil, ErrInvalidAmount
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.byUsername[username]
	if !ok {
		return nil, ErrUserNotFound
	}
	acc := s.accounts[id]
	s.applyDeltaLocked(acc, amountFen, LedgerEntry{Type: LedgerTopup, Note: note})
	s.saveAccountsLocked()
	copied := *acc
	return &copied, nil
}

// SetBalance 管理端把余额设为指定值（对账纠错），差额写 admin_adjust 流水。
func (s *Store) SetBalance(username string, balanceFen int64) (*Account, error) {
	if balanceFen < 0 {
		return nil, ErrInvalidAmount
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.byUsername[username]
	if !ok {
		return nil, ErrUserNotFound
	}
	acc := s.accounts[id]
	delta := balanceFen - acc.BalanceFen
	if delta != 0 {
		s.applyDeltaLocked(acc, delta, LedgerEntry{Type: LedgerAdminAdjust})
		s.saveAccountsLocked()
	}
	copied := *acc
	return &copied, nil
}

// CreateCodes 生成 count 张指定面额兑换码，返回明文码（仅此一次回显）。
func (s *Store) CreateCodes(amountFen int64, count int) ([]string, error) {
	if amountFen <= 0 || count < 1 || count > 1000 {
		return nil, ErrInvalidAmount
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, count)
	for len(out) < count {
		code := "BILL-" + strings.ToUpper(randomHex(12))
		if _, exists := s.codes[code]; exists {
			continue
		}
		s.codes[code] = &RedeemCode{Code: code, AmountFen: amountFen, CreatedAt: s.now()}
		out = append(out, code)
	}
	s.saveCodesLocked()
	return out, nil
}

// Redeem 核销兑换码并入账（一次性，已用返回 ErrCodeUsed），返回新余额。兑换码本身不写入流水备注。
func (s *Store) Redeem(accountID, code string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	redeem, ok := s.codes[strings.TrimSpace(code)]
	if !ok {
		return 0, ErrInvalidCode
	}
	if redeem.Used {
		return 0, ErrCodeUsed
	}
	acc, ok := s.accounts[accountID]
	if !ok {
		return 0, ErrUserNotFound
	}
	now := s.now()
	redeem.Used = true
	redeem.UsedBy = accountID
	redeem.UsedAt = &now
	s.saveCodesLocked()
	s.applyDeltaLocked(acc, redeem.AmountFen, LedgerEntry{Type: LedgerRedeem})
	s.saveAccountsLocked()
	return acc.BalanceFen, nil
}

// CreditByAccountID 按账号 ID 入账一笔指定类型流水（支付回调入账用），返回新余额。
func (s *Store) CreditByAccountID(accountID string, amountFen int64, ledgerType, note string) (int64, error) {
	if amountFen <= 0 {
		return 0, ErrInvalidAmount
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	acc, ok := s.accounts[accountID]
	if !ok {
		return 0, ErrUserNotFound
	}
	s.applyDeltaLocked(acc, amountFen, LedgerEntry{Type: ledgerType, Note: note})
	s.saveAccountsLocked()
	return acc.BalanceFen, nil
}

// SettleLLMCharge 按真实 token 用量结算一次外部 LLM 调用：费用向上取整、最低 1 分；余额不足时只扣到 0，差额记 overdraft_fen 并 warn。
func (s *Store) SettleLLMCharge(accountID, requestID, model string, promptTokens, completionTokens int) (chargedFen, balanceAfter, overdraftFen int64, err error) {
	cost := CostFen(promptTokens, completionTokens)
	s.mu.Lock()
	defer s.mu.Unlock()
	acc, ok := s.accounts[accountID]
	if !ok {
		return 0, 0, 0, ErrUserNotFound
	}
	chargedFen = cost
	if chargedFen > acc.BalanceFen {
		chargedFen = acc.BalanceFen
	}
	if chargedFen < 0 {
		chargedFen = 0
	}
	overdraftFen = cost - chargedFen
	s.applyDeltaLocked(acc, -chargedFen, LedgerEntry{
		Type:             LedgerLLMCharge,
		RequestID:        requestID,
		Model:            model,
		PromptTokens:     promptTokens,
		CompletionTokens: completionTokens,
		CostFen:          chargedFen,
		OverdraftFen:     overdraftFen,
	})
	s.saveAccountsLocked()
	if overdraftFen > 0 {
		log.Printf("[billing][warn] 账号 %s 结算透支 overdraft_fen=%d model=%s request_id=%s", acc.Username, overdraftFen, model, requestID)
	}
	return chargedFen, acc.BalanceFen, overdraftFen, nil
}

// LedgerByUsername 返回流水（时间顺序，取最后 limit 条；username 为空时不过滤）。
func (s *Store) LedgerByUsername(username string, limit int) []LedgerEntry {
	if limit <= 0 {
		limit = 100
	}
	if limit > 1000 {
		limit = 1000
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	filtered := make([]LedgerEntry, 0)
	for _, e := range s.ledger {
		if username == "" || e.Username == username {
			filtered = append(filtered, e)
		}
	}
	if len(filtered) > limit {
		filtered = filtered[len(filtered)-limit:]
	}
	return filtered
}

// UsageToday 返回账号今日（UTC）LLM 调用次数与总扣款（分）。
func (s *Store) UsageToday(accountID string) (calls int, costFen int64) {
	today := s.now().UTC().Format("2006-01-02")
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.ledger {
		if e.AccountID == accountID && e.Type == LedgerLLMCharge && e.TS.UTC().Format("2006-01-02") == today {
			calls++
			costFen += e.CostFen
		}
	}
	return calls, costFen
}
