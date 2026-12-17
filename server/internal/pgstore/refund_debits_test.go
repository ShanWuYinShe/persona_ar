package pgstore

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
)

func TestPostgresPaymentRefundDebitIdempotency(t *testing.T) {
	st, _ := testStore(t)
	st.SetSignupBonusFen(100)
	alice, _, err := st.Register("pg_rf_alice", "password123")
	if err != nil {
		t.Fatalf("注册 alice 失败: %v", err)
	}
	bob, _, err := st.Register("pg_rf_bob", "password123")
	if err != nil {
		t.Fatalf("注册 bob 失败: %v", err)
	}
	if _, err := st.TopUp("pg_rf_alice", 400, "seed"); err != nil {
		t.Fatalf("给 alice 充值失败: %v", err)
	}
	ctx, cancel := st.queryContext()
	defer cancel()
	var idxExists bool
	if err := st.Pool().QueryRow(ctx, `SELECT to_regclass('ledger_payment_refund_request_uidx') IS NOT NULL`).Scan(&idxExists); err != nil || !idxExists {
		t.Fatalf("0003 迁移的唯一索引应存在: exists=%v err=%v", idxExists, err)
	}
	if _, _, err := st.DebitPaymentRefund("", alice.ID, 100, "x"); !errors.Is(err, billing.ErrInvalidRequestID) {
		t.Errorf("空 request_id 应 ErrInvalidRequestID: %v", err)
	}
	if _, _, err := st.DebitPaymentRefund("evt-pg-rf-zero", alice.ID, 0, "x"); !errors.Is(err, billing.ErrInvalidAmount) {
		t.Errorf("0 金额应 ErrInvalidAmount: %v", err)
	}
	if _, _, err := st.DebitPaymentRefund("evt-pg-rf-unknown", "acct_missing", 50, "x"); !errors.Is(err, billing.ErrUserNotFound) {
		t.Errorf("未知账号应 ErrUserNotFound: %v", err)
	}
	if bal, debited, err := st.DebitPaymentRefund("evt-pg-rf-1", alice.ID, 600, "refund:order:pg1"); !errors.Is(err, billing.ErrInsufficientBalance) || debited || bal != 500 {
		t.Fatalf("余额不足应返回当前余额 500/ErrInsufficientBalance: bal=%d debited=%v err=%v", bal, debited, err)
	}
	if bal, _ := st.Balance(alice.ID); bal != 500 {
		t.Errorf("余额不足不应扣款，实际余额 %d", bal)
	}
	if _, err := st.TopUp("pg_rf_alice", 200, "seed2"); err != nil {
		t.Fatalf("给 alice 补余额失败: %v", err)
	}
	bal, debited, err := st.DebitPaymentRefund(" evt-pg-rf-1 ", alice.ID, 600, "refund:order:pg1")
	if err != nil || !debited || bal != 100 {
		t.Fatalf("首次退款扣款应为 100/true: bal=%d debited=%v err=%v", bal, debited, err)
	}
	bal, debited, err = st.DebitPaymentRefund("evt-pg-rf-1", alice.ID, 600, "other note")
	if err != nil || debited || bal != 100 {
		t.Fatalf("重放应 100/false/nil: bal=%d debited=%v err=%v", bal, debited, err)
	}
	if bal, debited, err := st.DebitPaymentRefund("evt-pg-rf-1", alice.ID, 601, "x"); !errors.Is(err, billing.ErrIdempotencyConflict) || debited || bal != 0 {
		t.Errorf("同 request_id 不同金额应冲突: bal=%d debited=%v err=%v", bal, debited, err)
	}
	if bal, debited, err := st.DebitPaymentRefund("evt-pg-rf-1", bob.ID, 600, "x"); !errors.Is(err, billing.ErrIdempotencyConflict) || debited || bal != 0 {
		t.Errorf("同 request_id 不同账号应冲突: bal=%d debited=%v err=%v", bal, debited, err)
	}
	if bal, _ := st.Balance(bob.ID); bal != 100 {
		t.Errorf("冲突不应改动 bob 余额，实际 %d", bal)
	}
	if bal, debited, err := st.DebitPaymentRefund("evt-pg-rf-unknown", bob.ID, 50, "retry"); err != nil || !debited || bal != 50 {
		t.Fatalf("未知账号失败后同一 request_id 应可正常使用: bal=%d debited=%v err=%v", bal, debited, err)
	}
	var refundCount int
	for _, e := range st.LedgerByUsername("pg_rf_alice", 100) {
		if e.Type == billing.LedgerPaymentRefund && e.RequestID == "evt-pg-rf-1" {
			refundCount++
			if e.DeltaFen != -600 || e.Note != "refund:order:pg1" || e.BalanceAfter != 100 {
				t.Errorf("evt-pg-rf-1 流水字段不符: %+v", e)
			}
		}
	}
	if refundCount != 1 {
		t.Errorf("evt-pg-rf-1 应只写入一条流水，实际 %d", refundCount)
	}
	// 唯一索引兜底：绕过 Store 直接插入同 type/request_id 的退款流水必须失败。
	if _, err := st.Pool().Exec(ctx, `INSERT INTO ledger (ts, type, request_id, account_id, delta_fen, balance_after) VALUES (now(), $1, $2, $3, -1, 1)`,
		billing.LedgerPaymentRefund, "evt-pg-rf-1", alice.ID); err == nil {
		t.Error("数据库唯一索引应拒绝重复的退款 request_id")
	}

	var wg sync.WaitGroup
	var debitedN, errorN int32
	start := make(chan struct{})
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, d, err := st.DebitPaymentRefund("evt-pg-rf-conc", alice.ID, 50, "refund:conc")
			if err != nil {
				atomic.AddInt32(&errorN, 1)
				return
			}
			if d {
				atomic.AddInt32(&debitedN, 1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if errorN != 0 || debitedN != 1 {
		t.Fatalf("并发幂等扣款应 1 次 debited 且 0 错误: debited=%d error=%d", debitedN, errorN)
	}
	if bal, _ := st.Balance(alice.ID); bal != 50 {
		t.Errorf("并发扣款后余额应为 50，实际 %d", bal)
	}
	var concCount int
	for _, e := range st.LedgerByUsername("pg_rf_alice", 100) {
		if e.Type == billing.LedgerPaymentRefund && e.RequestID == "evt-pg-rf-conc" {
			concCount++
		}
	}
	if concCount != 1 {
		t.Errorf("并发 evt-pg-rf-conc 应只写入一条流水，实际 %d", concCount)
	}
}
