package pgstore

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
	"github.com/ShanWuYinShe/persona_ar/server/internal/pay"
)

const payOrderSelectCols = `id, account_id, provider, amount_fen, status, COALESCE(provider_trade_no, ''),
	COALESCE(pay_url, ''), created_at, paid_at, expires_at, refunded_fen, COALESCE(refund_status, ''),
	COALESCE(refund_no, ''), refunded_at`

const payRefundSelectCols = `refund_no, amount_fen, status, COALESCE(reason, ''), COALESCE(failure_reason, ''),
	COALESCE(provider_refund_no, ''), created_at, finished_at`

type orderQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func scanPayOrder(row pgx.Row) (*pay.Order, error) {
	var o pay.Order
	err := row.Scan(&o.ID, &o.AccountID, &o.Provider, &o.AmountFen, &o.Status, &o.ProviderTradeNo,
		&o.PayURL, &o.CreatedAt, &o.PaidAt, &o.ExpiresAt, &o.RefundedFen, &o.RefundStatus, &o.RefundNo, &o.RefundedAt)
	if err != nil {
		return nil, err
	}
	return &o, nil
}

func scanPayRefund(row pgx.Row) (pay.RefundRecord, error) {
	var r pay.RefundRecord
	err := row.Scan(&r.RefundNo, &r.AmountFen, &r.Status, &r.Reason, &r.FailureReason, &r.ProviderRefundNo, &r.CreatedAt, &r.FinishedAt)
	return r, err
}

