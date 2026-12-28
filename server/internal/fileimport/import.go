package fileimport

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const importLockID int64 = 782311043

// Import 把已验证快照写入空的目标库。整个导入在一个事务内完成，提交前会再次核对
// 各表数量、余额合计与流水累计；任一步不一致都回滚，目标库不会留下半份数据。
func Import(ctx context.Context, pool *pgxpool.Pool, snapshot *Snapshot) (Report, error) {
	if pool == nil {
		return Report{}, fmt.Errorf("Postgres pool 为空")
	}
	if snapshot == nil {
		return Report{}, fmt.Errorf("导入快照为空")
	}
	if err := validateSnapshot(snapshot); err != nil {
		return Report{}, err
	}
	report := buildReport(snapshot)

	tx, err := pool.Begin(ctx)
	if err != nil {
		return Report{}, fmt.Errorf("开始导入事务: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, importLockID); err != nil {
		return Report{}, fmt.Errorf("获取导入锁: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		LOCK TABLE accounts, redeem_codes, orders, order_refunds, ledger, admin_audit,
			announcements, memories, user_states, user_active_persona
		IN EXCLUSIVE MODE`); err != nil {
		return Report{}, fmt.Errorf("锁定目标表: %w", err)
	}
	if err := ensureTargetEmpty(ctx, tx); err != nil {
		return Report{}, err
	}
	if err := insertSnapshot(ctx, tx, snapshot); err != nil {
		return Report{}, err
	}
	if err := verifyImported(ctx, tx, report); err != nil {
		return Report{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Report{}, fmt.Errorf("提交导入事务: %w", err)
	}
	return report, nil
}

func ensureTargetEmpty(ctx context.Context, tx pgx.Tx) error {
	var nonEmpty bool
	err := tx.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM accounts)
		    OR EXISTS(SELECT 1 FROM redeem_codes)
		    OR EXISTS(SELECT 1 FROM orders)
		    OR EXISTS(SELECT 1 FROM order_refunds)
		    OR EXISTS(SELECT 1 FROM ledger)
		    OR EXISTS(SELECT 1 FROM admin_audit)
		    OR EXISTS(SELECT 1 FROM announcements)
		    OR EXISTS(SELECT 1 FROM memories)
		    OR EXISTS(SELECT 1 FROM user_states)
		    OR EXISTS(SELECT 1 FROM user_active_persona)`).Scan(&nonEmpty)
	if err != nil {
		return fmt.Errorf("检查目标库: %w", err)
	}
	if nonEmpty {
		return ErrTargetNotEmpty
	}
	return nil
}

func insertSnapshot(ctx context.Context, tx pgx.Tx, snapshot *Snapshot) error {
	for _, acc := range snapshot.Accounts {
		if _, err := tx.Exec(ctx, `
			INSERT INTO accounts (
				id, username, password_hash, balance_fen, created_at, token_version, banned,
				invite_code, invited_by, last_checkin_day, checkin_streak, membership_plan,
				membership_expires_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
			acc.ID, acc.Username, acc.PasswordHash, acc.BalanceFen, acc.CreatedAt, acc.TokenVersion,
			acc.Banned, acc.InviteCode, nullableString(acc.InvitedBy), acc.LastCheckinDay,
			acc.CheckinStreak, acc.MembershipPlan, acc.MembershipExpiresAt,
		); err != nil {
			return fmt.Errorf("导入账号失败: %w", err)
		}
	}

	for _, code := range snapshot.RedeemCodes {
		if _, err := tx.Exec(ctx, `
			INSERT INTO redeem_codes (code, amount_fen, used, used_by, used_at, created_at)
			VALUES ($1,$2,$3,$4,$5,$6)`,
			code.Code, code.AmountFen, code.Used, nullableString(code.UsedBy), code.UsedAt, code.CreatedAt,
		); err != nil {
			return fmt.Errorf("导入兑换码失败: %w", err)
		}
	}

	for _, order := range snapshot.Orders {
		if _, err := tx.Exec(ctx, `
			INSERT INTO orders (
				id, account_id, provider, amount_fen, status, provider_trade_no, pay_url,
				created_at, paid_at, expires_at, refunded_fen, refund_status, refund_no, refunded_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
			order.ID, order.AccountID, order.Provider, order.AmountFen, order.Status,
			order.ProviderTradeNo, order.PayURL, order.CreatedAt, order.PaidAt, order.ExpiresAt,
			order.RefundedFen, order.RefundStatus, order.RefundNo, order.RefundedAt,
		); err != nil {
			return fmt.Errorf("导入订单失败: %w", err)
		}
		for _, refund := range order.Refunds {
			if _, err := tx.Exec(ctx, `
				INSERT INTO order_refunds (
					refund_no, order_id, amount_fen, status, reason, failure_reason,
					provider_refund_no, created_at, finished_at
				) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
				refund.RefundNo, order.ID, refund.AmountFen, refund.Status, refund.Reason,
				refund.FailureReason, refund.ProviderRefundNo, refund.CreatedAt, refund.FinishedAt,
			); err != nil {
				return fmt.Errorf("导入退款记录失败: %w", err)
			}
		}
	}

	for _, entry := range snapshot.Ledger {
		if _, err := tx.Exec(ctx, `
			INSERT INTO ledger (
				ts, request_id, account_id, username, type, model, prompt_tokens,
				completion_tokens, cost_fen, delta_fen, balance_after, overdraft_fen,
				note, discount_percent
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
			entry.TS, entry.RequestID, entry.AccountID, entry.Username, entry.Type, entry.Model,
			entry.PromptTokens, entry.CompletionTokens, entry.CostFen, entry.DeltaFen,
			entry.BalanceAfter, entry.OverdraftFen, entry.Note, entry.DiscountPercent,
		); err != nil {
			return fmt.Errorf("导入流水失败: %w", err)
		}
	}

	for _, entry := range snapshot.AdminAudit {
		if _, err := tx.Exec(ctx, `
			INSERT INTO admin_audit (ts, actor, action, target, detail)
			VALUES ($1,$2,$3,$4,$5)`,
			entry.TS, entry.Actor, entry.Action, entry.Target, entry.Detail,
		); err != nil {
			return fmt.Errorf("导入管理审计失败: %w", err)
		}
	}

	for _, item := range snapshot.Announcements {
		if _, err := tx.Exec(ctx, `
			INSERT INTO announcements (id, title, body, starts_at, ends_at, created_at, created_by)
			VALUES ($1,$2,$3,$4,$5,$6,$7)`,
			item.ID, item.Title, item.Body, item.StartsAt, item.EndsAt, item.CreatedAt, item.CreatedBy,
		); err != nil {
			return fmt.Errorf("导入公告失败: %w", err)
		}
	}

	for _, item := range snapshot.Memories {
		if _, err := tx.Exec(ctx, `
			INSERT INTO memories (id, user_id, persona_id, category, content, importance, ts)
			VALUES ($1,$2,$3,$4,$5,$6,$7)`,
			item.ID, item.UserID, item.PersonaID, item.Category, item.Content,
			item.Importance, item.Timestamp,
		); err != nil {
			return fmt.Errorf("导入长期记忆失败: %w", err)
		}
	}

	for _, state := range snapshot.UserStates {
		history, err := json.Marshal(state.History)
		if err != nil {
			return fmt.Errorf("编码用户状态历史失败: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO user_states (user_id, persona_id, affinity, mood, dialogue_count, history)
			VALUES ($1,$2,$3,$4,$5,$6)`,
			state.UserID, state.PersonaID, state.Affinity, state.Mood, state.DialogueCount, history,
		); err != nil {
			return fmt.Errorf("导入用户状态失败: %w", err)
		}
	}

	for _, active := range snapshot.ActivePersonas {
		if _, err := tx.Exec(ctx, `
			INSERT INTO user_active_persona (user_id, persona_id)
			VALUES ($1,$2)`,
			active.UserID, active.PersonaID,
		); err != nil {
			return fmt.Errorf("导入活跃角色失败: %w", err)
		}
	}
	return nil
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func verifyImported(ctx context.Context, tx pgx.Tx, expected Report) error {
	var (
		accounts, redeemCodes, orders, refunds, ledger, audit int64
		announcements, memories, states, active               int64
		balanceFen, ledgerDelta                               int64
	)
	err := tx.QueryRow(ctx, `
		SELECT
			(SELECT count(*) FROM accounts),
			(SELECT COALESCE(sum(balance_fen), 0)::bigint FROM accounts),
			(SELECT count(*) FROM redeem_codes),
			(SELECT count(*) FROM orders),
			(SELECT count(*) FROM order_refunds),
			(SELECT count(*) FROM ledger),
			(SELECT COALESCE(sum(delta_fen), 0)::bigint FROM ledger),
			(SELECT count(*) FROM admin_audit),
			(SELECT count(*) FROM announcements),
			(SELECT count(*) FROM memories),
			(SELECT count(*) FROM user_states),
			(SELECT count(*) FROM user_active_persona)`).Scan(
		&accounts, &balanceFen, &redeemCodes, &orders, &refunds, &ledger, &ledgerDelta,
		&audit, &announcements, &memories, &states, &active,
	)
	if err != nil {
		return fmt.Errorf("导入后汇总查询失败: %w", err)
	}
	if accounts != int64(expected.Accounts) ||
		balanceFen != expected.TotalBalanceFen ||
		redeemCodes != int64(expected.RedeemCodes) ||
		orders != int64(expected.Orders) ||
		refunds != int64(expected.Refunds) ||
		ledger != int64(expected.LedgerEntries) ||
		ledgerDelta != expected.LedgerDeltaFen ||
		audit != int64(expected.AdminAuditEntries) ||
		announcements != int64(expected.Announcements) ||
		memories != int64(expected.Memories) ||
		states != int64(expected.UserStates) ||
		active != int64(expected.ActivePersonas) {
		return fmt.Errorf("导入后校验失败：accounts=%d/%d balance=%d/%d codes=%d/%d orders=%d/%d refunds=%d/%d ledger=%d/%d ledger_delta=%d/%d audit=%d/%d announcements=%d/%d memories=%d/%d states=%d/%d active=%d/%d（数据库/期望）",
			accounts, expected.Accounts,
			balanceFen, expected.TotalBalanceFen,
			redeemCodes, expected.RedeemCodes,
			orders, expected.Orders,
			refunds, expected.Refunds,
			ledger, expected.LedgerEntries,
			ledgerDelta, expected.LedgerDeltaFen,
			audit, expected.AdminAuditEntries,
			announcements, expected.Announcements,
			memories, expected.Memories,
			states, expected.UserStates,
			active, expected.ActivePersonas,
		)
	}
	return nil
}
