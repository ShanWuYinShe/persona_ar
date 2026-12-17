package pgstore

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/crypto/bcrypt"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
)

const accountSelectCols = `id, username, password_hash, balance_fen, created_at, token_version, banned,
	COALESCE(invite_code, ''), COALESCE(invited_by, ''), COALESCE(last_checkin_day, ''),
	COALESCE(checkin_streak, 0), COALESCE(membership_plan, ''), membership_expires_at`

type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func scanAccount(row pgx.Row) (*billing.Account, error) {
	var a billing.Account
	err := row.Scan(&a.ID, &a.Username, &a.PasswordHash, &a.BalanceFen, &a.CreatedAt, &a.TokenVersion, &a.Banned,
		&a.InviteCode, &a.InvitedBy, &a.LastCheckinDay, &a.CheckinStreak, &a.MembershipPlan, &a.MembershipExpiresAt)
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func getAccountByID(ctx context.Context, q rowQuerier, id string, forUpdate bool) (*billing.Account, error) {
	sql := "SELECT " + accountSelectCols + " FROM accounts WHERE id=$1"
	if forUpdate {
		sql += " FOR UPDATE"
	}
	return scanAccount(q.QueryRow(ctx, sql, id))
}

func getAccountByUsername(ctx context.Context, q rowQuerier, username string, forUpdate bool) (*billing.Account, error) {
	sql := "SELECT " + accountSelectCols + " FROM accounts WHERE username=$1"
	if forUpdate {
		sql += " FOR UPDATE"
	}
	return scanAccount(q.QueryRow(ctx, sql, username))
}

// applyDeltaTx 在事务内调整余额并追加一条流水（对应文件实现的 applyDeltaLocked）。
// 调用方必须已用 FOR UPDATE 取到账号行并保持事务。
func (s *Store) applyDeltaTx(ctx context.Context, tx pgx.Tx, acc *billing.Account, delta int64, e billing.LedgerEntry) error {
	newBalance := acc.BalanceFen + delta
	if newBalance < 0 {
		newBalance = 0
	}
	if _, err := tx.Exec(ctx, `UPDATE accounts SET balance_fen=$2 WHERE id=$1`, acc.ID, newBalance); err != nil {
		return err
	}
	e.TS = s.now()
	e.AccountID = acc.ID
	e.Username = acc.Username
	e.DeltaFen = delta
	e.BalanceAfter = newBalance
	if _, err := tx.Exec(ctx, `INSERT INTO ledger (ts, request_id, account_id, username, type, model, prompt_tokens,
		completion_tokens, cost_fen, delta_fen, balance_after, overdraft_fen, note, discount_percent)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		e.TS, e.RequestID, e.AccountID, e.Username, e.Type, e.Model, e.PromptTokens, e.CompletionTokens,
		e.CostFen, e.DeltaFen, e.BalanceAfter, e.OverdraftFen, e.Note, e.DiscountPercent); err != nil {
		return err
	}
	acc.BalanceFen = newBalance
	return nil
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

const inviteCodeAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

func (s *Store) generateInviteCodeTx(ctx context.Context, tx pgx.Tx) (string, error) {
	for i := 0; i < 20; i++ {
		raw := make([]byte, 8)
		_, _ = rand.Read(raw)
		code := make([]byte, 8)
		for j, b := range raw {
			code[j] = inviteCodeAlphabet[int(b)%len(inviteCodeAlphabet)]
		}
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM accounts WHERE invite_code=$1)`, string(code)).Scan(&exists); err != nil {
			return "", err
		}
		if !exists {
			return string(code), nil
		}
	}
	return "", errors.New("生成邀请码失败")
}

// Register 注册新账号并赠送注册金（不含邀请码）。
func (s *Store) Register(username, password string) (*billing.Account, string, error) {
	return s.RegisterWithInvite(username, password, "")
}