func loadOrderRefunds(ctx context.Context, q orderQuerier, orderID string) ([]pay.RefundRecord, error) {
	rows, err := q.Query(ctx, `SELECT `+payRefundSelectCols+` FROM order_refunds WHERE order_id=$1 ORDER BY created_at ASC, refund_no ASC`, orderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []pay.RefundRecord
	for rows.Next() {
		r, err := scanPayRefund(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func getPayOrder(ctx context.Context, q orderQuerier, id string, forUpdate bool) (*pay.Order, error) {
	sql := "SELECT " + payOrderSelectCols + " FROM orders WHERE id=$1"
	if forUpdate {
		sql += " FOR UPDATE"
	}
	o, err := scanPayOrder(q.QueryRow(ctx, sql, id))
	if err != nil {
		return nil, err
	}
	refunds, err := loadOrderRefunds(ctx, q, id)
	if err != nil {
		return nil, err
	}
	o.Refunds = refunds
	return o, nil
}

func clonePayOrder(o *pay.Order) *pay.Order {
	cp := *o
	if o.Refunds != nil {
		cp.Refunds = append([]pay.RefundRecord(nil), o.Refunds...)
	}
	return &cp
}

func newPayOrderID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "pay_" + hex.EncodeToString(b)
}

// Create 落库一张待支付订单（与 pay.Store.Create 同语义；失败只记日志并返回订单副本）。
func (s *Store) Create(accountID, provider string, amountFen int64, ttl time.Duration) *pay.Order {
	now := s.now()
	o := &pay.Order{
		ID:        newPayOrderID(),
		AccountID: accountID,
		Provider:  provider,
		AmountFen: amountFen,
		Status:    pay.OrderPending,
		CreatedAt: now,
		ExpiresAt: now.Add(ttl),
	}
	ctx, cancel := s.queryContext()
	defer cancel()
	if _, err := s.pool.Exec(ctx, `INSERT INTO orders (id, account_id, provider, amount_fen, status, created_at, expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`, o.ID, o.AccountID, o.Provider, o.AmountFen, o.Status, o.CreatedAt, o.ExpiresAt); err != nil {
		log.Printf("[pgstore] Create order: %v", err)
	}
	return clonePayOrder(o)
}

// Get 取订单；待支付且过期时惰性落库为 closed（同一事务锁订单行）。
func (s *Store) Get(id string) (*pay.Order, bool) {
	ctx, cancel := s.queryContext()
	defer cancel()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		log.Printf("[pgstore] Get order begin: %v", err)
		return nil, false
	}
	defer tx.Rollback(ctx)
	o, err := getPayOrder(ctx, tx, id, true)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false
	}
	if err != nil {
		log.Printf("[pgstore] Get order: %v", err)
		return nil, false
	}
	if o.Status == pay.OrderPending && s.now().After(o.ExpiresAt) {
		if _, err := tx.Exec(ctx, `UPDATE orders SET status=$2 WHERE id=$1`, id, pay.OrderClosed); err != nil {
			log.Printf("[pgstore] expire order: %v", err)
			return nil, false
		}
		o.Status = pay.OrderClosed
	}
	if err := tx.Commit(ctx); err != nil {
		log.Printf("[pgstore] Get order commit: %v", err)
		return nil, false
	}
	return clonePayOrder(o), true
}

// SetPayURL 写入渠道收银台地址。
func (s *Store) SetPayURL(id, payURL string) {
	ctx, cancel := s.queryContext()
	defer cancel()
	if _, err := s.pool.Exec(ctx, `UPDATE orders SET pay_url=$2 WHERE id=$1`, id, payURL); err != nil {
		log.Printf("[pgstore] SetPayURL: %v", err)
	}
}

// MarkFailed 将待支付订单标记失败。
func (s *Store) MarkFailed(id string) {
	ctx, cancel := s.queryContext()
	defer cancel()
	if _, err := s.pool.Exec(ctx, `UPDATE orders SET status=$2 WHERE id=$1 AND status=$3`, id, pay.OrderFailed, pay.OrderPending); err != nil {
		log.Printf("[pgstore] MarkFailed: %v", err)
	}
}

type paidSettlementFunc func(context.Context, pgx.Tx, *pay.Order) error

func (s *Store) completePaid(id, tradeNo string, credit paidSettlementFunc) (alreadyPaid bool, err error) {
	ctx, cancel := s.queryContext()
	defer cancel()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	o, err := getPayOrder(ctx, tx, id, true)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, pay.ErrOrderNotFound
	}
	if err != nil {
		return false, err
	}
	if o.Status == pay.OrderPaid {
		return true, nil
	}
	if o.Status != pay.OrderPending {
		return false, pay.ErrOrderNotPending
	}
	now := s.now()
	if now.After(o.ExpiresAt) {
		if _, err := tx.Exec(ctx, `UPDATE orders SET status=$2 WHERE id=$1`, id, pay.OrderClosed); err != nil {
			return false, err
		}
		if err := tx.Commit(ctx); err != nil {
			return false, err
		}
		return false, pay.ErrOrderExpired
	}
	o.Status = pay.OrderPaid
	o.ProviderTradeNo = tradeNo
	o.PaidAt = &now
	cp := clonePayOrder(o)
	if credit != nil {
		if cerr := credit(ctx, tx, cp); cerr != nil {
			return false, cerr
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE orders SET status=$2, provider_trade_no=$3, paid_at=$4 WHERE id=$1`,
		id, pay.OrderPaid, tradeNo, now); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return false, nil
}

// CompletePaid 在同一事务内锁订单行→校验/过期→调用方回调→落 paid。
// 回调若通过另一连接写账务，其结果不在本事务内；需要订单与账务原子提交时使用 CompletePaidAtomic。
func (s *Store) CompletePaid(id, tradeNo string, credit func(*pay.Order) error) (alreadyPaid bool, err error) {
	var settle paidSettlementFunc
	if credit != nil {
		settle = func(_ context.Context, _ pgx.Tx, o *pay.Order) error {
			return credit(o)
		}
	}
	return s.completePaid(id, tradeNo, settle)
}

// CompletePaidAtomic 在同一个 Postgres 事务内完成订单 paid 与余额/支付充值流水入账。
// 任一步失败都会回滚：订单保持 pending，余额与流水均不变化。
func (s *Store) CompletePaidAtomic(id, tradeNo string) (alreadyPaid bool, err error) {
	return s.completePaid(id, tradeNo, s.creditPayOrderTx)
}

func (s *Store) creditPayOrderTx(ctx context.Context, tx pgx.Tx, o *pay.Order) error {
	if o.AmountFen <= 0 {
		return billing.ErrInvalidAmount
	}
	acc, err := getAccountByID(ctx, tx, o.AccountID, true)
	if errors.Is(err, pgx.ErrNoRows) {
		return billing.ErrUserNotFound
	}
	if err != nil {
		return err
	}
	return s.applyDeltaTx(ctx, tx, acc, o.AmountFen, billing.LedgerEntry{
		Type: billing.LedgerPaymentRecharge,
		Note: o.Provider + ":" + o.ProviderTradeNo,
	})
}

// PaidCount 已支付订单数（管理后台统计）。
func (s *Store) PaidCount() int {
	ctx, cancel := s.queryContext()
	defer cancel()
	var n int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM orders WHERE status=$1`, pay.OrderPaid).Scan(&n); err != nil {
		log.Printf("[pgstore] PaidCount: %v", err)
		return 0
	}
	return n
}

// AllOrders 返回全部订单副本（含退款记录，按创建顺序；对账用）。
func (s *Store) AllOrders() []pay.Order {
	ctx, cancel := s.queryContext()
	defer cancel()
	rows, err := s.pool.Query(ctx, `SELECT `+payOrderSelectCols+` FROM orders ORDER BY created_at ASC, id ASC`)
	if err != nil {
		log.Printf("[pgstore] AllOrders: %v", err)
		return []pay.Order{}
	}
	defer rows.Close()
	out := []pay.Order{}
	idx := map[string]int{}
	for rows.Next() {
		o, err := scanPayOrder(rows)
		if err != nil {
			log.Printf("[pgstore] AllOrders scan: %v", err)
			return out
		}
		idx[o.ID] = len(out)
		out = append(out, *o)
	}
	if err := rows.Err(); err != nil {
		log.Printf("[pgstore] AllOrders rows: %v", err)
		return out
	}
	rrows, err := s.pool.Query(ctx, `SELECT order_id, `+payRefundSelectCols+` FROM order_refunds ORDER BY order_id, created_at ASC, refund_no ASC`)
	if err != nil {
		log.Printf("[pgstore] AllOrders refunds: %v", err)
		return out
	}
	defer rrows.Close()
	for rrows.Next() {
		var orderID string
		var r pay.RefundRecord
		if err := rrows.Scan(&orderID, &r.RefundNo, &r.AmountFen, &r.Status, &r.Reason, &r.FailureReason, &r.ProviderRefundNo, &r.CreatedAt, &r.FinishedAt); err != nil {
			log.Printf("[pgstore] AllOrders refunds scan: %v", err)
			return out
		}
		if i, ok := idx[orderID]; ok {
			out[i].Refunds = append(out[i].Refunds, r)
		}
	}
	return out
}

// AppendRefund 在锁内复核退款资格后追加一笔 processing 退款，并更新订单当前退款摘要。
func (s *Store) AppendRefund(orderID string, rec pay.RefundRecord) error {
	ctx, cancel := s.queryContext()
	defer cancel()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	o, err := getPayOrder(ctx, tx, orderID, true)
	if errors.Is(err, pgx.ErrNoRows) {
		return pay.ErrOrderNotFound
	}
	if err != nil {
		return err
	}
	if o.Status != pay.OrderPaid {
		return pay.ErrOrderNotPending
	}
	if o.RefundedFen >= o.AmountFen {
		return pay.ErrAlreadyRefunded
	}
	var pending int64
	for _, r := range o.Refunds {
		if r.Status == pay.RefundProcessing {
			pending += r.AmountFen
		}
	}
	if pending > 0 {
		return pay.ErrRefundInProgress
	}
	if rec.AmountFen <= 0 || rec.AmountFen > o.AmountFen-o.RefundedFen {
		return pay.ErrInvalidAmount
	}
	var dup bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM order_refunds WHERE refund_no=$1)`, rec.RefundNo).Scan(&dup); err != nil {
		return err
	}
	if dup {
		return fmt.Errorf("退款号重复: %s", rec.RefundNo)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO order_refunds (refund_no, order_id, amount_fen, status, reason, failure_reason, provider_refund_no, created_at, finished_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		rec.RefundNo, orderID, rec.AmountFen, rec.Status, rec.Reason, rec.FailureReason, rec.ProviderRefundNo, rec.CreatedAt, rec.FinishedAt); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE orders SET refund_no=$2, refund_status=$3 WHERE id=$1`, orderID, rec.RefundNo, rec.Status); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// FindRefund 按订单号+退款号查记录副本。
