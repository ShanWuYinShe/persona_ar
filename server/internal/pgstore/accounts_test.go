package pgstore

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
)

func setupAccountsStore(t *testing.T) *Store {
	t.Helper()
	st, _ := testStore(t)
	st.SetTokenSecret("pgstore-accounts-test-secret")
	st.SetSignupBonusFen(100)
	oldIn, oldOut := config.Settings.LLMPriceInputFenPer1K, config.Settings.LLMPriceOutputFenPer1K
	oldInvite, oldWelcome := config.Settings.InviteBonusFen, config.Settings.InviteWelcomeFen
	oldVIPPrice, oldVIPPct, oldCheckin := config.Settings.VIPMonthPriceFen, config.Settings.VIPDiscountPercent, config.Settings.CheckinBonusFen
	config.Settings.LLMPriceInputFenPer1K, config.Settings.LLMPriceOutputFenPer1K = 0.2, 0.6
	config.Settings.InviteBonusFen, config.Settings.InviteWelcomeFen = 100, 50
	config.Settings.VIPMonthPriceFen, config.Settings.VIPDiscountPercent, config.Settings.CheckinBonusFen = 1000, 50, 10
	t.Cleanup(func() {
		config.Settings.LLMPriceInputFenPer1K, config.Settings.LLMPriceOutputFenPer1K = oldIn, oldOut
		config.Settings.InviteBonusFen, config.Settings.InviteWelcomeFen = oldInvite, oldWelcome
		config.Settings.VIPMonthPriceFen, config.Settings.VIPDiscountPercent, config.Settings.CheckinBonusFen = oldVIPPrice, oldVIPPct, oldCheckin
	})
	return st
}

