package billing

import "strings"

// DebitPaymentRefund 以 requestID 幂等扣减一笔退款（type=payment_refund）。
// 首次扣款成功返回 debited=true 与新余额；同一 requestID 以相同账号和金额重试返回 debited=false 与当前余额；
// 同一 requestID 被用于不同账号或金额返回 ErrIdempotencyConflict；余额不足返回当前余额、debited=false 与 ErrInsufficientBalance，且不占用该 requestID。
// 与 CreditPaymentRecharge 配合，供支付中心事件消费方做至少一次投递下的幂等账务处理。
func (s *Store) DebitPaymentRefund(requestID, accountID string, amountFen int64, note string) (balanceAfter int64, debited bool, err error) {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return 0, false, ErrInvalidRequestID
	}
	if amountFen <= 0 {
		return 0, false, ErrInvalidAmount
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.ledger {
		if e.Type == LedgerPaymentRefund && e.RequestID == requestID {
			if e.AccountID != accountID || e.DeltaFen != -amountFen {
				return 0, false, ErrIdempotencyConflict
			}
			acc, ok := s.accounts[accountID]
			if !ok {
				return 0, false, ErrUserNotFound
			}
			return acc.BalanceFen, false, nil
		}
	}
	acc, ok := s.accounts[accountID]
	if !ok {
		return 0, false, ErrUserNotFound
	}
	if acc.BalanceFen < amountFen {
		return acc.BalanceFen, false, ErrInsufficientBalance
	}
	s.applyDeltaLocked(acc, -amountFen, LedgerEntry{Type: LedgerPaymentRefund, RequestID: requestID, Note: note})
	s.saveAccountsLocked()
	return acc.BalanceFen, true, nil
}
