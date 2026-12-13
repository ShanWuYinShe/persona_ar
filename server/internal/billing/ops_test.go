package billing

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestInviteRegistrationCreditsBothSides(t *testing.T) {
	s := newBillingTestStore(t, 100)
	inviter, _, err := s.Register("inviter1", "password123")
	if err != nil {
		t.Fatalf("注册邀请人失败：%v", err)
	}
	if len(inviter.InviteCode) != 8 {
		t.Fatalf("邀请码应为 8 位，实际 %q", inviter.InviteCode)
	}
	invitee, _, err := s.RegisterWithInvite("invitee1", "password123", inviter.InviteCode)
	if err != nil {
		t.Fatalf("带邀请码注册失败：%v", err)
	}
	if invitee.BalanceFen != 150 {
		t.Errorf("被邀请人应得注册金 100 + 见面礼 50 = 150，实际 %d", invitee.BalanceFen)
	}
	inviterAfter, _ := s.AccountByID(inviter.ID)
	if inviterAfter.BalanceFen != 200 {
		t.Errorf("邀请人应得返利 100 到 200，实际 %d", inviterAfter.BalanceFen)
	}
	if invitee.InvitedBy != inviter.ID {
		t.Errorf("invited_by 应为邀请人 ID，实际 %q", invitee.InvitedBy)
	}
	var inviteeNote, inviterNote string
	for _, e := range s.LedgerByUsername("invitee1", 100) {
		if e.Type == LedgerInviteBonus {
			inviteeNote = e.Note
		}
	}
	for _, e := range s.LedgerByUsername("inviter1", 100) {
		if e.Type == LedgerInviteBonus {
			inviterNote = e.Note
		}
	}
	if inviteeNote != "invited_by:inviter1" || inviterNote != "invitee:invitee1" {
		t.Errorf("邀请流水备注不符：invitee=%q inviter=%q", inviteeNote, inviterNote)
	}
	if _, _, err := s.RegisterWithInvite("invitee2", "password123", "ZZZZZZZZ"); err != ErrInvalidInviteCode {
		t.Errorf("无效邀请码应回 ErrInvalidInviteCode，实际 %v", err)
	}
	if _, _, err := s.Authenticate("invitee2", "password123"); err == nil {
		t.Errorf("无效邀请码不应建号")
	}
}

func TestChangePasswordRevokesOldToken(t *testing.T) {
	s := newBillingTestStore(t, 100)
	acc, token1, err := s.Register("pwuser1", "password123")
	if err != nil {
		t.Fatalf("注册失败：%v", err)
	}
	if _, err := s.ChangePassword(acc.ID, "wrong-old-password", "newpassword456"); err != ErrInvalidCredentials {
		t.Errorf("旧密码错误应回 ErrInvalidCredentials，实际 %v", err)
	}
	if _, err := s.ChangePassword(acc.ID, "password123", "password123"); err != ErrSamePassword {
		t.Errorf("新旧相同应回 ErrSamePassword，实际 %v", err)
	}
	token2, err := s.ChangePassword(acc.ID, "password123", "newpassword456")
	if err != nil || token2 == "" || token2 == token1 {
		t.Fatalf("改密应返回新 token，err=%v", err)
	}
	if _, err := s.VerifyToken(token1); err != ErrTokenRevoked {
		t.Errorf("改密后旧 token 应回 ErrTokenRevoked，实际 %v", err)
	}
	if _, err := s.VerifyToken(token2); err != nil {
		t.Errorf("新 token 应可用：%v", err)
	}
	if _, _, err := s.Authenticate("pwuser1", "password123"); err != ErrInvalidCredentials {
		t.Errorf("旧密码应失效，实际 %v", err)
	}
	if _, _, err := s.Authenticate("pwuser1", "newpassword456"); err != nil {
		t.Errorf("新密码应可登录：%v", err)
	}
}