func TestPostgresAccountsAndLedger(t *testing.T) {
	st := setupAccountsStore(t)

	alice, aliceToken, err := st.Register("alice", "password123")
	if err != nil {
		t.Fatalf("注册失败: %v", err)
	}
	if alice.ID == "" || alice.Username != "alice" || alice.BalanceFen != 100 || alice.TokenVersion != 1 || len(alice.InviteCode) != 8 {
		t.Fatalf("注册返回不符: %+v", alice)
	}
	if _, _, err := st.Register("ab", "password123"); !errors.Is(err, billing.ErrInvalidUsername) {
		t.Errorf("短用户名校验失败: %v", err)
	}
	if _, _, err := st.Register("good_name", "1234567"); !errors.Is(err, billing.ErrInvalidPassword) {
		t.Errorf("短密码校验失败: %v", err)
	}
	if _, _, err := st.Register("alice", "password123"); !errors.Is(err, billing.ErrUsernameTaken) {
		t.Errorf("重名应报 ErrUsernameTaken: %v", err)
	}
	if _, _, err := st.Authenticate("alice", "wrong-pass"); !errors.Is(err, billing.ErrInvalidCredentials) {
		t.Errorf("错密码应 ErrInvalidCredentials: %v", err)
	}
	if _, _, err := st.Authenticate("nobody", "whatever"); !errors.Is(err, billing.ErrInvalidCredentials) {
		t.Errorf("未知用户应 ErrInvalidCredentials: %v", err)
	}
	if got, ok := st.AccountByID(alice.ID); !ok || got.Username != "alice" {
		t.Fatalf("AccountByID 失败: %+v %v", got, ok)
	}
	if _, ok := st.AccountByUsername("alice"); !ok {
		t.Fatal("AccountByUsername 失败")
	}
	if bal, ok := st.Balance(alice.ID); !ok || bal != 100 {
		t.Fatalf("Balance=%d ok=%v", bal, ok)
	}
	if bal, ok := st.CheckAfford(alice.ID, 100); bal != 100 || !ok {
		t.Errorf("CheckAfford(100) 应可用: %d %v", bal, ok)
	}
	if _, ok := st.CheckAfford(alice.ID, 101); ok {
		t.Error("CheckAfford(101) 应不足")
	}
	if got, err := st.VerifyToken(aliceToken); err != nil || got.ID != alice.ID {
		t.Fatalf("token 验证失败: %v %+v", err, got)
	}
	if led := st.LedgerByUsername("alice", 10); len(led) != 1 || led[0].Type != billing.LedgerSignupBonus || led[0].DeltaFen != 100 || led[0].BalanceAfter != 100 {
		t.Fatalf("注册流水不符: %+v", led)
	}

	bob, _, err := st.RegisterWithInvite("bob", "password123", "  "+lowerASCII(alice.InviteCode)+"  ")
	if err != nil {
		t.Fatalf("邀请注册失败: %v", err)
	}
	if bob.BalanceFen != 150 || bob.InvitedBy != alice.ID {
		t.Fatalf("bob 应有 150 分且被 alice 邀请: %+v", bob)
	}
	if led := st.LedgerByUsername("bob", 10); len(led) != 2 || led[1].Note != "invited_by:alice" || led[1].DeltaFen != 50 {
		t.Fatalf("bob 邀请流水不符: %+v", led)
	}
	if got, _ := st.AccountByID(alice.ID); got.BalanceFen != 200 {
		t.Fatalf("alice 邀请返利后应 200，实际 %d", got.BalanceFen)
	}
	if led := st.LedgerByUsername("alice", 10); len(led) != 2 || led[1].Note != "invitee:bob" || led[1].DeltaFen != 100 {
		t.Fatalf("alice 邀请流水不符: %+v", led)
	}
	if _, _, err := st.RegisterWithInvite("carol", "password123", "NOPE"); !errors.Is(err, billing.ErrInvalidInviteCode) {
		t.Errorf("无效邀请码应 ErrInvalidInviteCode: %v", err)
	}
	if _, ok := st.AccountByUsername("carol"); ok {
		t.Error("无效邀请码不应建号")
	}

	if _, err := st.TopUp("alice", 500, "admin topup"); err != nil {
		t.Fatalf("TopUp 失败: %v", err)
	}
	if _, err := st.TopUp("alice", 0, "x"); !errors.Is(err, billing.ErrInvalidAmount) {
		t.Errorf("TopUp 0 应 ErrInvalidAmount: %v", err)
	}
	if _, err := st.TopUp("nobody", 10, "x"); !errors.Is(err, billing.ErrUserNotFound) {
		t.Errorf("TopUp 未知用户应 ErrUserNotFound: %v", err)
	}
	beforeNoop := len(st.LedgerByUsername("alice", 1000))
	if got, err := st.SetBalance("alice", 700); err != nil || got.BalanceFen != 700 {
		t.Fatalf("SetBalance noop 失败: %v %+v", err, got)
	}
	if len(st.LedgerByUsername("alice", 1000)) != beforeNoop {
		t.Error("SetBalance 相同余额不应写流水")
	}
	if got, err := st.SetBalance("alice", 650); err != nil || got.BalanceFen != 650 {
		t.Fatalf("SetBalance 失败: %v %+v", err, got)
	}
	if led := st.LedgerByUsername("alice", 100); led[len(led)-1].Type != billing.LedgerAdminAdjust || led[len(led)-1].DeltaFen != -50 {
		t.Fatalf("SetBalance 差额流水不符: %+v", led[len(led)-1])
	}
	if _, err := st.CreditByAccountID(alice.ID, 100, billing.LedgerPaymentRecharge, "pay1"); err != nil {
		t.Fatalf("CreditByAccountID 失败: %v", err)
	}
	if got, err := st.DebitByAccountID(alice.ID, 200, billing.LedgerPaymentRefund, "refund1"); err != nil || got != 550 {
		t.Fatalf("DebitByAccountID 失败: %v %d", err, got)
	}
	if got, err := st.DebitByAccountID(alice.ID, 10000, billing.LedgerPaymentRefund, "too much"); !errors.Is(err, billing.ErrInsufficientBalance) || got != 550 {
		t.Fatalf("余额不足应拒绝且返回当前余额: %v %d", err, got)
	}

	charged, after, over, err := st.SettleLLMCharge(alice.ID, "req-1", "model-a", 1000, 1000)
	if err != nil || charged != 1 || after != 549 || over != 0 {
		t.Fatalf("SettleLLMCharge 结果不符: %d %d %d %v", charged, after, over, err)
	}
	if calls, cost := st.UsageToday(alice.ID); calls != 1 || cost != 1 {
		t.Errorf("UsageToday 应为 1/1，实际 %d/%d", calls, cost)
	}
	if users, total, revenue := st.SummaryStats(); users != 2 || total != 699 || revenue != 100 {
		t.Errorf("SummaryStats 应为 2/699/100，实际 %d/%d/%d", users, total, revenue)
	}
	if got, more := st.LedgerForAccount(alice.ID, "", nil, 3); len(got) != 3 || !more {
		t.Errorf("LedgerForAccount 首屏应 3 条且 hasMore: %d %v", len(got), more)
	}
	if got, _ := st.LedgerForAccount(alice.ID, billing.LedgerLLMCharge, nil, 10); len(got) != 1 || got[0].RequestID != "req-1" || got[0].CostFen != 1 {
		t.Errorf("LLM 流水查询不符: %+v", got)
	}

	newTok, err := st.ChangePassword(alice.ID, "wrong-old", "newpassword123")
	if !errors.Is(err, billing.ErrInvalidCredentials) || newTok != "" {
		t.Errorf("旧密码错误应拒绝: %v", err)
	}
	if _, err := st.ChangePassword(alice.ID, "password123", "password123"); !errors.Is(err, billing.ErrSamePassword) {
		t.Errorf("同密码应 ErrSamePassword: %v", err)
	}
	newTok, err = st.ChangePassword(alice.ID, "password123", "newpassword123")
	if err != nil || newTok == "" {
		t.Fatalf("ChangePassword 失败: %v", err)
	}
	if _, err := st.VerifyToken(aliceToken); !errors.Is(err, billing.ErrTokenRevoked) {
		t.Errorf("旧 token 应被吊销: %v", err)
	}
	if got, err := st.VerifyToken(newTok); err != nil || got.ID != alice.ID {
		t.Errorf("新 token 应可用: %v", err)
	}
	if err := st.BumpTokenVersion(alice.ID); err != nil {
		t.Fatalf("BumpTokenVersion 失败: %v", err)
	}
	if _, err := st.VerifyToken(newTok); !errors.Is(err, billing.ErrTokenRevoked) {
		t.Errorf("Bump 后 token 应失效: %v", err)
	}
	if got, _, err := st.Authenticate("alice", "newpassword123"); err != nil || got == nil {
		t.Errorf("改密后新密码应可登录: %v", err)
	}

	if _, err := st.SetBanned("bob", true); err != nil {
		t.Fatalf("SetBanned true 失败: %v", err)
	}
	if _, _, err := st.Authenticate("bob", "password123"); !errors.Is(err, billing.ErrAccountBanned) {
		t.Errorf("封禁后登录应 ErrAccountBanned: %v", err)
	}
	if _, err := st.SetBanned("bob", false); err != nil {
		t.Fatalf("SetBanned false 失败: %v", err)
	}
	if _, _, err := st.Authenticate("bob", "password123"); err != nil {
		t.Errorf("解封后应可登录: %v", err)
	}

	if err := st.DeleteAccount(alice.ID, "newpassword123"); !errors.Is(err, billing.ErrBalanceNotZero) {
		t.Errorf("有余额未确认放弃应 ErrBalanceNotZero: %v", err)
	}
	if err := st.DeleteAccountWithForfeit(alice.ID, "bad", true); !errors.Is(err, billing.ErrPasswordIncorrect) {
		t.Errorf("错密码应 ErrPasswordIncorrect: %v", err)
	}
	if err := st.DeleteAccountWithForfeit(alice.ID, "newpassword123", true); err != nil {
		t.Fatalf("确认放弃后注销失败: %v", err)
	}
	if _, ok := st.AccountByID(alice.ID); ok {
		t.Error("注销后账号应不存在")
	}
	if _, err := st.VerifyToken(newTok); !errors.Is(err, billing.ErrInvalidToken) {
		t.Errorf("注销后 token 应失效: %v", err)
	}
	anon := st.LedgerByUsername("已注销用户", 100)
	if len(anon) == 0 {
		t.Error("注销后流水应保留并去标识化")
	}
	for _, e := range anon {
		if e.Username != "已注销用户" {
			t.Errorf("去标识化流水 username 不符: %+v", e)
		}
	}
	if led := st.LedgerByUsername("alice", 100); len(led) != 0 {
		t.Errorf("注销后不应再按旧用户名查到流水，实际 %d", len(led))
	}
}

