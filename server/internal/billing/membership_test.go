package billing

import (
	"testing"
	"time"
)

func TestPurchaseMembershipInsufficientAndSuccess(t *testing.T) {
	s := newBillingTestStore(t, 100) // 注册赠送 100 分，不足以买 1000 分月卡
	acc, _, err := s.Register("vip_buyer", "password123")
	if err != nil {
		t.Fatalf("注册失败：%v", err)
	}
	if _, err := s.PurchaseMembership(acc.ID, PlanVIP30); err != ErrInsufficientBalance {
		t.Fatalf("余额不足应回 ErrInsufficientBalance，实际 %v", err)
	}
	if _, err := s.TopUp(acc.Username, 2000, "test"); err != nil {
		t.Fatalf("充值失败：%v", err)
	}
	got, err := s.PurchaseMembership(acc.ID, PlanVIP30)
	if err != nil {
		t.Fatalf("购买会员失败：%v", err)
	}
	if got.BalanceFen != 1100 {
		t.Errorf("购买后余额应为 1100，实际 %d", got.BalanceFen)
	}
	if !got.MembershipActive(time.Now()) {
		t.Errorf("购买后应为会员，expires=%v", got.MembershipExpiresAt)
	}
	if got.MembershipExpiresAt == nil || got.MembershipExpiresAt.Before(time.Now().Add(29*24*time.Hour)) {
		t.Errorf("到期时间应约为 30 天后，实际 %v", got.MembershipExpiresAt)
	}
	if _, err := s.PurchaseMembership(acc.ID, "bad-plan"); err != ErrInvalidMembershipPlan {
		t.Errorf("未知套餐应拒绝，实际 %v", err)
	}
	entries := s.LedgerByUsername(acc.Username, 10)
	if len(entries) == 0 || entries[len(entries)-1].Type != LedgerMembershipPurchase {
		t.Errorf("应写 membership_purchase 流水，实际 %+v", entries)
	}
}

func TestPurchaseMembershipStacking(t *testing.T) {
	s := newBillingTestStore(t, 100)
	acc, _, _ := s.Register("vip_stack", "password123")
	_, _ = s.TopUp(acc.Username, 5000, "test")
	first, err := s.PurchaseMembership(acc.ID, PlanVIP30)
	if err != nil {
		t.Fatalf("首次购买失败：%v", err)
	}
	second, err := s.PurchaseMembership(acc.ID, PlanVIP30)
	if err != nil {
		t.Fatalf("续费失败：%v", err)
	}
	d := second.MembershipExpiresAt.Sub(*first.MembershipExpiresAt)
	if d < 29*24*time.Hour || d > 31*24*time.Hour {
		t.Errorf("续费应叠加约 30 天，实际 %v", d)
	}
}

func TestMembershipDiscountAppliedToCheckAffordAndSettle(t *testing.T) {
	s := newBillingTestStore(t, 100)
	acc, _, _ := s.Register("vip_discount", "password123")
	_, _ = s.TopUp(acc.Username, 1000, "test")
	if _, ok := s.CheckAfford(acc.ID, 1100); !ok {
		t.Fatalf("非会员余额 1100 应可承担估算 1100")
	}
	if _, err := s.PurchaseMembership(acc.ID, PlanVIP30); err != nil {
		t.Fatalf("购买会员失败：%v", err)
	}
	balance, ok := s.CheckAfford(acc.ID, 100)
	if !ok || balance != 100 {
		t.Fatalf("会员估算 100 应折后 50 且可承担，balance=%d ok=%v", balance, ok)
	}
	charged, after, overdraft, err := s.SettleLLMCharge(acc.ID, NewRequestID(), "fake-model", 10000, 10000)
	if err != nil || overdraft != 0 {
		t.Fatalf("结算失败：err=%v overdraft=%d", err, overdraft)
	}
	// 原价 ceil((10000*0.2+10000*0.6)/1000)=8 分，半价 4 分。
	if charged != 4 {
		t.Errorf("会员折扣应扣 4 分，实际 %d", charged)
	}
	if after != balance-4 {
		t.Errorf("结算后余额应为 %d，实际 %d", balance-4, after)
	}
	var last LedgerEntry
	for _, e := range s.LedgerByUsername(acc.Username, 20) {
		if e.Type == LedgerLLMCharge {
			last = e
		}
	}
	if last.DiscountPercent != 50 || last.CostFen != 4 {
		t.Errorf("流水应记录折扣 50%% 与实际扣费 4 分，实际 %+v", last)
	}
}

func TestGrantMembershipAndActiveCount(t *testing.T) {
	s := newBillingTestStore(t, 100)
	acc, _, _ := s.Register("vip_grant", "password123")
	if s.ActiveMembers() != 0 {
		t.Fatalf("初始会员数应为 0")
	}
	got, err := s.GrantMembership(acc.Username, 10, "manual_grant")
	if err != nil {
		t.Fatalf("赠送会员失败：%v", err)
	}
	if !got.MembershipActive(time.Now()) || s.ActiveMembers() != 1 {
		t.Errorf("赠送后应为会员且计数为 1，实际 active=%v count=%d", got.MembershipActive(time.Now()), s.ActiveMembers())
	}
	if _, err := s.GrantMembership(acc.Username, 0, ""); err != ErrInvalidAmount {
		t.Errorf("0 天应拒绝，实际 %v", err)
	}
}
