package billing

import (
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
)

func newBillingTestStore(t *testing.T, bonus int64) *Store {
	t.Helper()
	return NewStore(filepath.Join(t.TempDir(), "billing"), "test-secret-for-billing", bonus)
}

func TestRegisterLoginAndDuplicate(t *testing.T) {
	s := newBillingTestStore(t, 100)
	acc, token, err := s.Register("alice_1", "password123")
	if err != nil {
		t.Fatalf("注册失败：%v", err)
	}
	if acc.BalanceFen != 100 {
		t.Errorf("注册赠送应为 100 分，实际 %d", acc.BalanceFen)
	}
	if token == "" {
		t.Fatalf("注册应返回 token")
	}
	if _, _, err := s.Register("alice_1", "password123"); err != ErrUsernameTaken {
		t.Errorf("重名注册应回 ErrUsernameTaken，实际 %v", err)
	}
	if _, _, err := s.Register("ab", "password123"); err != ErrInvalidUsername {
		t.Errorf("过短用户名应拒绝，实际 %v", err)
	}
	if _, _, err := s.Register("bob_2", "short"); err != ErrInvalidPassword {
		t.Errorf("过短密码应拒绝，实际 %v", err)
	}
	if _, _, err := s.Authenticate("alice_1", "wrong-password"); err != ErrInvalidCredentials {
		t.Errorf("错误密码应回 ErrInvalidCredentials，实际 %v", err)
	}
	if _, _, err := s.Authenticate("nosuchuser", "password123"); err != ErrInvalidCredentials {
		t.Errorf("未知用户应回同一错误防枚举，实际 %v", err)
	}
	acc2, token2, err := s.Authenticate("alice_1", "password123")
	if err != nil || acc2.Username != "alice_1" || token2 == "" {
		t.Fatalf("正确密码应登录成功，acc=%v err=%v", acc2, err)
	}
}

func TestTokenVerifyTamperAndExpiry(t *testing.T) {
	s := newBillingTestStore(t, 100)
	acc, token, err := s.Register("carol_3", "password123")
	if err != nil {
		t.Fatalf("注册失败：%v", err)
	}
	got, err := s.VerifyToken(token)
	if err != nil || got.ID != acc.ID {
		t.Fatalf("合法 token 应校验通过，err=%v", err)
	}
	tampered := token[:len(token)-1] + "x"
	if tampered == token {
		tampered = token[:len(token)-1] + "y"
	}
	if _, err := s.VerifyToken(tampered); err != ErrInvalidToken {
		t.Errorf("篡改 token 应回 ErrInvalidToken，实际 %v", err)
	}
	if _, err := s.VerifyToken("not-a-token"); err != ErrInvalidToken {
		t.Errorf("畸形 token 应回 ErrInvalidToken，实际 %v", err)
	}
	fakeNow := time.Now().Add(TokenTTL + 24*time.Hour)
	s.now = func() time.Time { return fakeNow }
	if _, err := s.VerifyToken(token); err != ErrTokenExpired {
		t.Errorf("过期 token 应回 ErrTokenExpired，实际 %v", err)
	}
}

func TestCostFenFormula(t *testing.T) {
	cases := []struct {
		in, out int
		want    int64
	}{
		{1000, 1000, 1},
		{10000, 10000, 8},
		{1, 1, 1},
		{0, 0, 1},
		{100000, 0, 20},
		{0, 100000, 60},
	}
	for _, tc := range cases {
		if got := CostFenWithPrices(tc.in, tc.out, 0.2, 0.6); got != tc.want {
			t.Errorf("CostFenWithPrices(%d,%d) = %d，期望 %d", tc.in, tc.out, got, tc.want)
		}
	}
}
func mustSettle(t *testing.T, s *Store, accountID string, in, out int) (int64, int64, int64) {
	t.Helper()
	charged, after, over, err := s.SettleLLMCharge(accountID, NewRequestID(), "fake-model", in, out)
	if err != nil {
		t.Fatalf("结算失败：%v", err)
	}
	return charged, after, over
}

func TestSettleAndOverdraft(t *testing.T) {
	oldIn, oldOut := config.Settings.LLMPriceInputFenPer1K, config.Settings.LLMPriceOutputFenPer1K
	config.Settings.LLMPriceInputFenPer1K, config.Settings.LLMPriceOutputFenPer1K = 0.2, 0.6
	defer func() { config.Settings.LLMPriceInputFenPer1K, config.Settings.LLMPriceOutputFenPer1K = oldIn, oldOut }()
	s := newBillingTestStore(t, 100)
	acc, _, err := s.Register("dave_4", "password123")
	if err != nil {
		t.Fatalf("注册失败：%v", err)
	}
	charged, after, over := mustSettle(t, s, acc.ID, 10000, 10000)
	if charged != 8 || after != 92 || over != 0 {
		t.Fatalf("结算应扣 8 得 92，实际 charged=%d after=%d over=%d", charged, after, over)
	}
	charged, after, _ = mustSettle(t, s, acc.ID, 1, 1)
	if charged != 1 || after != 91 {
		t.Fatalf("微小用量应最低扣 1 分，实际 charged=%d after=%d", charged, after)
	}
	if _, err := s.SetBalance("dave_4", 2); err != nil {
		t.Fatalf("设余额失败：%v", err)
	}
	charged, after, over = mustSettle(t, s, acc.ID, 10000, 10000)
	if charged != 2 || after != 0 || over != 6 {
		t.Fatalf("透支结算应扣到 0 且 overdraft=6，实际 charged=%d after=%d over=%d", charged, after, over)
	}
	entries := s.LedgerByUsername("dave_4", 100)
	last := entries[len(entries)-1]
	if last.Type != LedgerLLMCharge || last.CostFen != 2 || last.OverdraftFen != 6 || last.BalanceAfter != 0 || last.RequestID == "" {
		t.Errorf("透支流水不符：%+v", last)
	}
}

