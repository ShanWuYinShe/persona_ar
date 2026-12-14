package billing

import (
	"errors"
	"math"
	"time"

	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
)

// 会员套餐（当前仅月卡）；价格与折扣由环境变量配置，未配置时用默认值。
const (
	PlanVIP30     = "vip30"
	PlanVIP30Days = 30
)

// ErrInvalidMembershipPlan 未知会员套餐。
var ErrInvalidMembershipPlan = errors.New("会员套餐不存在")

// MembershipPlanDef 对外套餐定义。
type MembershipPlanDef struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	Days     int      `json:"days"`
	PriceFen int64    `json:"price_fen"`
	Benefits []string `json:"benefits"`
}

// MembershipInfo 会员状态视图（/auth/me 与 /membership 共用）。
type MembershipInfo struct {
	Active          bool       `json:"active"`
	Plan            string     `json:"plan,omitempty"`
	ExpiresAt       *time.Time `json:"expires_at,omitempty"`
	DiscountPercent int        `json:"discount_percent"`
}

func vipMonthPriceFen() int64 {
	if config.Settings != nil && config.Settings.VIPMonthPriceFen > 0 {
		return int64(config.Settings.VIPMonthPriceFen)
	}
	return 1000
}

// VIPDiscountPercent 会员折扣百分比（50 表示按 50% 收费）；非法值回退 50。
func VIPDiscountPercent() int {
	p := 50
	if config.Settings != nil && config.Settings.VIPDiscountPercent > 0 && config.Settings.VIPDiscountPercent <= 100 {
		p = config.Settings.VIPDiscountPercent
	}
	return p
}

// DiscountFen 按百分比折算计费金额：向上取整，最低 1 分；percent>=100 不折。
func DiscountFen(costFen int64, percent int) int64 {
	if costFen <= 0 {
		return 0
	}
	if percent <= 0 || percent >= 100 {
		return costFen
	}
	raw := float64(costFen) * float64(percent) / 100
	c := int64(math.Ceil(raw))
	if c < 1 {
		c = 1
	}
	return c
}

// MembershipActive 当前时间是否处于会员有效期。
func (a *Account) MembershipActive(now time.Time) bool {
	return a != nil && a.MembershipExpiresAt != nil && now.Before(*a.MembershipExpiresAt)
}

// MembershipInfoFor 生成账号会员状态视图。
func MembershipInfoFor(a *Account) MembershipInfo {
	info := MembershipInfo{DiscountPercent: VIPDiscountPercent()}
	if a != nil && a.MembershipActive(time.Now()) {
		info.Active = true
		info.Plan = a.MembershipPlan
		if info.Plan == "" {
			info.Plan = PlanVIP30
		}
		info.ExpiresAt = a.MembershipExpiresAt
	}
	return info
}

// MembershipPlans 返回可购套餐（价格来自配置）。
func MembershipPlans() []MembershipPlanDef {
	return []MembershipPlanDef{{
		ID: PlanVIP30, Label: "会员月卡", Days: PlanVIP30Days, PriceFen: vipMonthPriceFen(),
		Benefits: []string{"外部 LLM 调用按会员价计费", "会员专属标识", "到期前可续费叠加"},
	}}
}

func membershipPlanByID(id string) (MembershipPlanDef, bool) {
	for _, p := range MembershipPlans() {
		if p.ID == id {
			return p, true
		}
	}
	return MembershipPlanDef{}, false
}

// PurchaseMembership 余额购买/续费会员：扣款写 membership_purchase 流水；续费从当前到期时间叠加。
func (s *Store) PurchaseMembership(accountID, planID string) (*Account, error) {
	plan, ok := membershipPlanByID(planID)
	if !ok {
		return nil, ErrInvalidMembershipPlan
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	acc, exists := s.accounts[accountID]
	if !exists {
		return nil, ErrUserNotFound
	}
	if acc.BalanceFen < plan.PriceFen {
		return nil, ErrInsufficientBalance
	}
	now := s.now()
	base := now
	if acc.MembershipExpiresAt != nil && acc.MembershipExpiresAt.After(now) {
		base = *acc.MembershipExpiresAt
	}
	expires := base.AddDate(0, 0, plan.Days)
	acc.MembershipPlan = plan.ID
	acc.MembershipExpiresAt = &expires
	s.applyDeltaLocked(acc, -plan.PriceFen, LedgerEntry{Type: LedgerMembershipPurchase, Note: plan.ID + ":" + itoa(plan.Days)})
	s.saveAccountsLocked()
	copied := *acc
	return &copied, nil
}

// GrantMembership 管理端赠送/延长会员（days 天，不扣余额），写 admin_membership 流水。
func (s *Store) GrantMembership(username string, days int, note string) (*Account, error) {
	if days <= 0 || days > 3650 {
		return nil, ErrInvalidAmount
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.byUsername[username]
	if !ok {
		return nil, ErrUserNotFound
	}
	acc := s.accounts[id]
	now := s.now()
	base := now
	if acc.MembershipExpiresAt != nil && acc.MembershipExpiresAt.After(now) {
		base = *acc.MembershipExpiresAt
	}
	expires := base.AddDate(0, 0, days)
	acc.MembershipPlan = PlanVIP30
	acc.MembershipExpiresAt = &expires
	if note == "" {
		note = "admin_grant:" + itoa(days) + "d"
	}
	s.applyDeltaLocked(acc, 0, LedgerEntry{Type: LedgerAdminMembership, Note: note})
	s.saveAccountsLocked()
	copied := *acc
	return &copied, nil
}

// ActiveMembers 当前会员数（管理后台总览）。
func (s *Store) ActiveMembers() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	n := 0
	for _, acc := range s.accounts {
		if acc.MembershipActive(now) {
			n++
		}
	}
	return n
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	buf := make([]byte, 0, 8)
	for n > 0 {
		buf = append([]byte{byte('0' + n%10)}, buf...)
		n /= 10
	}
	return string(buf)
}
