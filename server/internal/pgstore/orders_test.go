package pgstore

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ShanWuYinShe/persona_ar/server/internal/pay"
)

func TestPostgresOrderLifecycleAndPaidIdempotency(t *testing.T) {
	st, _ := testStore(t)
	order := st.Create("acct_1", pay.ProviderMock, 500, 15*time.Minute)
	if !strings.HasPrefix(order.ID, "pay_") || order.Status != pay.OrderPending || order.AccountID != "acct_1" || order.AmountFen != 500 {
		t.Fatalf("Create 订单返回不符: %+v", order)
	}
	if gap := order.ExpiresAt.Sub(order.CreatedAt); gap != 15*time.Minute {
		t.Errorf("订单 TTL 应为 15m，实际 %v", gap)
	}
	if _, ok := st.Get("pay_missing"); ok {
		t.Error("不存在的订单应返回 false")
	}
	st.SetPayURL(order.ID, "/api/v1/pay/mock/"+order.ID+"/pay")
	got, ok := st.Get(order.ID)
	if !ok || got.PayURL != "/api/v1/pay/mock/"+order.ID+"/pay" || got.Status != pay.OrderPending || len(got.Refunds) != 0 {
		t.Fatalf("Get 订单不符: ok=%v %+v", ok, got)
	}

	// 过期读取惰性转 closed。
	expired := st.Create("acct_1", pay.ProviderMock, 200, -time.Second)
	if got, ok := st.Get(expired.ID); !ok || got.Status != pay.OrderClosed {
		t.Fatalf("过期订单读取应转 closed: %+v", got)
	}
	// 渠道失败订单 MarkFailed。
	failed := st.Create("acct_1", pay.ProviderWechat, 300, time.Minute)
	st.MarkFailed(failed.ID)
	if got, _ := st.Get(failed.ID); got.Status != pay.OrderFailed {
		t.Fatalf("MarkFailed 后应为 failed: %+v", got)
	}
	if _, err := st.CompletePaid(failed.ID, "T-FAILED", nil); !errors.Is(err, pay.ErrOrderNotPending) {
		t.Errorf("failed 订单确认应 ErrOrderNotPending: %v", err)
	}
	if _, err := st.CompletePaid("pay_missing", "T", nil); !errors.Is(err, pay.ErrOrderNotFound) {
		t.Errorf("不存在订单确认应 ErrOrderNotFound: %v", err)
	}
	// 已过期订单 CompletePaid 应转 closed 并返回 ErrOrderExpired。
	expired2 := st.Create("acct_1", pay.ProviderWechat, 100, -time.Second)
	if _, err := st.CompletePaid(expired2.ID, "T-EXP", nil); !errors.Is(err, pay.ErrOrderExpired) {
		t.Errorf("过期订单确认应 ErrOrderExpired: %v", err)
	}
	if got, _ := st.Get(expired2.ID); got.Status != pay.OrderClosed {
		t.Errorf("过期确认后订单应为 closed: %+v", got)
	}

	// 入账回调失败：订单保持 pending，可重试。
	callbackCalls := 0
	cbErr := errors.New("ledger unavailable")
	if already, err := st.CompletePaid(order.ID, "wx-1", func(o *pay.Order) error {
		callbackCalls++
		if o.Status != pay.OrderPaid || o.ProviderTradeNo != "wx-1" || o.PaidAt == nil {
			t.Errorf("回调看到的状态应为待落 paid 副本: %+v", o)
		}
		return cbErr
	}); !errors.Is(err, cbErr) || already {
		t.Fatalf("回调失败应透传错误且 already=false: already=%v err=%v", already, err)
	}
	if callbackCalls != 1 {
		t.Errorf("回调应调用 1 次，实际 %d", callbackCalls)
	}
	got, _ = st.Get(order.ID)
	if got.Status != pay.OrderPending || got.ProviderTradeNo != "" || got.PaidAt != nil {
		t.Fatalf("回调失败后订单必须回滚为 pending: %+v", got)
	}
	// 成功确认；随后重复通知幂等，不再进入回调。
	if already, err := st.CompletePaid(order.ID, "wx-1", func(o *pay.Order) error { callbackCalls++; return nil }); err != nil || already {
		t.Fatalf("首次成功确认应 already=false err=nil: %v %v", already, err)
	}
	if callbackCalls != 2 {
		t.Errorf("成功后回调累计应 2 次，实际 %d", callbackCalls)
	}
	got, _ = st.Get(order.ID)
	if got.Status != pay.OrderPaid || got.ProviderTradeNo != "wx-1" || got.PaidAt == nil || got.PayURL == "" {
		t.Fatalf("支付成功订单状态不符: %+v", got)
	}
	if already, err := st.CompletePaid(order.ID, "wx-2", func(o *pay.Order) error { callbackCalls++; return nil }); err != nil || !already {
		t.Fatalf("重复确认应 already=true err=nil: %v %v", already, err)
	}
	if callbackCalls != 2 {
		t.Errorf("重复通知不应再调用入账回调，实际调用 %d 次", callbackCalls)
	}
	got, _ = st.Get(order.ID)
	if got.ProviderTradeNo != "wx-1" {
		t.Errorf("重复通知不应覆盖渠道流水号: %+v", got)
	}
	if n := st.PaidCount(); n != 1 {
		t.Errorf("PaidCount 应为 1，实际 %d", n)
	}
	all := st.AllOrders()
	if len(all) != 4 {
		t.Fatalf("AllOrders 应有 4 张订单，实际 %d", len(all))
	}
}

