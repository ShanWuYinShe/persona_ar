package billing

import (
	"errors"
	"strings"
)

var (
	// ErrInvalidRequestID 支付中心/回调幂等入账缺少 request_id。
	ErrInvalidRequestID = errors.New("幂等请求号不能为空")
	// ErrIdempotencyConflict 同一 request_id 已被用于不同账号或不同金额的支付入账。
	ErrIdempotencyConflict = errors.New("幂等请求号已用于不同的入账请求")
)

// CreditPaymentRecharge 以 requestID 幂等入账一笔支付充值（type=payment_recharge）。
// 首次入账返回 credited=true 与新余额；同一 requestID 以相同账号和金额重试返回 credited=false 与当前余额；
// 同一 requestID 被用于不同账号或金额返回 ErrIdempotencyConflict。requestID 仅去除首尾空白，大小写敏感。
func (s *Store) CreditPaymentRecharge(requestID, accountID string, amountFen int64, note string) (balanceAfter int64, credited bool, err error) {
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
		if e.Type == LedgerPaymentRecharge && e.RequestID == requestID {
			if e.AccountID != accountID || e.DeltaFen != amountFen {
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
	s.applyDeltaLocked(acc, amountFen, LedgerEntry{Type: LedgerPaymentRecharge, RequestID: requestID, Note: note})
	s.saveAccountsLocked()
	return acc.BalanceFen, true, nil
}
