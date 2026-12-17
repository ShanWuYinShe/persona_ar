package pgstore

import (
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
)

// CreateCodes 生成 count 张指定面额兑换码（事务内批量插入；码冲突时重试）。
func (s *Store) CreateCodes(amountFen int64, count int) ([]string, error) {
	if amountFen <= 0 || count < 1 || count > 1000 {
		return nil, billing.ErrInvalidAmount
	}
	ctx, cancel := s.queryContext()
	defer cancel()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	out := make([]string, 0, count)
	now := s.now()
	for len(out) < count {
		code := "BILL-" + strings.ToUpper(randomHex(12))
		tag, err := tx.Exec(ctx, `INSERT INTO redeem_codes (code, amount_fen, used, created_at) VALUES ($1,$2,false,$3) ON CONFLICT (code) DO NOTHING`, code, amountFen, now)
		if err != nil {
			return nil, err
		}
		if tag.RowsAffected() > 0 {
			out = append(out, code)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return out, nil
}

// Redeem 核销兑换码并入账（一次性，已用返回 ErrCodeUsed）；返回新余额。
func (s *Store) Redeem(accountID, code string) (int64, error) {
	code = strings.TrimSpace(code)
	ctx, cancel := s.queryContext()
	defer cancel()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	var amount int64
	var used bool
	err = tx.QueryRow(ctx, `SELECT amount_fen, used FROM redeem_codes WHERE code=$1 FOR UPDATE`, code).Scan(&amount, &used)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, billing.ErrInvalidCode
	}
	if err != nil {
		return 0, err
	}
	if used {
		return 0, billing.ErrCodeUsed
	}
	acc, err := getAccountByID(ctx, tx, accountID, true)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, billing.ErrUserNotFound
	}
	if err != nil {
		return 0, err
	}
	now := s.now()
	if _, err := tx.Exec(ctx, `UPDATE redeem_codes SET used=true, used_by=$2, used_at=$3 WHERE code=$1`, code, accountID, now); err != nil {
		return 0, err
	}
	if err := s.applyDeltaTx(ctx, tx, acc, amount, billing.LedgerEntry{Type: billing.LedgerRedeem}); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return acc.BalanceFen, nil
}