func (s *Store) FindRefund(orderID, refundNo string) (*pay.Order, *pay.RefundRecord, bool) {
	ctx, cancel := s.queryContext()
	defer cancel()
	o, err := getPayOrder(ctx, s.pool, orderID, false)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			log.Printf("[pgstore] FindRefund: %v", err)
		}
		return nil, nil, false
	}
	for i := range o.Refunds {
		if o.Refunds[i].RefundNo == refundNo {
			rec := o.Refunds[i]
			return clonePayOrder(o), &rec, true
		}
	}
	return nil, nil, false
}

// FindRefundByNo 按退款号全局查（支付宝退款通知只有 out_biz_no 时用）。
func (s *Store) FindRefundByNo(refundNo string) (*pay.Order, *pay.RefundRecord, bool) {
	ctx, cancel := s.queryContext()
	defer cancel()
	var orderID string
	err := s.pool.QueryRow(ctx, `SELECT order_id FROM order_refunds WHERE refund_no=$1`, refundNo).Scan(&orderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, false
	}
	if err != nil {
		log.Printf("[pgstore] FindRefundByNo: %v", err)
		return nil, nil, false
	}
	return s.FindRefund(orderID, refundNo)
}

type refundDebitFunc func(context.Context, pgx.Tx, *pay.Order, *pay.RefundRecord, string) error