// RegisterWithInvite 与 billing.Store.RegisterWithInvite 语义一致：校验用户名/密码、处理邀请码、注册金与邀请奖励、签发 token。
func (s *Store) RegisterWithInvite(username, password, inviteCode string) (*billing.Account, string, error) {
	if err := billing.ValidateUsername(username); err != nil {
		return nil, "", err
	}
	if err := billing.ValidatePassword(password); err != nil {
		return nil, "", err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, "", fmt.Errorf("密码哈希失败: %w", err)
	}
	code := strings.ToUpper(strings.TrimSpace(inviteCode))
	ctx, cancel := s.queryContext()
	defer cancel()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, "", err
	}
	defer tx.Rollback(ctx)

	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM accounts WHERE username=$1)`, username).Scan(&exists); err != nil {
		return nil, "", err
	}
	if exists {
		return nil, "", billing.ErrUsernameTaken
	}
	var inviter *billing.Account
	if code != "" {
		inviter, err = scanAccount(tx.QueryRow(ctx, "SELECT "+accountSelectCols+" FROM accounts WHERE invite_code=$1 FOR UPDATE", code))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, "", billing.ErrInvalidInviteCode
		}
		if err != nil {
			return nil, "", err
		}
	}
	inviteCodeNew, err := s.generateInviteCodeTx(ctx, tx)
	if err != nil {
		return nil, "", err
	}
	now := s.now()
	acc := &billing.Account{
		ID:           "acct_" + randomHex(8),
		Username:     username,
		PasswordHash: string(hash),
		CreatedAt:    now,
		TokenVersion: 1,
		InviteCode:   inviteCodeNew,
	}
	if inviter != nil {
		acc.InvitedBy = inviter.ID
	}
	if _, err := tx.Exec(ctx, `INSERT INTO accounts (id, username, password_hash, balance_fen, created_at, token_version,
		banned, invite_code, invited_by, last_checkin_day, checkin_streak, membership_plan, membership_expires_at)
		VALUES ($1,$2,$3,0,$4,1,false,$5,$6,'',0,'',NULL)`,
		acc.ID, acc.Username, acc.PasswordHash, acc.CreatedAt, acc.InviteCode, acc.InvitedBy); err != nil {
		// 并发注册同名用户时唯一约束兜底（预检查与 insert 之间存在竞态）。
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "accounts_username_key" {
			return nil, "", billing.ErrUsernameTaken
		}
		return nil, "", err
	}
	if s.signupBonusFen > 0 {
		if err := s.applyDeltaTx(ctx, tx, acc, s.signupBonusFen, billing.LedgerEntry{Type: billing.LedgerSignupBonus}); err != nil {
			return nil, "", err
		}
	}
	if inviter != nil {
		if welcome := inviteWelcomeFen(); welcome > 0 {
			if err := s.applyDeltaTx(ctx, tx, acc, welcome, billing.LedgerEntry{Type: billing.LedgerInviteBonus, Note: "invited_by:" + inviter.Username}); err != nil {
				return nil, "", err
			}
		}
		if bonus := inviteBonusFen(); bonus > 0 {
			if err := s.applyDeltaTx(ctx, tx, inviter, bonus, billing.LedgerEntry{Type: billing.LedgerInviteBonus, Note: "invitee:" + username}); err != nil {
				return nil, "", err
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, "", err
	}
	copied := *acc
	return &copied, s.IssueToken(&copied), nil
}

// Authenticate 校验密码并签发新 token；未知用户走 dummy bcrypt 比较以避免用户名枚举。
func (s *Store) Authenticate(username, password string) (*billing.Account, string, error) {
	ctx, cancel := s.queryContext()
	defer cancel()
	acc, err := getAccountByUsername(ctx, s.pool, username, false)
	if errors.Is(err, pgx.ErrNoRows) {
		if s.dummyHash != "" {
			_ = bcrypt.CompareHashAndPassword([]byte(s.dummyHash), []byte(password))
		}
		return nil, "", billing.ErrInvalidCredentials
	}
	if err != nil {
		return nil, "", err
	}
	if bcrypt.CompareHashAndPassword([]byte(acc.PasswordHash), []byte(password)) != nil {
		return nil, "", billing.ErrInvalidCredentials
	}
	if acc.Banned {
		return nil, "", billing.ErrAccountBanned
	}
	return acc, s.IssueToken(acc), nil
}

func (s *Store) AccountByID(id string) (*billing.Account, bool) {
	ctx, cancel := s.queryContext()
	defer cancel()
	acc, err := getAccountByID(ctx, s.pool, id, false)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			log.Printf("[pgstore] AccountByID: %v", err)
		}
		return nil, false
	}
	return acc, true
}

func (s *Store) AccountByUsername(username string) (*billing.Account, bool) {
	ctx, cancel := s.queryContext()
	defer cancel()
	acc, err := getAccountByUsername(ctx, s.pool, username, false)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			log.Printf("[pgstore] AccountByUsername: %v", err)
		}
		return nil, false
	}
	return acc, true
}

// Balance 读取账号当前余额（分）。
func (s *Store) Balance(accountID string) (int64, bool) {
	acc, ok := s.AccountByID(accountID)
	if !ok {
		return 0, false
	}
	return acc.BalanceFen, true
}

// CheckAfford 判断余额是否足以承担预授权估算成本；会员按折后价校验。
func (s *Store) CheckAfford(accountID string, estCostFen int64) (balance int64, ok bool) {
	acc, ok := s.AccountByID(accountID)
	if !ok {
		return 0, false
	}
	cost := estCostFen
	if acc.MembershipActive(s.now()) {
		cost = billing.DiscountFen(cost, billing.VIPDiscountPercent())
	}
	return acc.BalanceFen, acc.BalanceFen >= cost
}

// ListUsers 按注册顺序返回账号列表（limit<=0 回退 50，上限 1000）。
func (s *Store) ListUsers(limit int) []billing.PublicAccount {
	if limit <= 0 {
		limit = 50
	}
	if limit > 1000 {
		limit = 1000
	}
	ctx, cancel := s.queryContext()
	defer cancel()
	rows, err := s.pool.Query(ctx, `SELECT id, username, balance_fen, created_at, COALESCE(invite_code, ''),
		banned, COALESCE(membership_plan, ''), membership_expires_at FROM accounts
		ORDER BY created_at ASC, id ASC LIMIT $1`, limit)
	if err != nil {
		log.Printf("[pgstore] ListUsers: %v", err)
		return []billing.PublicAccount{}
	}
	defer rows.Close()
	out := []billing.PublicAccount{}
	for rows.Next() {
		var a billing.PublicAccount
		if err := rows.Scan(&a.ID, &a.Username, &a.BalanceFen, &a.CreatedAt, &a.InviteCode, &a.Banned, &a.MembershipPlan, &a.MembershipExpiresAt); err != nil {
			log.Printf("[pgstore] ListUsers scan: %v", err)
			return out
		}
		out = append(out, a)
	}
	return out
}

// TopUp 管理端加余额并写流水。
func (s *Store) TopUp(username string, amountFen int64, note string) (*billing.Account, error) {
	if amountFen <= 0 {
		return nil, billing.ErrInvalidAmount
	}
	ctx, cancel := s.queryContext()
	defer cancel()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	acc, err := getAccountByUsername(ctx, tx, username, true)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, billing.ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := s.applyDeltaTx(ctx, tx, acc, amountFen, billing.LedgerEntry{Type: billing.LedgerTopup, Note: note}); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	copied := *acc
	return &copied, nil
}

// SetBalance 管理端把余额设为指定值，差额写 admin_adjust 流水。
func (s *Store) SetBalance(username string, balanceFen int64) (*billing.Account, error) {
	if balanceFen < 0 {
		return nil, billing.ErrInvalidAmount
	}
	ctx, cancel := s.queryContext()
	defer cancel()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	acc, err := getAccountByUsername(ctx, tx, username, true)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, billing.ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}
	delta := balanceFen - acc.BalanceFen
	if delta != 0 {
		if err := s.applyDeltaTx(ctx, tx, acc, delta, billing.LedgerEntry{Type: billing.LedgerAdminAdjust}); err != nil {
			return nil, err
		}
		if err := tx.Commit(ctx); err != nil {
			return nil, err
		}
	}
	copied := *acc
	return &copied, nil
}

// CreditByAccountID 按账号 ID 入账一笔指定类型流水，返回新余额。
func (s *Store) CreditByAccountID(accountID string, amountFen int64, ledgerType, note string) (int64, error) {
	if amountFen <= 0 {
		return 0, billing.ErrInvalidAmount
	}
	ctx, cancel := s.queryContext()
	defer cancel()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	acc, err := getAccountByID(ctx, tx, accountID, true)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, billing.ErrUserNotFound
	}
	if err != nil {
		return 0, err
	}
	if err := s.applyDeltaTx(ctx, tx, acc, amountFen, billing.LedgerEntry{Type: ledgerType, Note: note}); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return acc.BalanceFen, nil
}

// DebitByAccountID 按账号 ID 扣减一笔指定类型流水（退款结算用）：余额不足回 ErrInsufficientBalance 且不扣款。
func (s *Store) DebitByAccountID(accountID string, amountFen int64, ledgerType, note string) (int64, error) {
	if amountFen <= 0 {
		return 0, billing.ErrInvalidAmount
	}
	ctx, cancel := s.queryContext()
	defer cancel()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	acc, err := getAccountByID(ctx, tx, accountID, true)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, billing.ErrUserNotFound
	}
	if err != nil {
		return 0, err
	}
	if acc.BalanceFen < amountFen {
		return acc.BalanceFen, billing.ErrInsufficientBalance
	}
	if err := s.applyDeltaTx(ctx, tx, acc, -amountFen, billing.LedgerEntry{Type: ledgerType, Note: note}); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return acc.BalanceFen, nil
}

// SettleLLMCharge 按真实 token 用量结算一次外部 LLM 调用（行为同文件实现）。
func (s *Store) SettleLLMCharge(accountID, requestID, model string, promptTokens, completionTokens int) (chargedFen, balanceAfter, overdraftFen int64, err error) {
	cost := billing.CostFen(promptTokens, completionTokens)
	discountPercent := 0
	ctx, cancel := s.queryContext()
	defer cancel()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, 0, 0, err
	}
	defer tx.Rollback(ctx)
	acc, err := getAccountByID(ctx, tx, accountID, true)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, 0, 0, billing.ErrUserNotFound
	}
	if err != nil {
		return 0, 0, 0, err
	}
	if acc.MembershipActive(s.now()) {
		discountPercent = billing.VIPDiscountPercent()
		cost = billing.DiscountFen(cost, discountPercent)
	}
	chargedFen = cost
	if chargedFen > acc.BalanceFen {
		chargedFen = acc.BalanceFen
	}
	if chargedFen < 0 {
		chargedFen = 0
	}
	overdraftFen = cost - chargedFen
	if err := s.applyDeltaTx(ctx, tx, acc, -chargedFen, billing.LedgerEntry{
		Type: billing.LedgerLLMCharge, RequestID: requestID, Model: model,
		PromptTokens: promptTokens, CompletionTokens: completionTokens, CostFen: chargedFen,
		OverdraftFen: overdraftFen, DiscountPercent: discountPercent,
	}); err != nil {
		return 0, 0, 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, 0, 0, err
	}
	if overdraftFen > 0 {
		log.Printf("[billing][warn] 账号 %s 结算透支 overdraft_fen=%d model=%s request_id=%s", acc.Username, overdraftFen, model, requestID)
	}
	return chargedFen, acc.BalanceFen, overdraftFen, nil
}

// ChangePassword 校验旧密码并换新密码；成功后 token_version+1，返回新 token。
func (s *Store) ChangePassword(accountID, oldPassword, newPassword string) (string, error) {
	if err := billing.ValidatePassword(newPassword); err != nil {
		return "", err
	}
	ctx, cancel := s.queryContext()
	defer cancel()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	acc, err := getAccountByID(ctx, tx, accountID, true)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", billing.ErrUserNotFound
	}
	if err != nil {
		return "", err
	}
	if acc.Banned {
		return "", billing.ErrAccountBanned
	}
	if bcrypt.CompareHashAndPassword([]byte(acc.PasswordHash), []byte(oldPassword)) != nil {
		return "", billing.ErrInvalidCredentials
	}
	if newPassword == oldPassword {
		return "", billing.ErrSamePassword
	}
	newHash, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("密码哈希失败: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE accounts SET password_hash=$2, token_version=GREATEST(token_version, 1) + 1 WHERE id=$1`, accountID, string(newHash)); err != nil {
		return "", err
	}
	var newVer int
	if err := tx.QueryRow(ctx, `SELECT token_version FROM accounts WHERE id=$1`, accountID).Scan(&newVer); err != nil {
		return "", err
	}
	acc.PasswordHash = string(newHash)
	acc.TokenVersion = newVer
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	copied := *acc
	return s.IssueToken(&copied), nil
}

