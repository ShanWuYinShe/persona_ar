package pgstore

import (
	"errors"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
)

// PurchaseMembership 余额购买/续费会员：扣款写 membership_purchase 流水；续费从当前到期时间叠加。
func (s *Store) PurchaseMembership(accountID, planID string) (*billing.Account, error) {
	plans := billing.MembershipPlans()
	var plan *billing.MembershipPlanDef
	for i := range plans {
		if plans[i].ID == planID {
			plan = &plans[i]
			break
		}
	}
	if plan == nil {
		return nil, billing.ErrInvalidMembershipPlan
	}
	ctx, cancel := s.queryContext()
	defer cancel()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	acc, err := getAccountByID(ctx, tx, accountID, true)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, billing.ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}
	if acc.BalanceFen < plan.PriceFen {
		return nil, billing.ErrInsufficientBalance
	}
	now := s.now()
	base := now
	if acc.MembershipExpiresAt != nil && acc.MembershipExpiresAt.After(now) {
		base = *acc.MembershipExpiresAt
	}
	expires := base.AddDate(0, 0, plan.Days)
	acc.MembershipPlan = plan.ID
	acc.MembershipExpiresAt = &expires
	if _, err := tx.Exec(ctx, `UPDATE accounts SET membership_plan=$2, membership_expires_at=$3 WHERE id=$1`, acc.ID, acc.MembershipPlan, expires); err != nil {
		return nil, err
	}
	if err := s.applyDeltaTx(ctx, tx, acc, -plan.PriceFen, billing.LedgerEntry{Type: billing.LedgerMembershipPurchase, Note: plan.ID + ":" + strconv.Itoa(plan.Days)}); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	copied := *acc
	return &copied, nil
}

// GrantMembership 管理端赠送/延长会员（days 天，不扣余额），写 admin_membership 流水。
func (s *Store) GrantMembership(username string, days int, note string) (*billing.Account, error) {
	if days <= 0 || days > 3650 {
		return nil, billing.ErrInvalidAmount
	}
	ctx, cancel := s.queryContext()
	defer cancel()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	acc, err := getAccountByUsername(ctx, tx, username, true)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, billing.ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}
	now := s.now()
	base := now
	if acc.MembershipExpiresAt != nil && acc.MembershipExpiresAt.After(now) {
		base = *acc.MembershipExpiresAt
	}
	expires := base.AddDate(0, 0, days)
	acc.MembershipPlan = billing.PlanVIP30
	acc.MembershipExpiresAt = &expires
	if note == "" {
		note = "admin_grant:" + strconv.Itoa(days) + "d"
	}
	if _, err := tx.Exec(ctx, `UPDATE accounts SET membership_plan=$2, membership_expires_at=$3 WHERE id=$1`, acc.ID, acc.MembershipPlan, expires); err != nil {
		return nil, err
	}
	if err := s.applyDeltaTx(ctx, tx, acc, 0, billing.LedgerEntry{Type: billing.LedgerAdminMembership, Note: note}); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	copied := *acc
	return &copied, nil
}

// ActiveMembers 当前会员数。
func (s *Store) ActiveMembers() int {
	ctx, cancel := s.queryContext()
	defer cancel()
	var n int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM accounts WHERE membership_expires_at > $1`, s.now()).Scan(&n); err != nil {
		return 0
	}
	return n
}