func TestPostgresRefundsLifecycle(t *testing.T) {
	st, _ := testStore(t)
	order := st.Create("acct_2", pay.ProviderMock, 500, time.Minute)
	if _, err := st.CompletePaid(order.ID, "trade-1", nil); err != nil {
		t.Fatalf("准备已付订单失败: %v", err)
	}
	base := time.Now().UTC().Truncate(time.Second)
	bad := pay.RefundRecord{RefundNo: "rf_bad", AmountFen: 0, Status: pay.RefundProcessing, CreatedAt: base}
	if err := st.AppendRefund(order.ID, bad); !errors.Is(err, pay.ErrInvalidAmount) {
		t.Errorf("金额 0 应 ErrInvalidAmount: %v", err)
	}
	bad.AmountFen = 501
	if err := st.AppendRefund(order.ID, bad); !errors.Is(err, pay.ErrInvalidAmount) {
		t.Errorf("超可退金额应 ErrInvalidAmount: %v", err)
	}
	if err := st.AppendRefund("pay_missing", bad); !errors.Is(err, pay.ErrOrderNotFound) {
		t.Errorf("不存在订单追加退款应 ErrOrderNotFound: %v", err)
	}

	r1 := pay.RefundRecord{RefundNo: "rf_t1", AmountFen: 200, Status: pay.RefundProcessing, Reason: "partial", CreatedAt: base}
	if err := st.AppendRefund(order.ID, r1); err != nil {
		t.Fatalf("追加退款失败: %v", err)
	}
	got, _ := st.Get(order.ID)
	if len(got.Refunds) != 1 || got.Refunds[0].RefundNo != "rf_t1" || got.Refunds[0].Reason != "partial" || got.RefundNo != "rf_t1" || got.RefundStatus != pay.RefundProcessing || got.RefundedFen != 0 {
		t.Fatalf("追加退款后订单不符: %+v", got)
	}
	rPending := pay.RefundRecord{RefundNo: "rf_t_pending", AmountFen: 100, Status: pay.RefundProcessing, CreatedAt: base.Add(time.Second)}
	if err := st.AppendRefund(order.ID, rPending); !errors.Is(err, pay.ErrRefundInProgress) {
		t.Errorf("存在处理中退款应 ErrRefundInProgress: %v", err)
	}
	if _, _, ok := st.FindRefund(order.ID, "rf_missing"); ok {
		t.Error("FindRefund 不存在退款应 false")
	}
	if _, _, ok := st.FindRefundByNo("rf_missing"); ok {
		t.Error("FindRefundByNo 不存在退款应 false")
	}
	fo, fr, ok := st.FindRefund(order.ID, "rf_t1")
	if !ok || fo.ID != order.ID || len(fo.Refunds) != 1 || fr.AmountFen != 200 || fr.Status != pay.RefundProcessing {
		t.Fatalf("FindRefund 不符: ok=%v %+v %+v", ok, fo, fr)
	}
	bo, br, ok := st.FindRefundByNo("rf_t1")
	if !ok || bo.ID != order.ID || br.RefundNo != "rf_t1" {
		t.Fatalf("FindRefundByNo 不符: ok=%v %+v %+v", ok, bo, br)
	}
	if _, err := st.CompleteRefund("pay_missing", "rf_t1", "p", nil); !errors.Is(err, pay.ErrOrderNotFound) {
		t.Errorf("不存在订单结算退款应 ErrOrderNotFound: %v", err)
	}
	if _, err := st.CompleteRefund(order.ID, "rf_missing", "p", nil); !errors.Is(err, pay.ErrRefundNotFound) {
		t.Errorf("不存在退款记录应 ErrRefundNotFound: %v", err)
	}

	// 扣款失败：保持 processing，不计入已退。
	debitErr := errors.New("debit down")
	debitCalls := 0
	if already, err := st.CompleteRefund(order.ID, "rf_t1", "prov-t1", func(o *pay.Order, r *pay.RefundRecord) error {
		debitCalls++
		if r.AmountFen != 200 || r.Status != pay.RefundProcessing {
			t.Errorf("扣款回调入参不符: %+v", r)
		}
		return debitErr
	}); !errors.Is(err, debitErr) || already {
		t.Fatalf("扣款失败应透传错误: already=%v err=%v", already, err)
	}
	got, _ = st.Get(order.ID)
	if got.RefundedFen != 0 || got.RefundedAt != nil || got.RefundStatus != pay.RefundProcessing || got.Refunds[0].Status != pay.RefundProcessing || got.Refunds[0].FinishedAt != nil {
		t.Fatalf("扣款失败后退款状态必须仍为 processing: %+v", got)
	}
	// 扣款成功结算。
	debitCalls = 0
	var debited int64
	if already, err := st.CompleteRefund(order.ID, "rf_t1", "prov-t1", func(o *pay.Order, r *pay.RefundRecord) error {
		debitCalls++
		debited = r.AmountFen
		return nil
	}); err != nil || already {
		t.Fatalf("首次结算应 already=false err=nil: %v %v", already, err)
	}
	if debitCalls != 1 || debited != 200 {
		t.Errorf("结算应调用扣款一次且扣 200，实际 %d / %d", debitCalls, debited)
	}
	got, _ = st.Get(order.ID)
	if got.RefundedFen != 200 || got.RefundedAt == nil || got.RefundStatus != pay.RefundSuccess || got.RefundNo != "rf_t1" || got.Refunds[0].Status != pay.RefundSuccess || got.Refunds[0].ProviderRefundNo != "prov-t1" || got.Refunds[0].FinishedAt == nil {
		t.Fatalf("结算成功后订单/退款不符: %+v", got)
	}
	if already, err := st.CompleteRefund(order.ID, "rf_t1", "prov-t1", func(o *pay.Order, r *pay.RefundRecord) error { debitCalls++; return nil }); err != nil || !already {
		t.Fatalf("重复结算应 already=true err=nil: %v %v", already, err)
	}
	if debitCalls != 1 {
		t.Errorf("重复结算不应再次扣款，实际 %d", debitCalls)
	}
	got, _ = st.Get(order.ID)
	if got.RefundedFen != 200 {
		t.Errorf("重复结算不应重复累计已退: %d", got.RefundedFen)
	}
	if err := st.AppendRefund(order.ID, pay.RefundRecord{RefundNo: "rf_t1", AmountFen: 100, Status: pay.RefundProcessing, CreatedAt: base.Add(1500 * time.Millisecond)}); err == nil || !strings.Contains(err.Error(), "退款号重复") {
		t.Errorf("重复退款号应被拒绝并提示退款号重复: %v", err)
	}

	// 第二笔退款被渠道标记失败：不计入已退，之后可继续发起剩余退款。
	r2 := pay.RefundRecord{RefundNo: "rf_t2", AmountFen: 300, Status: pay.RefundProcessing, Reason: "full", CreatedAt: base.Add(2 * time.Second)}
	if err := st.AppendRefund(order.ID, r2); err != nil {
		t.Fatalf("第二笔退款追加失败: %v", err)
	}
	if !st.MarkRefundFailed(order.ID, "rf_t2", "channel reject") {
		t.Fatal("MarkRefundFailed 应返回 true")
	}
	if st.MarkRefundFailed(order.ID, "rf_t2", "again") {
		t.Error("已失败退款再次标记应 false")
	}
	if st.MarkRefundFailed(order.ID, "rf_t1", "x") {
		t.Error("已成功退款不可标记失败")
	}
	got, _ = st.Get(order.ID)
	if got.RefundedFen != 200 || got.RefundNo != "rf_t2" || got.RefundStatus != pay.RefundFailed || len(got.Refunds) != 2 || got.Refunds[1].Status != pay.RefundFailed || got.Refunds[1].FailureReason != "channel reject" || got.Refunds[1].FinishedAt == nil {
		t.Fatalf("失败退款状态不符: %+v", got)
	}
	if _, err := st.CompleteRefund(order.ID, "rf_t2", "p2", nil); !errors.Is(err, pay.ErrRefundNotPending) {
		t.Errorf("失败退款结算应 ErrRefundNotPending: %v", err)
	}

	// 失败后仍可退剩余 300；再退 300 后已全额，不能再追加。
	r3 := pay.RefundRecord{RefundNo: "rf_t3", AmountFen: 300, Status: pay.RefundProcessing, Reason: "retry", CreatedAt: base.Add(3 * time.Second)}
	if err := st.AppendRefund(order.ID, r3); err != nil {
		t.Fatalf("失败后重新发起退款失败: %v", err)
	}
	if already, err := st.CompleteRefund(order.ID, "rf_t3", "prov-t3", nil); err != nil || already {
		t.Fatalf("结算第三笔应成功: %v %v", already, err)
	}
	got, _ = st.Get(order.ID)
	if got.RefundedFen != 500 || got.RefundNo != "rf_t3" || got.RefundStatus != pay.RefundSuccess {
		t.Fatalf("全额退款后汇总不符: %+v", got)
	}
	r4 := pay.RefundRecord{RefundNo: "rf_t4", AmountFen: 1, Status: pay.RefundProcessing, CreatedAt: base.Add(4 * time.Second)}
	if err := st.AppendRefund(order.ID, r4); !errors.Is(err, pay.ErrAlreadyRefunded) {
		t.Errorf("全额退款后再退应 ErrAlreadyRefunded: %v", err)
	}
	list := st.ListRefunds(2)
	if len(list) != 2 || list[0].RefundNo != "rf_t3" || list[1].RefundNo != "rf_t2" || list[0].OrderID != order.ID || list[0].AccountID != "acct_2" || list[0].Provider != pay.ProviderMock || list[0].AmountFen != 300 {
		t.Fatalf("ListRefunds(2) 不符: %+v", list)
	}
	if all := st.ListRefunds(0); len(all) != 3 {
		t.Errorf("ListRefunds(0) 应返回全部 3 条退款，实际 %d", len(all))
	}
	if all := st.AllOrders(); len(all) != 1 || len(all[0].Refunds) != 3 {
		t.Errorf("AllOrders 应含 1 单 3 退款: %+v", all)
	}
}