func TestLogoutRevokesTokens(t *testing.T) {
	s := newBillingTestStore(t, 100)
	acc, token, err := s.Register("logout1", "password123")
	if err != nil {
		t.Fatalf("注册失败：%v", err)
	}
	if _, err := s.VerifyToken(token); err != nil {
		t.Fatalf("登出前 token 应可用：%v", err)
	}
	if err := s.BumpTokenVersion(acc.ID); err != nil {
		t.Fatalf("登出失败：%v", err)
	}
	if _, err := s.VerifyToken(token); err != ErrTokenRevoked {
		t.Errorf("登出后旧 token 应失效，实际 %v", err)
	}
	_, token2, err := s.Authenticate("logout1", "password123")
	if err != nil {
		t.Fatalf("重新登录应成功：%v", err)
	}
	if _, err := s.VerifyToken(token2); err != nil {
		t.Errorf("重新登录的新 token 应可用：%v", err)
	}
}

func TestBanAndUnbanAuthentication(t *testing.T) {
	s := newBillingTestStore(t, 100)
	acc, _, err := s.Register("banuser1", "password123")
	if err != nil {
		t.Fatalf("注册失败：%v", err)
	}
	if _, err := s.SetBanned("banuser1", true); err != nil {
		t.Fatalf("封禁失败：%v", err)
	}
	if _, _, err := s.Authenticate("banuser1", "password123"); err != ErrAccountBanned {
		t.Errorf("封禁后登录应回 ErrAccountBanned，实际 %v", err)
	}
	if _, err := s.SetBanned("banuser1", false); err != nil {
		t.Fatalf("解封失败：%v", err)
	}
	if _, _, err := s.Authenticate("banuser1", "password123"); err != nil {
		t.Errorf("解封后应可登录：%v", err)
	}
	_ = acc
}

func TestCheckinStreakAndReset(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC) // 上海时间当日 18:00
	s := newBillingTestStore(t, 100)
	s.now = func() time.Time { return now }
	acc, _, err := s.Register("signuser1", "password123")
	if err != nil {
		t.Fatalf("注册失败：%v", err)
	}
	res, err := s.Checkin(acc.ID)
	if err != nil || res.AmountFen != 10 || res.Streak != 1 || res.BalanceFen != 110 {
		t.Fatalf("首次签到应 +10 分 streak=1 余额 110，实际 %+v err=%v", res, err)
	}
	res, err = s.Checkin(acc.ID)
	if err != ErrAlreadyCheckedIn || res == nil || !res.AlreadyCheckedIn || res.Streak != 1 || res.BalanceFen != 110 {
		t.Fatalf("重复签到应回已签到且状态不变，实际 res=%+v err=%v", res, err)
	}
	now = now.Add(24 * time.Hour)
	res, err = s.Checkin(acc.ID)
	if err != nil || res.Streak != 2 || res.BalanceFen != 120 {
		t.Fatalf("次日连续签到应 streak=2，实际 %+v err=%v", res, err)
	}
	now = now.Add(48 * time.Hour) // 跳过一天，断签
	res, err = s.Checkin(acc.ID)
	if err != nil || res.Streak != 1 || res.BalanceFen != 130 {
		t.Fatalf("断签后 streak 应重置为 1，实际 %+v err=%v", res, err)
	}
	checked, streak, amount := s.CheckinStreak(acc.ID)
	if !checked || streak != 1 || amount != 10 {
		t.Errorf("今日签到后 me 视图应为已签到/1/10，实际 %v/%d/%d", checked, streak, amount)
	}
}

