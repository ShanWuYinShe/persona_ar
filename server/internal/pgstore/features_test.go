package pgstore

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
)

func TestPostgresRedeemCodes(t *testing.T) {
	st := setupAccountsStore(t)
	acc, _, err := st.Register("codesuser", "password123")
	if err != nil {
		t.Fatalf("注册失败: %v", err)
	}
	for _, c := range []struct {
		amount int64
		count  int
		name   string
	}{{-1, 1, "负金额"}, {0, 1, "零金额"}, {100, 0, "零个数"}, {100, 1001, "超上限"}} {
		if _, err := st.CreateCodes(c.amount, c.count); !errors.Is(err, billing.ErrInvalidAmount) {
			t.Errorf("%s 应 ErrInvalidAmount，实际 %v", c.name, err)
		}
	}
	codes, err := st.CreateCodes(500, 3)
	if err != nil || len(codes) != 3 || codes[0] == codes[1] || codes[0][:5] != "BILL-" {
		t.Fatalf("CreateCodes 结果不符: %v %v", codes, err)
	}
	if bal, err := st.Redeem(acc.ID, "  "+codes[0]+"  "); err != nil || bal != 600 {
		t.Fatalf("Redeem 成功应 600，实际 %d %v", bal, err)
	}
	if _, err := st.Redeem(acc.ID, codes[0]); !errors.Is(err, billing.ErrCodeUsed) {
		t.Errorf("重复兑换应 ErrCodeUsed: %v", err)
	}
	if _, err := st.Redeem(acc.ID, "NOPE"); !errors.Is(err, billing.ErrInvalidCode) {
		t.Errorf("未知码应 ErrInvalidCode: %v", err)
	}
	if _, err := st.Redeem("acct_missing", codes[1]); !errors.Is(err, billing.ErrUserNotFound) {
		t.Errorf("未知账号应 ErrUserNotFound: %v", err)
	}
	if bal, err := st.Redeem(acc.ID, codes[1]); err != nil || bal != 1100 {
		t.Fatalf("未被使用的码应仍可兑换: %d %v", bal, err)
	}
	if led := st.LedgerByUsername("codesuser", 100); led[len(led)-1].Type != billing.LedgerRedeem || led[len(led)-1].DeltaFen != 500 {
		t.Errorf("兑换流水不符: %+v", led[len(led)-1])
	}

	// 同一个码被并发兑换时只能成功一次。
	one, _ := st.CreateCodes(70, 1)
	var okN, usedN, otherN int32
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := st.Redeem(acc.ID, one[0])
			switch {
			case err == nil:
				atomic.AddInt32(&okN, 1)
			case errors.Is(err, billing.ErrCodeUsed):
				atomic.AddInt32(&usedN, 1)
			default:
				atomic.AddInt32(&otherN, 1)
			}
		}()
	}
	wg.Wait()
	if okN != 1 || usedN != 9 || otherN != 0 {
		t.Fatalf("并发兑换应 1 成功 9 已用: ok=%d used=%d other=%d", okN, usedN, otherN)
	}
	if bal, _ := st.Balance(acc.ID); bal != 1170 {
		t.Fatalf("并发兑换后余额应为 1170，实际 %d", bal)
	}
}

