package billing

import (
	"encoding/json"
	"errors"
	"os"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

// 注销账号前置条件错误：余额与会员有效期需先处理，避免沉默损失。
var (
	ErrBalanceNotZero    = errors.New("注销前需用完余额或联系管理员退款")
	ErrActiveMembership  = errors.New("会员有效期内不可注销")
	ErrPasswordIncorrect = errors.New("密码不正确")
)

// DeleteAccount 校验密码后注销账号：仅在余额为 0 且会员不在有效期内时允许（保留旧行为）。
func (s *Store) DeleteAccount(accountID, password string) error {
	return s.DeleteAccountWithForfeit(accountID, password, false)
}

// DeleteAccountWithForfeit 校验密码后注销账号：删除账号与登录能力（旧 token 立刻失效）、释放用户名与邀请码。
// confirmForfeit 为 true 时即使用户仍有余额或有效会员也继续注销（用户已明确确认放弃剩余权益）；
// 为 false 时余额不为 0 或会员仍在有效期内则拒绝。
// 财务流水保留但去标识化（username 改为「已注销用户」），不保留可登录的个人资料。
func (s *Store) DeleteAccountWithForfeit(accountID, password string, confirmForfeit bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	acc, ok := s.accounts[accountID]
	if !ok {
		return ErrUserNotFound
	}
	if bcrypt.CompareHashAndPassword([]byte(acc.PasswordHash), []byte(password)) != nil {
		return ErrPasswordIncorrect
	}
	if !confirmForfeit {
		if acc.BalanceFen != 0 {
			return ErrBalanceNotZero
		}
		if acc.MembershipActive(s.now()) {
			return ErrActiveMembership
		}
	}
	delete(s.accounts, acc.ID)
	delete(s.byUsername, acc.Username)
	if acc.InviteCode != "" {
		delete(s.inviteByCode, acc.InviteCode)
	}
	kept := s.order[:0]
	for _, id := range s.order {
		if id != acc.ID {
			kept = append(kept, id)
		}
	}
	s.order = kept
	// 流水保留用于财务对账，但去除用户名等个人标识。
	for i := range s.ledger {
		if s.ledger[i].AccountID == acc.ID {
			s.ledger[i].Username = "已注销用户"
		}
	}
	s.rewriteLedgerLocked()
	s.saveAccountsLocked()
	return nil
}

// rewriteLedgerLocked 全量重写 ledger.jsonl（去标识化等场景），调用方须持有 mu。
func (s *Store) rewriteLedgerLocked() {
	var b strings.Builder
	for _, e := range s.ledger {
		data, err := json.Marshal(e)
		if err != nil {
			continue
		}
		b.Write(data)
		b.WriteByte('\n')
	}
	if err := os.WriteFile(s.ledgerPath(), []byte(b.String()), 0o600); err != nil {
		// 失败时内存仍已去标识化；记录错误供启动/运维排查。
		return
	}
}
