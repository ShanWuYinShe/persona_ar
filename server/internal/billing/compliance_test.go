package billing

import (
	"testing"
	"time"
)

func TestDeleteAccountRequiresZeroBalanceAndInactiveMembership(t *testing.T) {
	s := newBillingTestStore(t, 100)
	acc, token, err := s.Register("del_user", "password123")
	if err != nil {
		t.Fatalf("注册失败：%v", err)
	}
	if err := s.DeleteAccount(acc.ID, "wrong-password"); err != ErrPasswordIncorrect {
		t.Fatalf("密码错误应拒绝，实际 %v", err)
	}
	if err := s.DeleteAccount(acc.ID, "password123"); err != ErrBalanceNotZero {
		t.Fatalf("有余额应拒绝，实际 %v", err)
	}
	if _, err := s.SetBalance(acc.Username, 0); err != nil {
		t.Fatalf("清零失败：%v", err)
	}
	if _, err := s.GrantMembership(acc.Username, 30, "test"); err != nil {
		t.Fatalf("赠送会员失败：%v", err)
	}
	if err := s.DeleteAccount(acc.ID, "password123"); err != ErrActiveMembership {
		t.Fatalf("会员有效期内应拒绝，实际 %v", err)
	}
	// 手动让会员过期后可注销。
	if _, err := s.SetBalance(acc.Username, 0); err != nil {
		t.Fatalf("清零失败：%v", err)
	}
	s.mu.Lock()
	expired := time.Now().Add(-time.Hour)
	s.accounts[acc.ID].MembershipExpiresAt = &expired
	s.mu.Unlock()
	if err := s.DeleteAccount(acc.ID, "password123"); err != nil {
		t.Fatalf("到期且零余额应可注销，实际 %v", err)
	}
	if _, ok := s.AccountByID(acc.ID); ok {
		t.Errorf("注销后账号应不存在")
	}
	if _, err := s.VerifyToken(token); err != ErrInvalidToken {
		t.Errorf("注销后旧 token 应失效，实际 %v", err)
	}
	// 流水保留但用户名去标识化。
	entries := s.LedgerByUsername("del_user", 50)
	if len(entries) != 0 {
		t.Errorf("注销后不应再能按旧用户名查到流水，实际 %d 条", len(entries))
	}
	anon := s.LedgerByUsername("已注销用户", 50)
	if len(anon) == 0 {
		t.Errorf("流水应保留并显示为已注销用户")
	}
}