func TestPostgresPayServiceFlow(t *testing.T) {
	st, _ := testStore(t)
	var mu sync.Mutex
	balances := map[string]int64{}
	credit := func(accountID string, amountFen int64, note string) (int64, error) {
		mu.Lock()
		defer mu.Unlock()
		balances[accountID] += amountFen
		return balances[accountID], nil
	}
	svc := pay.NewService(st, credit, []pay.Provider{&pay.MockProvider{EnabledFlag: true}}, 15*time.Minute)
	svc.SetBalanceFunc(func(accountID string) (int64, bool) {
		mu.Lock()
		defer mu.Unlock()
		v, ok := balances[accountID]
		return v, ok
	})
	svc.SetDebitFunc(func(accountID string, amountFen int64, note string) (int64, error) {
		mu.Lock()
		defer mu.Unlock()
		if balances[accountID] < amountFen {
			return balances[accountID], errors.New("insufficient balance")
		}
		balances[accountID] -= amountFen
		return balances[accountID], nil
	})
	ctx := context.Background()
	order, err := svc.CreateOrder(ctx, "acct_svc", pay.ProviderMock, 500, "127.0.0.1")
	if err != nil || order.Status != pay.OrderPending || order.PayURL != "/api/v1/pay/mock/"+order.ID+"/pay" {
		t.Fatalf("CreateOrder 失败: %v %+v", err, order)
	}
	if _, err := svc.GetOwnOrder(order.ID, "other_account"); !errors.Is(err, pay.ErrOrderNotFound) {
		t.Errorf("他人查单应按不存在处理: %v", err)
	}
	paid, already, err := svc.HandleMockPay(order.ID, "acct_svc")
	if err != nil || already || paid.Status != pay.OrderPaid || paid.ProviderTradeNo != "MOCK-"+order.ID {
		t.Fatalf("HandleMockPay 首次不符: %v %v %+v", already, err, paid)
	}
	if balances["acct_svc"] != 500 {
		t.Errorf("支付后余额应 500，实际 %d", balances["acct_svc"])
	}
	_, already2, err := svc.HandleMockPay(order.ID, "acct_svc")
	if err != nil || !already2 {
		t.Errorf("重复模拟支付应幂等 already=true: %v %v", already2, err)
	}
	if balances["acct_svc"] != 500 || svc.PaidOrdersCount() != 1 {
		t.Errorf("重复支付后余额应仍 500 且 PaidOrdersCount=1: %d/%d", balances["acct_svc"], svc.PaidOrdersCount())
	}
	res, err := svc.CreateRefund(ctx, order.ID, 0, false, "full refund")
	if err != nil || res.Status != pay.RefundSuccess || res.AmountFen != 500 || res.BalanceFen != 0 {
		t.Fatalf("全额退款结果不符: %v %+v", err, res)
	}
	if balances["acct_svc"] != 0 {
		t.Errorf("退款后余额应 0，实际 %d", balances["acct_svc"])
	}
	if _, err := svc.CreateRefund(ctx, order.ID, 1, true, "again"); !errors.Is(err, pay.ErrAlreadyRefunded) {
		t.Errorf("全额退款后再退应 ErrAlreadyRefunded: %v", err)
	}

	// 并发全额退款/结算：同一笔退款只会扣款一次。
	order2, err := svc.CreateOrder(ctx, "acct_conc", pay.ProviderMock, 300, "127.0.0.1")
	if err != nil {
		t.Fatalf("CreateOrder 2 失败: %v", err)
	}
	if _, _, err := svc.HandleMockPay(order2.ID, "acct_conc"); err != nil {
		t.Fatalf("支付订单 2 失败: %v", err)
	}
	if _, err := svc.CreateRefund(ctx, order2.ID, 100, true, "partial"); err != nil {
		t.Fatalf("部分退款失败: %v", err)
	}
	// 100 元部分退款可能已结算；用 store 查看当前状态。
	got2, _ := st.Get(order2.ID)
	if got2.RefundedFen != 100 || balances["acct_conc"] != 200 {
		t.Errorf("部分退款后余额/已退不符: %d / %d", balances["acct_conc"], got2.RefundedFen)
	}
}

