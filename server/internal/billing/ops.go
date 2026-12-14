package billing

import (
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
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
		inviteByCode:   make(map[string]string),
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
	return s.RegisterWithInvite(username, password, "")
}

// RegisterWithInvite 同 Register，额外处理邀请码：有效邀请码时新用户得见面礼、邀请人得返利（各一条 invite_bonus 流水）；无效码返回 ErrInvalidInviteCode 且不建号。邀请码大小写不敏感。
func (s *Store) RegisterWithInvite(username, password, inviteCode string) (*Account, string, error) {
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
	code := strings.ToUpper(strings.TrimSpace(inviteCode))
	s.mu.Lock()
	if _, exists := s.byUsername[username]; exists {
		s.mu.Unlock()
		return nil, "", ErrUsernameTaken
	}
	var inviter *Account
	if code != "" {
		inviterID, ok := s.inviteByCode[code]
		if !ok {
			s.mu.Unlock()
			return nil, "", ErrInvalidInviteCode
		}
		inviter = s.accounts[inviterID]
	}
	acc := &Account{
		ID:           "acct_" + randomHex(8),
		Username:     username,
		PasswordHash: string(hash),
		CreatedAt:    s.now(),
		TokenVersion: 1,
	}
	acc.InviteCode = s.generateInviteCodeLocked()
	if inviter != nil {
		acc.InvitedBy = inviter.ID
	}
	s.accounts[acc.ID] = acc
	s.byUsername[username] = acc.ID
	s.order = append(s.order, acc.ID)
	s.inviteByCode[acc.InviteCode] = acc.ID
	if s.signupBonusFen > 0 {
		s.applyDeltaLocked(acc, s.signupBonusFen, LedgerEntry{Type: LedgerSignupBonus})
	}
	if inviter != nil {
		if welcome := inviteWelcomeFen(); welcome > 0 {
			s.applyDeltaLocked(acc, welcome, LedgerEntry{Type: LedgerInviteBonus, Note: "invited_by:" + inviter.Username})
		}
		if bonus := inviteBonusFen(); bonus > 0 {
			s.applyDeltaLocked(inviter, bonus, LedgerEntry{Type: LedgerInviteBonus, Note: "invitee:" + username})
		}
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
	if copied.Banned {
		return nil, "", ErrAccountBanned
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

// CheckAfford 判断余额是否足以承担预授权估算成本；会员按折后价校验，与结算口径一致。
func (s *Store) CheckAfford(accountID string, estCostFen int64) (balance int64, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	acc, exists := s.accounts[accountID]
	if !exists {
		return 0, false
	}
	cost := estCostFen
	if acc.MembershipActive(s.now()) {
		cost = DiscountFen(cost, VIPDiscountPercent())
	}
	return acc.BalanceFen, acc.BalanceFen >= cost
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
	discountPercent := 0
	s.mu.Lock()
	defer s.mu.Unlock()
	acc, ok := s.accounts[accountID]
	if !ok {
		return 0, 0, 0, ErrUserNotFound
	}
	if acc.MembershipActive(s.now()) {
		discountPercent = VIPDiscountPercent()
		cost = DiscountFen(cost, discountPercent)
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
		DiscountPercent:  discountPercent,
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

func inviteBonusFen() int64 {
	if config.Settings != nil && config.Settings.InviteBonusFen > 0 {
		return int64(config.Settings.InviteBonusFen)
	}
	return 100
}

func inviteWelcomeFen() int64 {
	if config.Settings != nil && config.Settings.InviteWelcomeFen > 0 {
		return int64(config.Settings.InviteWelcomeFen)
	}
	return 50
}

func checkinBonusFen() int64 {
	if config.Settings != nil && config.Settings.CheckinBonusFen > 0 {
		return int64(config.Settings.CheckinBonusFen)
	}
	return 10
}

var shanghaiLoc = func() *time.Location {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return time.FixedZone("Asia/Shanghai", 8*3600)
	}
	return loc
}()

func shanghaiDay(t time.Time) string {
	return t.In(shanghaiLoc).Format("2006-01-02")
}

// ChangePassword 校验旧密码并换新密码：成功后 token_version++ 使全部旧 token 失效，返回新 token。
func (s *Store) ChangePassword(accountID, oldPassword, newPassword string) (string, error) {
	if err := ValidatePassword(newPassword); err != nil {
		return "", err
	}
	s.mu.Lock()
	acc, ok := s.accounts[accountID]
	if !ok {
		s.mu.Unlock()
		return "", ErrUserNotFound
	}
	hash := acc.PasswordHash
	banned := acc.Banned
	s.mu.Unlock()
	if banned {
		return "", ErrAccountBanned
	}
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(oldPassword)); err != nil {
		return "", ErrInvalidCredentials
	}
	if newPassword == oldPassword {
		return "", ErrSamePassword
	}
	newHash, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("密码哈希失败: %w", err)
	}
	s.mu.Lock()
	acc = s.accounts[accountID]
	if acc == nil {
		s.mu.Unlock()
		return "", ErrUserNotFound
	}
	acc.PasswordHash = string(newHash)
	if acc.TokenVersion <= 0 {
		acc.TokenVersion = 1
	}
	acc.TokenVersion++
	s.saveAccountsLocked()
	copied := *acc
	s.mu.Unlock()
	return s.IssueToken(&copied), nil
}

// BumpTokenVersion 登出：递增 token_version 使当前及全部旧 token 失效。
func (s *Store) BumpTokenVersion(accountID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	acc, ok := s.accounts[accountID]
	if !ok {
		return ErrUserNotFound
	}
	if acc.TokenVersion <= 0 {
		acc.TokenVersion = 1
	}
	acc.TokenVersion++
	s.saveAccountsLocked()
	return nil
}

// SetBanned 管理端封禁/解封：封禁不递增 token_version，解封后原有未过期 token 自动恢复可用。
func (s *Store) SetBanned(username string, banned bool) (*Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.byUsername[username]
	if !ok {
		return nil, ErrUserNotFound
	}
	acc := s.accounts[id]
	acc.Banned = banned
	s.saveAccountsLocked()
	copied := *acc
	return &copied, nil
}

// CheckinResult 签到结果。
type CheckinResult struct {
	AmountFen        int64
	Streak           int
	BalanceFen       int64
	AlreadyCheckedIn bool
}

// CheckinStreak 计算展示用连续签到天数与今日状态：最近签到在今日或昨日才保留 streak，否则清零展示。
func (s *Store) CheckinStreak(accountID string) (checkedToday bool, streak int, todayAmountFen int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	acc, ok := s.accounts[accountID]
	if !ok || acc.LastCheckinDay == "" {
		return false, 0, 0
	}
	now := s.now()
	today := shanghaiDay(now)
	yesterday := shanghaiDay(now.AddDate(0, 0, -1))
	if acc.LastCheckinDay == today {
		return true, acc.CheckinStreak, checkinBonusFen()
	}
	if acc.LastCheckinDay == yesterday {
		return false, acc.CheckinStreak, 0
	}
	return false, 0, 0
}

// Checkin 每日签到（Asia/Shanghai 日界）：今日未签到则入账奖励并更新 streak（断签重置为 1）；重复签到回 ErrAlreadyCheckedIn 与当前状态。
func (s *Store) Checkin(accountID string) (*CheckinResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	acc, ok := s.accounts[accountID]
	if !ok {
		return nil, ErrUserNotFound
	}
	if acc.Banned {
		return nil, ErrAccountBanned
	}
	now := s.now()
	today := shanghaiDay(now)
	if acc.LastCheckinDay == today {
		return &CheckinResult{Streak: acc.CheckinStreak, BalanceFen: acc.BalanceFen, AlreadyCheckedIn: true}, ErrAlreadyCheckedIn
	}
	yesterday := shanghaiDay(now.AddDate(0, 0, -1))
	streak := 1
	if acc.LastCheckinDay == yesterday && acc.CheckinStreak > 0 {
		streak = acc.CheckinStreak + 1
	}
	amount := checkinBonusFen()
	acc.LastCheckinDay = today
	acc.CheckinStreak = streak
	s.applyDeltaLocked(acc, amount, LedgerEntry{Type: LedgerCheckinBonus})
	s.saveAccountsLocked()
	return &CheckinResult{AmountFen: amount, Streak: streak, BalanceFen: acc.BalanceFen}, nil
}

// LedgerForAccount 分页查本人流水：时间倒序，before 非空时只取 ts 早于游标的条目，type 为空/all 时不过滤。
func (s *Store) LedgerForAccount(accountID, typeFilter string, before *time.Time, limit int) ([]LedgerEntry, bool) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]LedgerEntry, 0, limit)
	for i := len(s.ledger) - 1; i >= 0; i-- {
		e := s.ledger[i]
		if e.AccountID != accountID {
			continue
		}
		if typeFilter != "" && typeFilter != "all" && e.Type != typeFilter {
			continue
		}
		if before != nil && !e.TS.Before(*before) {
			continue
		}
		if len(out) >= limit {
			return out, true
		}
		out = append(out, e)
	}
	return out, false
}