// BumpTokenVersion 登出：递增 token_version 使旧 token 失效。
func (s *Store) BumpTokenVersion(accountID string) error {
	ctx, cancel := s.queryContext()
	defer cancel()
	tag, err := s.pool.Exec(ctx, `UPDATE accounts SET token_version=GREATEST(token_version, 1) + 1 WHERE id=$1`, accountID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return billing.ErrUserNotFound
	}
	return nil
}

// SetBanned 管理端封禁/解封。
func (s *Store) SetBanned(username string, banned bool) (*billing.Account, error) {
	ctx, cancel := s.queryContext()
	defer cancel()
	tag, err := s.pool.Exec(ctx, `UPDATE accounts SET banned=$2 WHERE username=$1`, username, banned)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, billing.ErrUserNotFound
	}
	acc, ok := s.AccountByUsername(username)
	if !ok {
		return nil, billing.ErrUserNotFound
	}
	return acc, nil
}

// DeleteAccount 仅在余额为 0 且会员不在有效期时允许注销。
func (s *Store) DeleteAccount(accountID, password string) error {
	return s.DeleteAccountWithForfeit(accountID, password, false)
}

// DeleteAccountWithForfeit 校验密码后注销；confirmForfeit 为 true 时允许放弃剩余余额/会员。
// 流水保留但 username 去标识化为「已注销用户」；账号删除后用户名与邀请码自动释放。
func (s *Store) DeleteAccountWithForfeit(accountID, password string, confirmForfeit bool) error {
	ctx, cancel := s.queryContext()
	defer cancel()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	acc, err := getAccountByID(ctx, tx, accountID, true)
	if errors.Is(err, pgx.ErrNoRows) {
		return billing.ErrUserNotFound
	}
	if err != nil {
		return err
	}
	if bcrypt.CompareHashAndPassword([]byte(acc.PasswordHash), []byte(password)) != nil {
		return billing.ErrPasswordIncorrect
	}
	if !confirmForfeit {
		if acc.BalanceFen != 0 {
			return billing.ErrBalanceNotZero
		}
		if acc.MembershipActive(s.now()) {
			return billing.ErrActiveMembership
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM accounts WHERE id=$1`, accountID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE ledger SET username='已注销用户' WHERE account_id=$1`, accountID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