func lowerASCII(s string) string {
	b := []byte(s)
	for i := range b {
		if b[i] >= 'A' && b[i] <= 'Z' {
			b[i] += 'a' - 'A'
		}
	}
	return string(b)
}

func TestPostgresConcurrentDebitNeverOverdraws(t *testing.T) {
	st := setupAccountsStore(t)
	acc, _, err := st.Register("concurrent", "password123")
	if err != nil {
		t.Fatalf("注册失败: %v", err)
	}
	if _, err := st.SetBalance("concurrent", 100); err != nil {
		t.Fatalf("SetBalance 失败: %v", err)
	}
	var wg sync.WaitGroup
	var okCount, insufficient, other int32
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := st.DebitByAccountID(acc.ID, 10, "concurrency_probe", "")
			switch {
			case err == nil:
				atomic.AddInt32(&okCount, 1)
			case errors.Is(err, billing.ErrInsufficientBalance):
				atomic.AddInt32(&insufficient, 1)
			default:
				atomic.AddInt32(&other, 1)
			}
		}()
	}
	wg.Wait()
	if other != 0 || okCount != 10 || insufficient != 10 {
		t.Fatalf("并发扣款应正好 10 成功 10 余额不足: ok=%d insufficient=%d other=%d", okCount, insufficient, other)
	}
	if bal, _ := st.Balance(acc.ID); bal != 0 {
		t.Fatalf("并发扣款后余额应为 0，实际 %d", bal)
	}
	var delta int64
	for _, e := range st.LedgerForAccountAllForTest(t, acc.ID) {
		if e.Type == "concurrency_probe" {
			delta += e.DeltaFen
		}
	}
	if delta != -100 {
		t.Fatalf("并发流水合计应为 -100，实际 %d", delta)
	}
}

// LedgerForAccountAllForTest 读取某账号全部流水（最大值 500）。
func (s *Store) LedgerForAccountAllForTest(t *testing.T, accountID string) []billing.LedgerEntry {
	t.Helper()
	out, _ := s.LedgerForAccount(accountID, "", nil, 500)
	return out
}