func TestLedgerForAccountPagination(t *testing.T) {
	now := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	s := newBillingTestStore(t, 0)
	s.now = func() time.Time { return now }
	acc, _, err := s.Register("ledgeruser1", "password123")
	if err != nil {
		t.Fatalf("注册失败：%v", err)
	}
	_, _, err = s.Register("ledgerother1", "password123")
	if err != nil {
		t.Fatalf("注册第二账号失败：%v", err)
	}
	for i := 0; i < 5; i++ {
		now = now.Add(time.Hour)
		if _, err := s.TopUp("ledgeruser1", int64((i+1)*10), "t"); err != nil {
			t.Fatalf("充值失败：%v", err)
		}
	}
	// 他人流水不应混入。
	if _, err := s.TopUp("ledgerother1", 999, "other"); err != nil {
		t.Fatalf("他人充值失败：%v", err)
	}
	page1, more := s.LedgerForAccount(acc.ID, "topup", nil, 2)
	if len(page1) != 2 || !more || page1[0].DeltaFen != 50 || page1[1].DeltaFen != 40 {
		t.Fatalf("第一页倒序应为 50/40 且 hasMore，实际 %+v more=%v", page1, more)
	}
	cursor := page1[1].TS
	page2, more := s.LedgerForAccount(acc.ID, "topup", &cursor, 2)
	if len(page2) != 2 || !more || page2[0].DeltaFen != 30 || page2[1].DeltaFen != 20 {
		t.Fatalf("第二页应为 30/20 且 hasMore，实际 %+v more=%v", page2, more)
	}
	cursor = page2[1].TS
	page3, more := s.LedgerForAccount(acc.ID, "topup", &cursor, 2)
	if len(page3) != 1 || more || page3[0].DeltaFen != 10 {
		t.Fatalf("第三页应为 10 且无更多，实际 %+v more=%v", page3, more)
	}
	all, _ := s.LedgerForAccount(acc.ID, "all", nil, 50)
	for _, e := range all {
		if e.AccountID != acc.ID {
			t.Fatalf("分页混入他人流水：%+v", e)
		}
	}
}

func TestSummaryStats(t *testing.T) {
	s := newBillingTestStore(t, 100)
	u1, _, _ := s.Register("sumuser1", "password123")
	_, _, _ = s.Register("sumuser2", "password123")
	if _, err := s.TopUp("sumuser1", 50, "x"); err != nil {
		t.Fatalf("充值失败：%v", err)
	}
	if _, err := s.CreditByAccountID(u1.ID, 200, LedgerPaymentRecharge, "wechat:TX1"); err != nil {
		t.Fatalf("支付入账失败：%v", err)
	}
	users, total, revenue := s.SummaryStats()
	if users != 2 || total != 450 || revenue != 200 {
		t.Fatalf("统计应为 users=2 total=450 revenue=200，实际 %d/%d/%d", users, total, revenue)
	}
}

// TestMigrationBackfillsInviteCodeAndTokenVersion 用旧格式 accounts.json（无新字段）验证加载迁移。
func TestMigrationBackfillsInviteCodeAndTokenVersion(t *testing.T) {
	dir := t.TempDir()
	legacy := `{"accounts":[{"id":"acct_legacy1","username":"legacy1","password_hash":"x","balance_fen":77,"created_at":"2026-01-01T00:00:00Z"},{"id":"acct_legacy2","username":"legacy2","password_hash":"x","balance_fen":5,"created_at":"2026-01-02T00:00:00Z"}]}`
	if err := os.WriteFile(filepath.Join(dir, "accounts.json"), []byte(legacy), 0o600); err != nil {
		t.Fatalf("写旧数据失败：%v", err)
	}
	s := NewStore(dir, "migration-secret", 100)
	a1, ok := s.AccountByID("acct_legacy1")
	if !ok {
		t.Fatalf("旧账号应能加载")
	}
	if a1.TokenVersion != 1 || len(a1.InviteCode) != 8 {
		t.Fatalf("迁移应补 token_version=1 与 8 位邀请码，实际 ver=%d code=%q", a1.TokenVersion, a1.InviteCode)
	}
	a2, _ := s.AccountByID("acct_legacy2")
	if a2.InviteCode == "" || a2.InviteCode == a1.InviteCode {
		t.Fatalf("每个旧账号应补唯一邀请码，实际 %q / %q", a1.InviteCode, a2.InviteCode)
	}
	// 迁移结果应已落盘：新 Store 重载后邀请码稳定不变。
	s2 := NewStore(dir, "migration-secret", 100)
	a1Again, _ := s2.AccountByID("acct_legacy1")
	if a1Again.InviteCode != a1.InviteCode {
		t.Fatalf("迁移后的邀请码应持久化，实际 %q vs %q", a1Again.InviteCode, a1.InviteCode)
	}
}
