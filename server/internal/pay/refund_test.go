package pay

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
)

// countingRefundProvider 统计退款调用次数的假渠道（ID 复用 mock 以便走订单既有 provider）。
type countingRefundProvider struct {
	refundCalls atomic.Int32
	outcome     RefundOutcome
}

func (c *countingRefundProvider) Info() ProviderInfo {
	return ProviderInfo{ID: ProviderMock, Label: "计数假渠道", Enabled: true}
}

func (c *countingRefundProvider) Enabled() bool { return true }

func (c *countingRefundProvider) CreatePayURL(_ context.Context, order *Order, _ string) (string, error) {
	return "/api/v1/pay/mock/" + order.ID + "/pay", nil
}

func (c *countingRefundProvider) Refund(_ context.Context, _ *Order, rec *RefundRecord, _ string) (RefundOutcome, error) {
	c.refundCalls.Add(1)
	return c.outcome, nil
}

func newRefundTestService(t *testing.T, providers []Provider) (*Service, *billing.Store, string) {
	t.Helper()
	bstore := billing.NewStore(t.TempDir(), "refund-test-secret", 100)
	acc, _, err := bstore.Register("refunduser", "password123")
	if err != nil {
		t.Fatalf("注册失败：%v", err)
	}
	credit := func(accountID string, amountFen int64, note string) (int64, error) {
		return bstore.CreditByAccountID(accountID, amountFen, billing.LedgerPaymentRecharge, note)
	}
	svc := NewService(NewStore(t.TempDir()), credit, providers, 15*time.Minute)
	svc.SetDebitFunc(func(accountID string, amountFen int64, note string) (int64, error) {
		return bstore.DebitByAccountID(accountID, amountFen, billing.LedgerPaymentRefund, note)
	})
	svc.SetBalanceFunc(func(accountID string) (int64, bool) { return bstore.Balance(accountID) })
	return svc, bstore, acc.ID
}

func paidOrderForRefundTest(t *testing.T, svc *Service, accountID string, amountFen int64) *Order {
	t.Helper()
	order, err := svc.CreateOrder(context.Background(), accountID, ProviderMock, amountFen, "127.0.0.1")
	if err != nil {
		t.Fatalf("下单失败：%v", err)
	}
	if _, err := svc.HandlePaid(order.ID, "TX-PAY-1"); err != nil {
		t.Fatalf("确认支付失败：%v", err)
	}
	got, _ := svc.store.Get(order.ID)
	return got
}

func TestServiceRefundPartialTwiceAndLimits(t *testing.T) {
	svc, bstore, accountID := newRefundTestService(t, []Provider{&MockProvider{EnabledFlag: true}})
	order := paidOrderForRefundTest(t, svc, accountID, 1000)

	res, err := svc.CreateRefund(context.Background(), order.ID, 400, true, "部分退款")
	if err != nil || res.Status != RefundSuccess || res.BalanceFen != 700 {
		t.Fatalf("部分退款应成功余额 700，实际 res=%+v err=%v", res, err)
	}
	if _, err := svc.CreateRefund(context.Background(), order.ID, 700, true, "超额"); err != ErrInvalidAmount {
		t.Fatalf("超过剩余可退应回 ErrInvalidAmount，实际 %v", err)
	}
	res, err = svc.CreateRefund(context.Background(), order.ID, 600, true, "退剩余")
	if err != nil || res.BalanceFen != 100 {
		t.Fatalf("第二次部分退款应到余额 100，实际 res=%+v err=%v", res, err)
	}
	if _, err := svc.CreateRefund(context.Background(), order.ID, 0, false, "再退"); err != ErrAlreadyRefunded {
		t.Fatalf("全额退完再退应回 ErrAlreadyRefunded，实际 %v", err)
	}
	got, _ := svc.store.Get(order.ID)
	if got.RefundedFen != 1000 || got.RefundStatus != RefundSuccess || len(got.Refunds) != 2 {
		t.Fatalf("订单退款汇总不符：refunded=%d status=%s records=%d", got.RefundedFen, got.RefundStatus, len(got.Refunds))
	}
	balance, _ := bstore.Balance(accountID)
	if balance != 100 {
		t.Fatalf("两次退款后余额应为 100，实际 %d", balance)
	}
}

func TestServiceRefundInsufficientBalanceNoChannelCall(t *testing.T) {
	counting := &countingRefundProvider{outcome: RefundOutcome{Status: RefundSuccess, ProviderRefundNo: "CNT-1"}}
	svc, bstore, accountID := newRefundTestService(t, []Provider{counting})
	order := paidOrderForRefundTest(t, svc, accountID, 1000)
	if _, err := bstore.SetBalance("refunduser", 100); err != nil {
		t.Fatalf("设低余额失败：%v", err)
	}
	if _, err := svc.CreateRefund(context.Background(), order.ID, 500, true, "退一半"); err != ErrInsufficientBalanceForRefund {
		t.Fatalf("余额不足应回 ErrInsufficientBalanceForRefund，实际 %v", err)
	}
	if counting.refundCalls.Load() != 0 {
		t.Fatalf("余额不足时不应调用渠道退款，实际调用 %d 次", counting.refundCalls.Load())
	}
	got, _ := svc.store.Get(order.ID)
	if len(got.Refunds) != 0 || got.RefundedFen != 0 {
		t.Fatalf("失败不应落退款记录，实际 %+v", got)
	}
}