func TestPostgresMembership(t *testing.T) {
	st := setupAccountsStore(t)
	acc, _, err := st.Register("vipuser", "password123")
	if err != nil {
		t.Fatalf("注册失败: %v", err)
	}
	if _, err := st.PurchaseMembership(acc.ID, "nope"); !errors.Is(err, billing.ErrInvalidMembershipPlan) {
		t.Errorf("未知套餐应 ErrInvalidMembershipPlan: %v", err)
	}
	if _, err := st.SetBalance("vipuser", 1500); err != nil {
		t.Fatalf("SetBalance 失败: %v", err)
	}
	got, err := st.PurchaseMembership(acc.ID, billing.PlanVIP30)
	if err != nil || got.BalanceFen != 500 || got.MembershipPlan != billing.PlanVIP30 || got.MembershipExpiresAt == nil {
		t.Fatalf("购买月卡失败: %v %+v", err, got)
	}
	firstExpiry := *got.MembershipExpiresAt
	if d := time.Until(firstExpiry); d < 29*24*time.Hour || d > 31*24*time.Hour {
		t.Errorf("首次月卡到期应约 30 天后，实际剩余 %v", d)
	}
	if n := st.ActiveMembers(); n != 1 {
		t.Errorf("ActiveMembers 应 1，实际 %d", n)
	}
	if led := st.LedgerByUsername("vipuser", 100); led[len(led)-1].Type != billing.LedgerMembershipPurchase || led[len(led)-1].Note != "vip30:30" || led[len(led)-1].DeltaFen != -1000 {
		t.Errorf("会员购买流水不符: %+v", led[len(led)-1])
	}
	// 会员折扣：100 分按 5 折预授权需 50。余额调为 40 时 80 分应够、100 分不够。
	if _, err := st.SetBalance("vipuser", 40); err != nil {
		t.Fatalf("SetBalance 失败: %v", err)
	}
	if _, ok := st.CheckAfford(acc.ID, 80); !ok {
		t.Error("会员折后 40 分应可承担 est=80")
	}
	if _, ok := st.CheckAfford(acc.ID, 100); ok {
		t.Error("会员折后 50 分不应能承担 est=100（余额 40）")
	}
	// 续费从当前到期时间叠加。
	if _, err := st.SetBalance("vipuser", 5000); err != nil {
		t.Fatalf("SetBalance 失败: %v", err)
	}
	renewed, err := st.PurchaseMembership(acc.ID, billing.PlanVIP30)
	if err != nil || renewed.MembershipExpiresAt == nil {
		t.Fatalf("续费失败: %v", err)
	}
	if gap := renewed.MembershipExpiresAt.Sub(firstExpiry); gap < 30*24*time.Hour-time.Second || gap > 30*24*time.Hour+time.Second {
		t.Errorf("续费应叠加约 30 天，实际 %v", gap)
	}
	if _, err := st.SetBalance("vipuser", 0); err != nil {
		t.Fatalf("SetBalance 失败: %v", err)
	}
	if _, err := st.PurchaseMembership(acc.ID, billing.PlanVIP30); !errors.Is(err, billing.ErrInsufficientBalance) {
		t.Errorf("余额不足应 ErrInsufficientBalance: %v", err)
	}
	for _, days := range []int{0, -1, 3651} {
		if _, err := st.GrantMembership("vipuser", days, ""); !errors.Is(err, billing.ErrInvalidAmount) {
			t.Errorf("days=%d 应 ErrInvalidAmount: %v", days, err)
		}
	}
	if _, err := st.GrantMembership("nobody", 5, ""); !errors.Is(err, billing.ErrUserNotFound) {
		t.Errorf("未知用户应 ErrUserNotFound: %v", err)
	}
	granted, err := st.GrantMembership("vipuser", 10, "")
	if err != nil || granted.MembershipExpiresAt == nil {
		t.Fatalf("GrantMembership 失败: %v", err)
	}
	if gap := granted.MembershipExpiresAt.Sub(*renewed.MembershipExpiresAt); gap < 10*24*time.Hour-time.Second || gap > 10*24*time.Hour+time.Second {
		t.Errorf("赠送 10 天应叠加约 10 天，实际 %v", gap)
	}
	if led := st.LedgerByUsername("vipuser", 100); led[len(led)-1].Type != billing.LedgerAdminMembership || led[len(led)-1].Note != "admin_grant:10d" || led[len(led)-1].DeltaFen != 0 {
		t.Errorf("赠送会员流水不符: %+v", led[len(led)-1])
	}
	custom, err := st.GrantMembership("vipuser", 5, "event bonus")
	if err != nil {
		t.Fatalf("自定义备注赠送失败: %v", err)
	}
	if led := st.LedgerByUsername("vipuser", 100); led[len(led)-1].Note != "event bonus" {
		t.Errorf("自定义备注未写入流水: %+v", led[len(led)-1])
	}
	if gap := custom.MembershipExpiresAt.Sub(*granted.MembershipExpiresAt); gap < 5*24*time.Hour-time.Second || gap > 5*24*time.Hour+time.Second {
		t.Errorf("再次赠送 5 天应叠加约 5 天，实际 %v", gap)
	}
	if n := st.ActiveMembers(); n != 1 {
		t.Errorf("ActiveMembers 应仍为 1，实际 %d", n)
	}
}

