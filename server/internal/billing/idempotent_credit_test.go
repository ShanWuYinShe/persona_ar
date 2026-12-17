package billing

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
)

func TestCreditPaymentRechargeIdempotent(t *testing.T) {
	s := newBillingTestStore(t, 100)
	alice, _, err := s.Register("idem_alice", "password123")
	if err != nil {
		t.Fatalf("注册 alice 失败: %v", err)
	}
	bob, _, err := s.Register("idem_bob", "password123")
	if err != nil {
		t.Fatalf("注册 bob 失败: %v", err)
	}
	if _, _, err := s.CreditPaymentRecharge("  ", alice.ID, 200, "x"); !errors.Is(err, ErrInvalidRequestID) {
		t.Errorf("空 request_id 应 ErrInvalidRequestID: %v", err)
	}
	if _, _, err := s.CreditPaymentRecharge("evt-zero", alice.ID, 0, "x"); !errors.Is(err, ErrInvalidAmount) {
		t.Errorf("0 金额应 ErrInvalidAmount: %v", err)
	}
	if _, _, err := s.CreditPaymentRecharge("evt-no-account", "acct_missing", 200, "x"); !errors.Is(err, ErrUserNotFound) {
		t.Errorf("未知账号应 ErrUserNotFound: %v", err)
	}
	bal, credited, err := s.CreditPaymentRecharge(" evt-1 ", alice.ID, 200, "order:1")
	if err != nil || !credited || bal != 300 {
		t.Fatalf("首次入账应为 300/true: bal=%d credited=%v err=%v", bal, credited, err)
	}
	bal, credited, err = s.CreditPaymentRecharge("evt-1", alice.ID, 200, "reconstructed note")
	if err != nil || credited || bal != 300 {
		t.Fatalf("重放应 300/false/nil: bal=%d credited=%v err=%v", bal, credited, err)
	}
	if bal, credited, err := s.CreditPaymentRecharge("evt-1", alice.ID, 201, "x"); !errors.Is(err, ErrIdempotencyConflict) || credited || bal != 0 {
		t.Errorf("同 request_id 不同金额应冲突: bal=%d credited=%v err=%v", bal, credited, err)
	}
	if bal, credited, err := s.CreditPaymentRecharge("evt-1", bob.ID, 200, "x"); !errors.Is(err, ErrIdempotencyConflict) || credited || bal != 0 {
		t.Errorf("同 request_id 不同账号应冲突: bal=%d credited=%v err=%v", bal, credited, err)
	}
	if bal, _ := s.Balance(bob.ID); bal != 100 {
		t.Errorf("冲突不应改动 bob 余额，实际 %d", bal)
	}
	if bal, credited, err := s.CreditPaymentRecharge("evt-no-account", alice.ID, 200, "retry"); err != nil || !credited || bal != 500 {
		t.Fatalf("未知账号失败后同一 request_id 应可正常使用: bal=%d credited=%v err=%v", bal, credited, err)
	}
	var evt1 int
	for _, e := range s.LedgerByUsername("idem_alice", 100) {
		if e.Type == LedgerPaymentRecharge && e.RequestID == "evt-1" {
			evt1++
			if e.DeltaFen != 200 || e.Note != "order:1" || e.BalanceAfter != 300 {
				t.Errorf("evt-1 流水字段不符: %+v", e)
			}
		}
	}
	if evt1 != 1 {
		t.Errorf("evt-1 应只写入一条流水，实际 %d", evt1)
	}

	// 同一 request_id 并发重放：只入账一次。
	var wg sync.WaitGroup
	var creditedN, errorN int32
	start := make(chan struct{})
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, c, err := s.CreditPaymentRecharge("evt-conc", alice.ID, 50, "pay:conc")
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
	if bal, _ := s.Balance(alice.ID); bal != 550 {
		t.Errorf("并发入账后余额应为 550，实际 %d", bal)
	}
	var concCount int
	for _, e := range s.LedgerByUsername("idem_alice", 100) {
		if e.Type == LedgerPaymentRecharge && e.RequestID == "evt-conc" {
			concCount++
		}
	}
	if concCount != 1 {
		t.Errorf("并发 evt-conc 应只写入一条流水，实际 %d", concCount)
	}
}
