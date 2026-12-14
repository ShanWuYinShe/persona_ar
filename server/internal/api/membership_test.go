package api

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestMembershipEndpointsPurchaseAndAdminGrant(t *testing.T) {
	r, _ := setupBillingRouter(t)
	admin := map[string]string{"X-Admin-Token": "admin-test-token"}
	user := registerFull(t, r, "vipapi", "")

	w := doBillingRequest(t, r, http.MethodGet, "/api/v1/membership", "", bearerHeader(user.Token))
	if w.Code != http.StatusOK {
		t.Fatalf("查询会员应 200，实际 %d：%s", w.Code, w.Body.String())
	}
	var view struct {
		Membership struct {
			Active    bool   `json:"active"`
			Plan      string `json:"plan"`
			ExpiresAt string `json:"expires_at"`
		} `json:"membership"`
		Plans []struct {
			ID       string `json:"id"`
			PriceFen int64  `json:"price_fen"`
		} `json:"plans"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &view)
	if view.Membership.Active {
		t.Fatalf("新用户不应是会员：%s", w.Body.String())
	}
	if len(view.Plans) != 1 || view.Plans[0].ID != "vip30" || view.Plans[0].PriceFen != 1000 {
		t.Fatalf("套餐应为 vip30/1000 分，实际 %+v", view.Plans)
	}

	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/membership/purchase", `{"plan_id":"vip30"}`, bearerHeader(user.Token))
	if w.Code != http.StatusPaymentRequired {
		t.Fatalf("余额不足应 402，实际 %d：%s", w.Code, w.Body.String())
	}
	if w = doBillingRequest(t, r, http.MethodPost, "/api/v1/admin/topup", `{"username":"vipapi","amount_fen":5000}`, admin); w.Code != http.StatusOK {
		t.Fatalf("充值失败 %d：%s", w.Code, w.Body.String())
	}
	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/membership/purchase", `{"plan_id":"vip30"}`, bearerHeader(user.Token))
	if w.Code != http.StatusOK {
		t.Fatalf("购买会员应 200，实际 %d：%s", w.Code, w.Body.String())
	}
	var bought struct {
		Membership struct {
			Active    bool   `json:"active"`
			ExpiresAt string `json:"expires_at"`
		} `json:"membership"`
		BalanceFen int64 `json:"balance_fen"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &bought)
	if !bought.Membership.Active || bought.Membership.ExpiresAt == "" || bought.BalanceFen != 4100 {
		t.Fatalf("购买后应会员、有到期时间、余额 4100，实际 %s", w.Body.String())
	}

	w = doBillingRequest(t, r, http.MethodGet, "/api/v1/auth/me", "", bearerHeader(user.Token))
	if w.Code != http.StatusOK {
		t.Fatalf("/auth/me 应 200，实际 %d", w.Code)
	}
	var me map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &me)
	if _, ok := me["membership"]; !ok {
		t.Fatalf("/auth/me 应含 membership：%s", w.Body.String())
	}

	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/admin/membership", `{"username":"vipapi","days":10,"note":"test_grant"}`, admin)
	if w.Code != http.StatusOK {
		t.Fatalf("管理员赠送会员应 200，实际 %d：%s", w.Code, w.Body.String())
	}
	w = doBillingRequest(t, r, http.MethodGet, "/api/v1/admin/users?limit=5", "", admin)
	if w.Code != http.StatusOK {
		t.Fatalf("用户列表应 200，实际 %d", w.Code)
	}

	w = doBillingRequest(t, r, http.MethodGet, "/api/v1/admin/summary", "", admin)
	if w.Code != http.StatusOK {
		t.Fatalf("summary 应 200，实际 %d", w.Code)
	}
	var summary map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &summary)
	if _, ok := summary["members_active"]; !ok {
		t.Fatalf("summary 应含 members_active：%s", w.Body.String())
	}
}
