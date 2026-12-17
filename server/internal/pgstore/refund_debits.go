package pgstore

import (
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
)

// DebitPaymentRefund 以 requestID 幂等扣减一笔退款（type=payment_refund）。
// 事务级 advisory lock 按 request_id 串行化，ledger_payment_refund_request_uidx 唯一索引兜底；
// 首次扣款与账号行锁、余额不足校验、流水写入同事务；重放返回当前余额且 debited=false。
func (s *Store) DebitPaymentRefund(requestID, accountID string, amountFen int64, note string) (balanceAfter int64, debited bool, err error) {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return 0, false, billing.ErrInvalidRequestID
	}
	if amountFen <= 0 {
		return 0, false, billing.ErrInvalidAmount
	}
	ctx, cancel := s.queryContext()
	defer cancel()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(742611901, hashtext($1))`, "payment_refund:"+requestID); err != nil {
		return 0, false, err
	}
	var existingAccountID string
	var existingDelta int64
	err = tx.QueryRow(ctx, `SELECT account_id, delta_fen FROM ledger WHERE type=$1 AND request_id=$2 LIMIT 1`,
		billing.LedgerPaymentRefund, requestID).Scan(&existingAccountID, &existingDelta)
	if err == nil {
		if existingAccountID != accountID || existingDelta != -amountFen {
			return 0, false, billing.ErrIdempotencyConflict
		}
		var bal int64
		err := tx.QueryRow(ctx, `SELECT balance_fen FROM accounts WHERE id=$1`, accountID).Scan(&bal)
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, false, billing.ErrUserNotFound
		}
		if err != nil {
			return 0, false, err
		}
		return bal, false, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return 0, false, err
	}
	acc, err := getAccountByID(ctx, tx, accountID, true)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, billing.ErrUserNotFound
	}
	if err != nil {
		return 0, false, err
	}
	if acc.BalanceFen < amountFen {
		return acc.BalanceFen, false, billing.ErrInsufficientBalance
	}
	if err := s.applyDeltaTx(ctx, tx, acc, -amountFen, billing.LedgerEntry{
		Type: billing.LedgerPaymentRefund, RequestID: requestID, Note: note,
	}); err != nil {
		return 0, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, false, err
	}
	return acc.BalanceFen, true, nil
}