func TestRedeemAndAdminOps(t *testing.T) {
	s := newBillingTestStore(t, 100)
	acc, _, err := s.Register("erin_5", "password123")
	if err != nil {
		t.Fatalf("注册失败：%v", err)
	}
	codes, err := s.CreateCodes(50, 2)
	if err != nil || len(codes) != 2 {
		t.Fatalf("生成兑换码失败：%v", err)
	}
	balance, err := s.Redeem(acc.ID, codes[0])
	if err != nil || balance != 150 {
		t.Fatalf("兑换应入账到 150，实际 balance=%d err=%v", balance, err)
	}
	if _, err := s.Redeem(acc.ID, codes[0]); err != ErrCodeUsed {
		t.Errorf("重复兑换应回 ErrCodeUsed，实际 %v", err)
	}
	if _, err := s.Redeem(acc.ID, "BILL-NOSUCHCODE"); err != ErrInvalidCode {
		t.Errorf("不存在的兑换码应回 ErrInvalidCode，实际 %v", err)
	}
	if _, err := s.TopUp("nosuchuser", 10, "x"); err != ErrUserNotFound {
		t.Errorf("给不存在用户充值应回 ErrUserNotFound，实际 %v", err)
	}
	if _, err := s.SetBalance("erin_5", -1); err != ErrInvalidAmount {
		t.Errorf("负余额设置应拒绝，实际 %v", err)
	}
	updated, err := s.SetBalance("erin_5", 33)
	if err != nil || updated.BalanceFen != 33 {
		t.Fatalf("设余额为 33 应成功，实际 %v err=%v", updated, err)
	}
}

func TestPersistenceRoundtrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "billing")
	s1 := NewStore(dir, "persist-secret", 100)
	acc, token, err := s1.Register("frank_6", "password123")
	if err != nil {
		t.Fatalf("注册失败：%v", err)
	}
	codes, _ := s1.CreateCodes(25, 1)
	if _, err := s1.Redeem(acc.ID, codes[0]); err != nil {
		t.Fatalf("兑换失败：%v", err)
	}
	mustSettle(t, s1, acc.ID, 10000, 10000)
	s2 := NewStore(dir, "persist-secret", 100)
	balance, ok := s2.Balance(acc.ID)
	if !ok || balance != 117 {
		t.Fatalf("重启恢复后余额应为 117，实际 %d ok=%v", balance, ok)
	}
	if _, err := s2.VerifyToken(token); err != nil {
		t.Errorf("同 secret 新 Store 应能验旧 token：%v", err)
	}
	if entries := s2.LedgerByUsername("frank_6", 100); len(entries) < 3 {
		t.Errorf("流水应随文件恢复，实际 %d 条", len(entries))
	}
}
func TestConcurrentSettleNeverNegative(t *testing.T) {
	oldIn, oldOut := config.Settings.LLMPriceInputFenPer1K, config.Settings.LLMPriceOutputFenPer1K
	config.Settings.LLMPriceInputFenPer1K, config.Settings.LLMPriceOutputFenPer1K = 0.2, 0.6
	defer func() { config.Settings.LLMPriceInputFenPer1K, config.Settings.LLMPriceOutputFenPer1K = oldIn, oldOut }()
	s := newBillingTestStore(t, 50)
	acc, _, err := s.Register("grace_7", "password123")
	if err != nil {
		t.Fatalf("注册失败：%v", err)
	}
	const workers = 20
	chargedCh := make(chan int64, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			charged, _, _, err := s.SettleLLMCharge(acc.ID, NewRequestID(), "fake-model", 10000, 10000)
			if err != nil {
				chargedCh <- -1
				return
			}
			chargedCh <- charged
		}()
	}
	wg.Wait()
	close(chargedCh)
	var total int64
	for c := range chargedCh {
		if c < 0 {
			t.Fatalf("并发结算出现错误")
		}
		total += c
	}
	balance, _ := s.Balance(acc.ID)
	if balance < 0 {
		t.Fatalf("并发后余额不应为负：%d", balance)
	}
	if total > 50 {
		t.Fatalf("总扣款不应超过初始余额 50，实际 %d", total)
	}
	if balance != 50-total {
		t.Fatalf("余额与总扣款不一致：balance=%d total=%d", balance, total)
	}
	for _, e := range s.LedgerByUsername("grace_7", 1000) {
		if e.BalanceAfter < 0 {
			t.Fatalf("流水出现负余额：%+v", e)
		}
	}
}

func TestUsageToday(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	s := newBillingTestStore(t, 100)
	s.now = func() time.Time { return now }
	acc, _, err := s.Register("heidi_8", "password123")
	if err != nil {
		t.Fatalf("注册失败：%v", err)
	}
	mustSettle(t, s, acc.ID, 10000, 10000)
	mustSettle(t, s, acc.ID, 10000, 10000)
	calls, cost := s.UsageToday(acc.ID)
	if calls != 2 || cost != 16 {
		t.Fatalf("今日用量应为 2 次 16 分，实际 %d/%d", calls, cost)
	}
	now = now.Add(24 * time.Hour)
	calls, cost = s.UsageToday(acc.ID)
	if calls != 0 || cost != 0 {
		t.Fatalf("跨日后今日用量应清零，实际 %d/%d", calls, cost)
	}
}