func (s *Store) completeRefund(orderID, refundNo, providerRefundNo string, debit refundDebitFunc) (alreadySettled bool, err error) {
	ctx, cancel := s.queryContext()
	defer cancel()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	o, err := getPayOrder(ctx, tx, orderID, true)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, pay.ErrOrderNotFound
	}
	if err != nil {
		return false, err
	}
	idx := -1
	for i := range o.Refunds {
		if o.Refunds[i].RefundNo == refundNo {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false, pay.ErrRefundNotFound
	}
	rec := &o.Refunds[idx]
	if rec.Status == pay.RefundSuccess {
		return true, nil
	}
	if rec.Status != pay.RefundProcessing {
		return false, pay.ErrRefundNotPending
	}
	orderCopy := clonePayOrder(o)
	recCopy := *rec
	if debit != nil {
		if derr := debit(ctx, tx, orderCopy, &recCopy, providerRefundNo); derr != nil {
			return false, derr
		}
	}
	now := s.now()
	if _, err := tx.Exec(ctx, `UPDATE order_refunds SET status=$3, provider_refund_no=$4, finished_at=$5 WHERE order_id=$1 AND refund_no=$2`,
		orderID, refundNo, pay.RefundSuccess, providerRefundNo, now); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `UPDATE orders SET refunded_fen=refunded_fen+$2, refunded_at=$3, refund_status=$4, refund_no=$5 WHERE id=$1`,
		orderID, rec.AmountFen, now, pay.RefundSuccess, refundNo); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return false, nil
}

// CompleteRefund 锁订单与退款记录，调用方回调成功后才累计已退金额并落 success。
// 回调若通过另一连接扣款，其写入不在本事务内；需要退款状态与账务原子提交时使用 CompleteRefundAtomic。
func (s *Store) CompleteRefund(orderID, refundNo, providerRefundNo string, debit func(*pay.Order, *pay.RefundRecord) error) (alreadySettled bool, err error) {
	var settle refundDebitFunc
	if debit != nil {
		settle = func(_ context.Context, _ pgx.Tx, o *pay.Order, rec *pay.RefundRecord, _ string) error {
			return debit(o, rec)
		}
	}
	return s.completeRefund(orderID, refundNo, providerRefundNo, settle)
}

