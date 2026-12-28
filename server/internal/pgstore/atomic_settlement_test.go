package pgstore

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
	"github.com/ShanWuYinShe/persona_ar/server/internal/pay"
)

func ledgerEntriesByType(st *Store, accountID, ledgerType string) []billing.LedgerEntry {
	entries, _ := st.LedgerForAccount(accountID, "", nil, 1000)
	out := make([]billing.LedgerEntry, 0)
	for _, entry := range entries {
		if entry.Type == ledgerType {
			out = append(out, entry)
		}
	}
	return out
}

func TestPostgresAtomicPaidSettlement(t *testing.T) {
	st, _ := testStore(t)
	acc, _, err := st.Register("atomic_pay_user", "password123")
	if err != nil {
		t.Fatalf("注册测试账号失败: %v", err)
	}

	var callbackCalls atomic.Int32
	svc := pay.NewService(st, func(accountID string, amountFen int64, note string) (int64, error) {
		callbackCalls.Add(1)
		return 0, errors.New("原子模式不应调用跨连接入账回调")
	}, []pay.Provider{&pay.MockProvider{EnabledFlag: true}}, 15*time.Minute)
	if !svc.EnableAtomicSettlement() {
		t.Fatal("pgstore 应支持原子结算")
	}

	order, err := svc.CreateOrder(context.Background(), acc.ID, pay.ProviderMock, 300, "127.0.0.1")
	if err != nil {
		t.Fatalf("创建订单失败: %v", err)
	}
	already, err := svc.HandlePaid(order.ID, "trade-atomic-1")
	if err != nil || already {
		t.Fatalf("首次原子支付确认失败: already=%v err=%v", already, err)
	}
	if callbackCalls.Load() != 0 {
		t.Fatalf("启用原子结算后不应执行 credit 回调，实际调用 %d 次", callbackCalls.Load())
	}

	got, ok := st.Get(order.ID)
	if !ok || got.Status != pay.OrderPaid || got.ProviderTradeNo != "trade-atomic-1" || got.PaidAt == nil {
		t.Fatalf("原子确认后订单状态不符: ok=%v %+v", ok, got)
	}
	if bal, ok := st.Balance(acc.ID); !ok || bal != 400 {
		t.Fatalf("原子支付后余额应为 100+300=400，实际 %d (ok=%v)", bal, ok)
	}
	entries := ledgerEntriesByType(st, acc.ID, billing.LedgerPaymentRecharge)
	if len(entries) != 1 {
		t.Fatalf("原子支付应写且仅写一条 payment_recharge 流水，实际 %+v", entries)
	}
	entry := entries[0]
	if entry.DeltaFen != 300 || entry.BalanceAfter != 400 || entry.Note != "mock:trade-atomic-1" || entry.RequestID != "" {
		t.Fatalf("支付流水字段不符: %+v", entry)
	}

	// 同一订单并发确认：只允许一个调用成功入账，其余返回 already=true。
	order2, err := svc.CreateOrder(context.Background(), acc.ID, pay.ProviderMock, 250, "127.0.0.1")
	if err != nil {
		t.Fatalf("创建并发订单失败: %v", err)
	}
	const workers = 10
	start := make(chan struct{})
	results := make(chan struct {
		already bool
		err     error
	}, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			already, err := svc.HandlePaid(order2.ID, "trade-atomic-concurrent")
			results <- struct {
				already bool
				err     error
			}{already: already, err: err}
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	firstSettlements := 0
	alreadyReturns := 0
	for result := range results {
		if result.err != nil {
			t.Fatalf("并发原子确认失败: %v", result.err)
		}
		if result.already {
			alreadyReturns++
		} else {
			firstSettlements++
		}
	}
	if firstSettlements != 1 || alreadyReturns != workers-1 {
		t.Fatalf("并发确认应 1 次入账 %d 次幂等，实际 settled=%d already=%d",
			workers-1, firstSettlements, alreadyReturns)
	}
	if bal, _ := st.Balance(acc.ID); bal != 650 {
		t.Fatalf("并发确认后余额只能增加一次 250，实际 %d", bal)
	}
	if entries := ledgerEntriesByType(st, acc.ID, billing.LedgerPaymentRecharge); len(entries) != 2 {
		t.Fatalf("两张已付订单应共有 2 条充值流水，实际 %+v", entries)
	}

	// 账号不存在：订单保持 pending，不能只落订单或只写流水。
	missingOrder := st.Create("acct_atomic_missing", pay.ProviderMock, 200, time.Minute)
	if already, err := st.CompletePaidAtomic(missingOrder.ID, "trade-missing-account"); !errors.Is(err, billing.ErrUserNotFound) || already {
		t.Fatalf("不存在账号应 ErrUserNotFound 且不入账: already=%v err=%v", already, err)
	}
	if got, _ := st.Get(missingOrder.ID); got.Status != pay.OrderPending {
		t.Fatalf("账号不存在导致入账失败时订单必须保持 pending: %+v", got)
	}

	// 渠道流水号冲突：订单 UPDATE 失败必须同时回滚此前余额与流水写入。
	accRollback, _, err := st.Register("atomic_rollback_user", "password123")
	if err != nil {
		t.Fatalf("注册回滚测试账号失败: %v", err)
	}
	first := st.Create(accRollback.ID, pay.ProviderMock, 200, time.Minute)
	second := st.Create(accRollback.ID, pay.ProviderMock, 300, time.Minute)
	if _, err := st.CompletePaidAtomic(first.ID, "trade-duplicate"); err != nil {
		t.Fatalf("第一张订单原子确认失败: %v", err)
	}
	if already, err := st.CompletePaidAtomic(second.ID, "trade-duplicate"); err == nil || already {
		t.Fatalf("重复渠道流水号应失败且 already=false: already=%v err=%v", already, err)
	}
	if bal, _ := st.Balance(accRollback.ID); bal != 300 {
		t.Fatalf("冲突订单必须回滚余额写入，余额应为 100+200=300，实际 %d", bal)
	}
	if entries := ledgerEntriesByType(st, accRollback.ID, billing.LedgerPaymentRecharge); len(entries) != 1 || entries[0].BalanceAfter != 300 {
		t.Fatalf("冲突订单必须回滚流水写入，实际 %+v", entries)
	}
	if got, _ := st.Get(second.ID); got.Status != pay.OrderPending || got.ProviderTradeNo != "" {
		t.Fatalf("渠道流水号冲突后第二张订单必须保持 pending: %+v", got)
	}
}

func TestPostgresAtomicRefundSettlement(t *testing.T) {
	st, _ := testStore(t)
	acc, _, err := st.Register("atomic_refund_user", "password123")
	if err != nil {
		t.Fatalf("注册测试账号失败: %v", err)
	}

	var debitCalls atomic.Int32
	svc := pay.NewService(st, func(accountID string, amountFen int64, note string) (int64, error) {
		return 0, errors.New("原子模式不应调用跨连接入账回调")
	}, []pay.Provider{&pay.MockProvider{EnabledFlag: true}}, 15*time.Minute)
	if !svc.EnableAtomicSettlement() {
		t.Fatal("pgstore 应支持原子结算")
	}
	svc.SetDebitFunc(func(accountID string, amountFen int64, note string) (int64, error) {
		debitCalls.Add(1)
		return 0, errors.New("原子模式不应调用跨连接扣款回调")
	})
	svc.SetBalanceFunc(st.Balance)

	order, err := svc.CreateOrder(context.Background(), acc.ID, pay.ProviderMock, 300, "127.0.0.1")
	if err != nil {
		t.Fatalf("创建订单失败: %v", err)
	}
	if _, err := svc.HandlePaid(order.ID, "trade-refund-atomic"); err != nil {
		t.Fatalf("支付订单失败: %v", err)
	}
	result, err := svc.CreateRefund(context.Background(), order.ID, 0, false, "全额退款")
	if err != nil {
		t.Fatalf("原子退款失败: %v", err)
	}
	if result.Status != pay.RefundSuccess || result.AmountFen != 300 || result.BalanceFen != 100 {
		t.Fatalf("原子退款结果不符: %+v", result)
	}
	if debitCalls.Load() != 0 {
		t.Fatalf("启用原子结算后不应执行 debit 回调，实际调用 %d 次", debitCalls.Load())
	}
	entries := ledgerEntriesByType(st, acc.ID, billing.LedgerPaymentRefund)
	if len(entries) != 1 {
		t.Fatalf("原子退款应写且仅写一条 payment_refund 流水，实际 %+v", entries)
	}
	refundEntry := entries[0]
	if refundEntry.DeltaFen != -300 || refundEntry.BalanceAfter != 100 ||
		!strings.HasPrefix(refundEntry.Note, "mock:MOCKR-"+result.RefundNo+":") ||
		!strings.HasSuffix(refundEntry.Note, result.RefundNo) {
		t.Fatalf("退款流水字段不符: %+v", refundEntry)
	}
	if already, err := svc.SettleRefund(order.ID, result.RefundNo, "MOCKR-"+result.RefundNo); err != nil || !already {
		t.Fatalf("重复结算应幂等 already=true: %v %v", already, err)
	}
	if entries := ledgerEntriesByType(st, acc.ID, billing.LedgerPaymentRefund); len(entries) != 1 {
		t.Fatalf("重复结算不得新增退款流水，实际 %+v", entries)
	}

	// 余额不足：退款与订单保持 processing，不写流水；补足后可对同一退款重试成功。
	order2, err := svc.CreateOrder(context.Background(), acc.ID, pay.ProviderMock, 250, "127.0.0.1")
	if err != nil {
		t.Fatalf("创建第二张订单失败: %v", err)
	}
	if _, err := svc.HandlePaid(order2.ID, "trade-refund-retry"); err != nil {
		t.Fatalf("支付第二张订单失败: %v", err)
	}
	if _, err := st.DebitByAccountID(acc.ID, 300, billing.LedgerAdminAdjust, "test consume"); err != nil {
		t.Fatalf("消费余额准备不足场景失败: %v", err)
	}
	rec := pay.RefundRecord{
		RefundNo:  "rf_atomic_retry",
		AmountFen: 250,
		Status:    pay.RefundProcessing,
		Reason:    "余额不足重试",
		CreatedAt: time.Now(),
	}
	if err := st.AppendRefund(order2.ID, rec); err != nil {
		t.Fatalf("追加待结算退款失败: %v", err)
	}
	if already, err := svc.SettleRefund(order2.ID, rec.RefundNo, "provider-retry"); !errors.Is(err, billing.ErrInsufficientBalance) || already {
		t.Fatalf("余额不足应 ErrInsufficientBalance 且 already=false: already=%v err=%v", already, err)
	}
	if bal, _ := st.Balance(acc.ID); bal != 50 {
		t.Fatalf("余额不足时不得扣款，余额应 100+250-300=50，实际 %d", bal)
	}
	got2, _ := st.Get(order2.ID)
	if got2.RefundedFen != 0 || got2.RefundStatus != pay.RefundProcessing ||
		len(got2.Refunds) != 1 || got2.Refunds[0].Status != pay.RefundProcessing {
		t.Fatalf("余额不足后订单/退款必须保持 processing: %+v", got2)
	}
	if entries := ledgerEntriesByType(st, acc.ID, billing.LedgerPaymentRefund); len(entries) != 1 {
		t.Fatalf("余额不足失败不得写入 payment_refund 流水，实际 %+v", entries)
	}

	if _, err := st.TopUp(acc.Username, 300, "补足退款余额"); err != nil {
		t.Fatalf("补足余额失败: %v", err)
	}
	const settleWorkers = 10
	settleStart := make(chan struct{})
	settleResults := make(chan struct {
		already bool
		err     error
	}, settleWorkers)
	var settleWG sync.WaitGroup
	for i := 0; i < settleWorkers; i++ {
		settleWG.Add(1)
		go func() {
			defer settleWG.Done()
			<-settleStart
			already, err := svc.SettleRefund(order2.ID, rec.RefundNo, "provider-retry")
			settleResults <- struct {
				already bool
				err     error
			}{already: already, err: err}
		}()
	}
	close(settleStart)
	settleWG.Wait()
	close(settleResults)
	settledOnce := 0
	alreadySettled := 0
	for result := range settleResults {
		if result.err != nil {
			t.Fatalf("补足余额后并发结算失败: %v", result.err)
		}
		if result.already {
			alreadySettled++
		} else {
			settledOnce++
		}
	}
	if settledOnce != 1 || alreadySettled != settleWorkers-1 {
		t.Fatalf("并发退款结算应只扣款一次，其余幂等: settled=%d already=%d", settledOnce, alreadySettled)
	}
	if bal, _ := st.Balance(acc.ID); bal != 100 {
		t.Fatalf("并发重试退款后余额应为 50+300-250=100，实际 %d", bal)
	}
	got2, _ = st.Get(order2.ID)
	if got2.RefundedFen != 250 || got2.RefundStatus != pay.RefundSuccess ||
		got2.Refunds[0].Status != pay.RefundSuccess || got2.Refunds[0].ProviderRefundNo != "provider-retry" {
		t.Fatalf("重试结算后订单/退款状态不符: %+v", got2)
	}
	if entries := ledgerEntriesByType(st, acc.ID, billing.LedgerPaymentRefund); len(entries) != 2 || entries[0].DeltaFen != -250 {
		t.Fatalf("重试成功应新增且仅新增一条 -250 退款流水，实际 %+v", entries)
	}
}