// SummaryStats 管理后台总览：用户数、总余额、支付充值总额（payment_recharge 入账合计）。
func (s *Store) SummaryStats() (users int, totalBalanceFen, revenueFen int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	users = len(s.order)
	for _, acc := range s.accounts {
		totalBalanceFen += acc.BalanceFen
	}
	for _, e := range s.ledger {
		if e.Type == LedgerPaymentRecharge {
			revenueFen += e.DeltaFen
		}
	}
	return users, totalBalanceFen, revenueFen
}

// DebitByAccountID 按账号 ID 扣减一笔指定类型流水（退款结算用）：余额不足回 ErrInsufficientBalance 且不扣款。
func (s *Store) DebitByAccountID(accountID string, amountFen int64, ledgerType, note string) (int64, error) {
	if amountFen <= 0 {
		return 0, ErrInvalidAmount
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	acc, ok := s.accounts[accountID]
	if !ok {
		return 0, ErrUserNotFound
	}
	if acc.BalanceFen < amountFen {
		return acc.BalanceFen, ErrInsufficientBalance
	}
	s.applyDeltaLocked(acc, -amountFen, LedgerEntry{Type: ledgerType, Note: note})
	s.saveAccountsLocked()
	return acc.BalanceFen, nil
}

// LedgerDaySums 按 Asia/Shanghai 自然日汇总支付充值与退款流水（对账比对用）：refund 返回正数金额。
func (s *Store) LedgerDaySums(day string) (paymentFen, refundFen int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.ledger {
		if shanghaiDay(e.TS) != day {
			continue
		}
		if e.Type == LedgerPaymentRecharge {
			paymentFen += e.DeltaFen
		} else if e.Type == LedgerPaymentRefund {
			refundFen += -e.DeltaFen
		}
	}
	return paymentFen, refundFen
}

// LedgerNotesOnDay 返回某日（Asia/Shanghai）某类型流水的 note 列表（对账差异定位用）。
func (s *Store) LedgerNotesOnDay(ledgerType, day string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []string{}
	for _, e := range s.ledger {
		if e.Type == ledgerType && shanghaiDay(e.TS) == day {
			out = append(out, e.Note)
		}
	}
	return out
}
