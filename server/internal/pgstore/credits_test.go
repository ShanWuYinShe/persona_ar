package pgstore

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
)

func TestPostgresPaymentRechargeIdempotency(t *testing.T) {
	st, _ := testStore(t)
	st.SetSignupBonusFen(100)
	alice, _, err := st.Register("pg_idem_alice", "password123")
	if err != nil {
		t.Fatalf("注册 alice 失败: %v", err)
	}
	bob, _, err := st.Register("pg_idem_bob", "password123")
	if err != nil {
		t.Fatalf("注册 bob 失败: %v", err)
	}
	ctx, cancel := st.queryContext()
	defer cancel()
	var idxExists bool
	if err := st.Pool().QueryRow(ctx, `SELECT to_regclass('ledger_payment_request_uidx') IS NOT NULL`).Scan(&idxExists); err != nil || !idxExists {
		t.Fatalf("0002 迁移的唯一索引应存在: exists=%v err=%v", idxExists, err)
	}
	if _, _, err := st.CreditPaymentRecharge("", alice.ID, 200, "x"); !errors.Is(err, billing.ErrInvalidRequestID) {
		t.Errorf("空 request_id 应 ErrInvalidRequestID: %v", err)
	}
	if _, _, err := st.CreditPaymentRecharge("evt-pg-zero", alice.ID, 0, "x"); !errors.Is(err, billing.ErrInvalidAmount) {
		t.Errorf("0 金额应 ErrInvalidAmount: %v", err)
	}
	if _, _, err := st.CreditPaymentRecharge("evt-pg-noacct", "acct_missing", 200, "x"); !errors.Is(err, billing.ErrUserNotFound) {
		t.Errorf("未知账号应 ErrUserNotFound: %v", err)
	}
	bal, credited, err := st.CreditPaymentRecharge(" evt-pg-1 ", alice.ID, 250, "order:pg1")
	if err != nil || !credited || bal != 350 {
		t.Fatalf("首次入账应为 350/true: bal=%d credited=%v err=%v", bal, credited, err)
	}
	bal, credited, err = st.CreditPaymentRecharge("evt-pg-1", alice.ID, 250, "other note")
	if err != nil || credited || bal != 350 {
		t.Fatalf("重放应 350/false/nil: bal=%d credited=%v err=%v", bal, credited, err)
	}
	if bal, credited, err := st.CreditPaymentRecharge("evt-pg-1", alice.ID, 251, "x"); !errors.Is(err, billing.ErrIdempotencyConflict) || credited || bal != 0 {
		t.Errorf("同 request_id 不同金额应冲突: bal=%d credited=%v err=%v", bal, credited, err)
	}
	if bal, credited, err := st.CreditPaymentRecharge("evt-pg-1", bob.ID, 250, "x"); !errors.Is(err, billing.ErrIdempotencyConflict) || credited || bal != 0 {
		t.Errorf("同 request_id 不同账号应冲突: bal=%d credited=%v err=%v", bal, credited, err)
	}
	if bal, _ := st.Balance(bob.ID); bal != 100 {
		t.Errorf("冲突不应改动 bob 余额，实际 %d", bal)
	}
	if bal, credited, err := st.CreditPaymentRecharge("evt-pg-noacct", alice.ID, 30, "retry"); err != nil || !credited || bal != 380 {
		t.Fatalf("未知账号失败后同一 request_id 应可正常使用: bal=%d credited=%v err=%v", bal, credited, err)
	}
	var evtCount int
	for _, e := range st.LedgerByUsername("pg_idem_alice", 100) {
		if e.Type == billing.LedgerPaymentRecharge && e.RequestID == "evt-pg-1" {
			evtCount++
			if e.DeltaFen != 250 || e.Note != "order:pg1" || e.BalanceAfter != 350 {
				t.Errorf("evt-pg-1 流水字段不符: %+v", e)
			}
		}
	}
	if evtCount != 1 {
		t.Errorf("evt-pg-1 应只写入一条流水，实际 %d", evtCount)
	}
	// 唯一索引兜底：绕过 Store 直接插入同 type/request_id 的流水必须失败。
	if _, err := st.Pool().Exec(ctx, `INSERT INTO ledger (ts, type, request_id, account_id, delta_fen, balance_after) VALUES (now(), $1, $2, $3, 1, 1)`,
		billing.LedgerPaymentRecharge, "evt-pg-1", alice.ID); err == nil {
		t.Error("数据库唯一索引应拒绝重复的支付 request_id")
	}

	var wg sync.WaitGroup
	var creditedN, errorN int32
	start := make(chan struct{})
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, c, err := st.CreditPaymentRecharge("evt-pg-conc", alice.ID, 75, "pay:conc")
			if err != nil {
				atomic.AddInt32(&errorN, 1)
				return
			}
			if c {
				atomic.AddInt32(&creditedN, 1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if errorN != 0 || creditedN != 1 {
		t.Fatalf("并发幂等入账应 1 次 credited 且 0 错误: credited=%d error=%d", creditedN, errorN)
	}
	if bal, _ := st.Balance(alice.ID); bal != 455 {
		t.Errorf("并发入账后余额应为 455，实际 %d", bal)
	}
	var concCount int
	for _, e := range st.LedgerByUsername("pg_idem_alice", 100) {
		if e.Type == billing.LedgerPaymentRecharge && e.RequestID == "evt-pg-conc" {
			concCount++
		}
	}
	if concCount != 1 {
		t.Errorf("并发 evt-pg-conc 应只写入一条流水，实际 %d", concCount)
	}
}
