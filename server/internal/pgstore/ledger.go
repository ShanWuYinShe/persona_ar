package pgstore

import (
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
)

const ledgerSelectCols = `ts, COALESCE(request_id, ''), account_id, COALESCE(username, ''), type, COALESCE(model, ''),
	prompt_tokens, completion_tokens, cost_fen, delta_fen, balance_after, overdraft_fen, COALESCE(note, ''), discount_percent`

func scanLedger(row pgx.Row) (billing.LedgerEntry, error) {
	var e billing.LedgerEntry
	err := row.Scan(&e.TS, &e.RequestID, &e.AccountID, &e.Username, &e.Type, &e.Model, &e.PromptTokens,
		&e.CompletionTokens, &e.CostFen, &e.DeltaFen, &e.BalanceAfter, &e.OverdraftFen, &e.Note, &e.DiscountPercent)
	return e, err
}

func colRowsToLedger(rows pgx.Rows) []billing.LedgerEntry {
	out := make([]billing.LedgerEntry, 0)
	for rows.Next() {
		e, err := scanLedger(rows)
		if err != nil {
			return out
		}
		out = append(out, e)
	}
	return out
}

// LedgerByUsername 返回流水（时间顺序，取最后 limit 条；username 为空时不过滤）。
func (s *Store) LedgerByUsername(username string, limit int) []billing.LedgerEntry {
	if limit <= 0 {
		limit = 100
	}
	if limit > 1000 {
		limit = 1000
	}
	ctx, cancel := s.queryContext()
	defer cancel()
	var rows pgx.Rows
	var err error
	if username == "" {
		rows, err = s.pool.Query(ctx, "SELECT "+ledgerSelectCols+" FROM ledger ORDER BY id DESC LIMIT $1", limit)
	} else {
		rows, err = s.pool.Query(ctx, "SELECT "+ledgerSelectCols+" FROM ledger WHERE username=$1 ORDER BY id DESC LIMIT $2", username, limit)
	}
	if err != nil {
		return []billing.LedgerEntry{}
	}
	defer rows.Close()
	out := colRowsToLedger(rows)
	// 查询为倒序取最近 limit 条，再翻回时间顺序。
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// UsageToday 返回账号今日（UTC）LLM 调用次数与总扣款（分）。
func (s *Store) UsageToday(accountID string) (calls int, costFen int64) {
	now := s.now().UTC()
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	end := start.Add(24 * time.Hour)
	ctx, cancel := s.queryContext()
	defer cancel()
	var n int
	var sum int64
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*), COALESCE(SUM(cost_fen),0)::bigint FROM ledger
		WHERE account_id=$1 AND type=$2 AND ts >= $3 AND ts < $4`,
		accountID, billing.LedgerLLMCharge, start, end).Scan(&n, &sum); err != nil {
		return 0, 0
	}
	return n, sum
}

// LedgerForAccount 分页查本人流水：时间倒序，before 非空时只取 ts 早于游标的条目，type 为空/all 时不过滤。
func (s *Store) LedgerForAccount(accountID, typeFilter string, before *time.Time, limit int) ([]billing.LedgerEntry, bool) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	ctx, cancel := s.queryContext()
	defer cancel()
	conds := []string{"account_id=$1"}
	args := []any{accountID}
	if typeFilter != "" && typeFilter != "all" {
		args = append(args, typeFilter)
		conds = append(conds, fmt.Sprintf("type=$%d", len(args)))
	}
	if before != nil {
		args = append(args, *before)
		conds = append(conds, fmt.Sprintf("ts < $%d", len(args)))
	}
	args = append(args, limit+1)
	q := "SELECT " + ledgerSelectCols + " FROM ledger WHERE " + strings.Join(conds, " AND ") +
		fmt.Sprintf(" ORDER BY ts DESC, id DESC LIMIT $%d", len(args))
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return []billing.LedgerEntry{}, false
	}
	defer rows.Close()
	out := colRowsToLedger(rows)
	if len(out) > limit {
		return out[:limit], true
	}
	return out, false
}

// SummaryStats 管理后台总览：用户数、总余额、支付充值总额。
func (s *Store) SummaryStats() (users int, totalBalanceFen, revenueFen int64) {
	ctx, cancel := s.queryContext()
	defer cancel()
	var n int64
	var total, revenue int64
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*), COALESCE(SUM(balance_fen),0)::bigint FROM accounts`).Scan(&n, &total); err != nil {
		return 0, 0, 0
	}
	if err := s.pool.QueryRow(ctx, `SELECT COALESCE(SUM(delta_fen),0)::bigint FROM ledger WHERE type=$1`, billing.LedgerPaymentRecharge).Scan(&revenue); err != nil {
		return int(n), total, 0
	}
	return int(n), total, revenue
}

var shanghaiLoc = func() *time.Location {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return time.FixedZone("Asia/Shanghai", 8*3600)
	}
	return loc
}()

func dayRangeShanghai(day string) (time.Time, time.Time, bool) {
	start, err := time.ParseInLocation("2006-01-02", day, shanghaiLoc)
	if err != nil {
		return time.Time{}, time.Time{}, false
	}
	return start, start.AddDate(0, 0, 1), true
}

// LedgerDaySums 按 Asia/Shanghai 自然日汇总支付充值与退款流水（refund 返回正数金额）。
func (s *Store) LedgerDaySums(day string) (paymentFen, refundFen int64) {
	start, end, ok := dayRangeShanghai(day)
	if !ok {
		return 0, 0
	}
	ctx, cancel := s.queryContext()
	defer cancel()
	if err := s.pool.QueryRow(ctx, `SELECT
		COALESCE(SUM(delta_fen) FILTER (WHERE type=$1),0)::bigint,
		COALESCE(SUM(-delta_fen) FILTER (WHERE type=$2),0)::bigint
		FROM ledger WHERE ts >= $3 AND ts < $4`,
		billing.LedgerPaymentRecharge, billing.LedgerPaymentRefund, start, end).Scan(&paymentFen, &refundFen); err != nil {
		return 0, 0
	}
	return paymentFen, refundFen
}

// LedgerNotesOnDay 返回某日（Asia/Shanghai）某类型流水的 note 列表。
func (s *Store) LedgerNotesOnDay(ledgerType, day string) []string {
	start, end, ok := dayRangeShanghai(day)
	if !ok {
		return []string{}
	}
	ctx, cancel := s.queryContext()
	defer cancel()
	rows, err := s.pool.Query(ctx, `SELECT COALESCE(note, '') FROM ledger WHERE type=$1 AND ts >= $2 AND ts < $3 ORDER BY id ASC`, ledgerType, start, end)
	if err != nil {
		return []string{}
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err == nil {
			out = append(out, n)
		}
	}
	return out
}