func TestPostgresCheckin(t *testing.T) {
	st := setupAccountsStore(t)
	acc, _, err := st.Register("checkinuser", "password123")
	if err != nil {
		t.Fatalf("注册失败: %v", err)
	}
	if today, streak, amt := st.CheckinStreak(acc.ID); today || streak != 0 || amt != 0 {
		t.Fatalf("初始签到状态应为 0/0/0: %v %d %d", today, streak, amt)
	}
	res, err := st.Checkin(acc.ID)
	if err != nil || res.AmountFen != 10 || res.Streak != 1 || res.BalanceFen != 110 {
		t.Fatalf("首次签到结果不符: %+v %v", res, err)
	}
	if today, streak, amt := st.CheckinStreak(acc.ID); !today || streak != 1 || amt != 10 {
		t.Errorf("签到后 CheckinStreak 不符: %v %d %d", today, streak, amt)
	}
	if res, err := st.Checkin(acc.ID); !errors.Is(err, billing.ErrAlreadyCheckedIn) || res == nil || !res.AlreadyCheckedIn || res.Streak != 1 {
		t.Errorf("重复签到应 ErrAlreadyCheckedIn 且返回当前状态: %+v %v", res, err)
	}
	if bal, _ := st.Balance(acc.ID); bal != 110 {
		t.Errorf("重复签到不应再送钱，余额应为 110，实际 %d", bal)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// 模拟昨天签过 4 天：今天应续到 5。
	now := time.Now()
	_, err = st.Pool().Exec(ctx, `UPDATE accounts SET last_checkin_day=$2, checkin_streak=4 WHERE id=$1`, acc.ID, shanghaiDay(now.AddDate(0, 0, -1)))
	if err != nil {
		t.Fatalf("构造昨日签到状态失败: %v", err)
	}
	if today, streak, amt := st.CheckinStreak(acc.ID); today || streak != 4 || amt != 0 {
		t.Errorf("昨天签到的状态应为 false/4/0: %v %d %d", today, streak, amt)
	}
	res, err = st.Checkin(acc.ID)
	if err != nil || res.Streak != 5 || res.AmountFen != 10 {
		t.Errorf("连续签到应为第 5 天: %+v %v", res, err)
	}
	// 断签两天后重新从 1 开始。
	_, err = st.Pool().Exec(ctx, `UPDATE accounts SET last_checkin_day=$2, checkin_streak=9 WHERE id=$1`, acc.ID, shanghaiDay(now.AddDate(0, 0, -3)))
	if err != nil {
		t.Fatalf("构造断签状态失败: %v", err)
	}
	if today, streak, amt := st.CheckinStreak(acc.ID); today || streak != 0 || amt != 0 {
		t.Errorf("断签后应显示 false/0/0: %v %d %d", today, streak, amt)
	}
	res, err = st.Checkin(acc.ID)
	if err != nil || res.Streak != 1 || res.AmountFen != 10 {
		t.Errorf("断签后重签应 streak=1: %+v %v", res, err)
	}
	if _, err := st.Checkin("acct_missing"); !errors.Is(err, billing.ErrUserNotFound) {
		t.Errorf("未知账号应 ErrUserNotFound: %v", err)
	}
}