func TestPostgresConcurrentRefundGuards(t *testing.T) {
	st, _ := testStore(t)
	order := st.Create("acct_conc_refund", pay.ProviderMock, 500, time.Minute)
	if _, err := st.CompletePaid(order.ID, "trade-conc", nil); err != nil {
		t.Fatalf("准备已付订单失败: %v", err)
	}
	// 两笔各自合法（300<=500）的退款并发追加：只能有一笔进入 processing。
	var wg sync.WaitGroup
	var okN, inProgressN, otherN int32
	var winnerNo string
	var winnerMu sync.Mutex
	start := make(chan struct{})
	for i := 0; i < 2; i++ {
		refundNo := "rf_conc_" + string(rune('a'+i))
		wg.Add(1)
		go func(no string) {
			defer wg.Done()
			<-start
			err := st.AppendRefund(order.ID, pay.RefundRecord{RefundNo: no, AmountFen: 300, Status: pay.RefundProcessing, CreatedAt: time.Now()})
			switch {
			case err == nil:
				atomic.AddInt32(&okN, 1)
				winnerMu.Lock()
				winnerNo = no
				winnerMu.Unlock()
			case errors.Is(err, pay.ErrRefundInProgress):
				atomic.AddInt32(&inProgressN, 1)
			default:
				atomic.AddInt32(&otherN, 1)
			}
		}(refundNo)
	}
	close(start)
	wg.Wait()
	if okN != 1 || inProgressN != 1 || otherN != 0 {
		t.Fatalf("并发追加退款应 1 成功 1 处理中: ok=%d inprogress=%d other=%d", okN, inProgressN, otherN)
	}
	winnerMu.Lock()
	refundNo := winnerNo
	winnerMu.Unlock()
	// 同一退款并发结算：只允许一个调用执行 debit 回调。
	var debitCalls int32
	var settledN, alreadyN, settleErrN int32
	start2 := make(chan struct{})
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start2
			already, err := st.CompleteRefund(order.ID, refundNo, "provider-rf-"+refundNo, func(o *pay.Order, r *pay.RefundRecord) error {
				atomic.AddInt32(&debitCalls, 1)
				time.Sleep(10 * time.Millisecond)
				return nil
			})
			if err != nil {
				atomic.AddInt32(&settleErrN, 1)
			} else if already {
				atomic.AddInt32(&alreadyN, 1)
			} else {
				atomic.AddInt32(&settledN, 1)
			}
		}()
	}
	close(start2)
	wg.Wait()
	if settledN != 1 || alreadyN != 9 || settleErrN != 0 || debitCalls != 1 {
		t.Fatalf("并发结算应 1 次扣款 9 次幂等: settled=%d already=%d err=%d debit=%d", settledN, alreadyN, settleErrN, debitCalls)
	}
	got, _ := st.Get(order.ID)
	if got.RefundedFen != 300 || len(got.Refunds) != 1 || got.Refunds[0].Status != pay.RefundSuccess {
		t.Fatalf("并发结算后订单状态不符: %+v", got)
	}
}