// CompleteRefundAtomic 在同一个 Postgres 事务内完成退款 success、订单已退金额与余额/退款流水扣减。
// 余额不足或任一步失败都会回滚，退款保持 processing，可在补足余额后重试。
func (s *Store) CompleteRefundAtomic(orderID, refundNo, providerRefundNo string) (alreadySettled bool, err error) {
	return s.completeRefund(orderID, refundNo, providerRefundNo, s.debitRefundTx)
}

func (s *Store) debitRefundTx(ctx context.Context, tx pgx.Tx, o *pay.Order, rec *pay.RefundRecord, providerRefundNo string) error {
	if rec.AmountFen <= 0 {
		return billing.ErrInvalidAmount
	}
	acc, err := getAccountByID(ctx, tx, o.AccountID, true)
	if errors.Is(err, pgx.ErrNoRows) {
		return billing.ErrUserNotFound
	}
	if err != nil {
		return err
	}
	if acc.BalanceFen < rec.AmountFen {
		return billing.ErrInsufficientBalance
	}
	return s.applyDeltaTx(ctx, tx, acc, -rec.AmountFen, billing.LedgerEntry{
		Type: billing.LedgerPaymentRefund,
		Note: o.Provider + ":" + providerRefundNo + ":" + rec.RefundNo,
	})
}

// MarkRefundFailed 把 processing 退款标记失败（已成功的不回退），不扣款。
func (s *Store) MarkRefundFailed(orderID, refundNo, reason string) bool {
	ctx, cancel := s.queryContext()
	defer cancel()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false
	}
	defer tx.Rollback(ctx)
	o, err := getPayOrder(ctx, tx, orderID, true)
	if err != nil {
		return false
	}
	idx := -1
	for i := range o.Refunds {
		if o.Refunds[i].RefundNo == refundNo {
			idx = i
			break
		}
	}
	if idx < 0 || o.Refunds[idx].Status != pay.RefundProcessing {
		return false
	}
	now := s.now()
	if _, err := tx.Exec(ctx, `UPDATE order_refunds SET status=$3, failure_reason=$4, finished_at=$5 WHERE order_id=$1 AND refund_no=$2`,
		orderID, refundNo, pay.RefundFailed, reason, now); err != nil {
		return false
	}
	if _, err := tx.Exec(ctx, `UPDATE orders SET refund_status=$2, refund_no=$3 WHERE id=$1`, orderID, pay.RefundFailed, refundNo); err != nil {
		return false
	}
	if err := tx.Commit(ctx); err != nil {
		return false
	}
	return true
}

// ListRefunds 跨订单汇总退款记录，按创建时间倒序取 limit 条（limit<=0 回退 50，上限 500）。
func (s *Store) ListRefunds(limit int) []pay.RefundListItem {
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	ctx, cancel := s.queryContext()
	defer cancel()
	rows, err := s.pool.Query(ctx, `SELECT r.order_id, o.account_id, o.provider, r.refund_no, r.amount_fen, r.status,
		COALESCE(r.reason, ''), COALESCE(r.failure_reason, ''), COALESCE(r.provider_refund_no, ''), r.created_at, r.finished_at
		FROM order_refunds r JOIN orders o ON o.id = r.order_id
		ORDER BY r.created_at DESC, r.refund_no DESC LIMIT $1`, limit)
	if err != nil {
		log.Printf("[pgstore] ListRefunds: %v", err)
		return []pay.RefundListItem{}
	}
	defer rows.Close()
	out := []pay.RefundListItem{}
	for rows.Next() {
		var it pay.RefundListItem
		if err := rows.Scan(&it.OrderID, &it.AccountID, &it.Provider, &it.RefundNo, &it.AmountFen, &it.Status,
			&it.Reason, &it.FailureReason, &it.ProviderRefundNo, &it.CreatedAt, &it.FinishedAt); err != nil {
			log.Printf("[pgstore] ListRefunds scan: %v", err)
			return out
		}
		out = append(out, it)
	}
	return out
}

// 编译期确认 pgstore.Store 实现 pay.Backend 全部方法。
var _ pay.Backend = (*Store)(nil)

// 编译期确认同库结算能力，Service 可在显式启用后绕开跨连接回调。
var _ pay.AtomicSettlementBackend = (*Store)(nil)
