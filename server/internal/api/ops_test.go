package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
)

type registerFullResp struct {
	Token   string `json:"token"`
	Account struct {
		ID         string `json:"id"`
		Username   string `json:"username"`
		InviteCode string `json:"invite_code"`
		BalanceFen int64  `json:"balance_fen"`
	} `json:"account"`
}

func registerFull(t *testing.T, r *gin.Engine, username, inviteCode string) registerFullResp {
	t.Helper()
	body := `{"username":"` + username + `","password":"password123"`
	if inviteCode != "" {
		body += `,"invite_code":"` + inviteCode + `"`
	}
	body += "}"
	w := doBillingRequest(t, r, http.MethodPost, "/api/v1/auth/register", body, nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("注册 %s 应回 201，实际 %d：%s", username, w.Code, w.Body.String())
	}
	var resp registerFullResp
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || resp.Token == "" {
		t.Fatalf("注册响应解析失败 err=%v body=%s", err, w.Body.String())
	}
	return resp
}

func TestBillingLedgerEndpointPagination(t *testing.T) {
	r, _ := setupBillingRouter(t)
	admin := map[string]string{"X-Admin-Token": "admin-test-token"}
	alice := registerFull(t, r, "ledgeralice", "")
	bob := registerFull(t, r, "ledgerbob99", "")
	for _, amt := range []string{"10", "20", "30"} {
		w := doBillingRequest(t, r, http.MethodPost, "/api/v1/admin/topup", `{"username":"ledgeralice","amount_fen":`+amt+`}`, admin)
		if w.Code != http.StatusOK {
			t.Fatalf("充值失败 %d：%s", w.Code, w.Body.String())
		}
	}
	type ledgerResp struct {
		Entries []struct {
			TS       string `json:"ts"`
			Type     string `json:"type"`
			DeltaFen int64  `json:"delta_fen"`
		} `json:"entries"`
		HasMore bool `json:"has_more"`
	}
	get := func(token, path string) ledgerResp {
		t.Helper()
		w := doBillingRequest(t, r, http.MethodGet, path, "", bearerHeader(token))
		if w.Code != http.StatusOK {
			t.Fatalf("查账单应回 200，实际 %d：%s", w.Code, w.Body.String())
		}
		var resp ledgerResp
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
		return resp
	}
	page1 := get(alice.Token, "/api/v1/billing/ledger?type=topup&limit=2")
	if len(page1.Entries) != 2 || !page1.HasMore || page1.Entries[0].DeltaFen != 30 || page1.Entries[1].DeltaFen != 20 {
		t.Fatalf("第一页应为 30/20 且 has_more，实际 %+v", page1)
	}
	page2 := get(alice.Token, "/api/v1/billing/ledger?type=topup&limit=2&before="+url.QueryEscape(page1.Entries[1].TS))
	if len(page2.Entries) != 1 || page2.HasMore || page2.Entries[0].DeltaFen != 10 {
		t.Fatalf("第二页应为 10 且无更多，实际 %+v", page2)
	}
	// 越权隔离：Bob 只能看自己的流水（只有注册赠送一条）。
	bobPage := get(bob.Token, "/api/v1/billing/ledger?limit=50")
	if len(bobPage.Entries) != 1 || bobPage.Entries[0].Type != "signup_bonus" {
		t.Fatalf("Bob 账单应只有本人注册赠送，实际 %+v", bobPage)
	}
	w := doBillingRequest(t, r, http.MethodGet, "/api/v1/billing/ledger", "", nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("未登录查账单应回 401，实际 %d", w.Code)
	}
}

func TestPasswordChangeAndLogoutHTTP(t *testing.T) {
	r, _ := setupBillingRouter(t)
	reg := registerFull(t, r, "pwhttpuser", "")

	w := doBillingRequest(t, r, http.MethodPost, "/api/v1/auth/password", `{"old_password":"wrong-old-password","new_password":"newpassword456"}`, bearerHeader(reg.Token))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("旧密码错误应回 401，实际 %d：%s", w.Code, w.Body.String())
	}
	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/auth/password", `{"old_password":"password123","new_password":"password123"}`, bearerHeader(reg.Token))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("新旧相同应回 400，实际 %d", w.Code)
	}
	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/auth/password", `{"old_password":"password123","new_password":"newpassword456"}`, bearerHeader(reg.Token))
	if w.Code != http.StatusOK {
		t.Fatalf("改密应回 200，实际 %d：%s", w.Code, w.Body.String())
	}
	var changed struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &changed)
	if changed.Token == "" || changed.Token == reg.Token {
		t.Fatalf("改密应返回新 token，实际 %+v", changed)
	}
	w = doBillingRequest(t, r, http.MethodGet, "/api/v1/auth/me", "", bearerHeader(reg.Token))
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "token_revoked") {
		t.Fatalf("改密后旧 token 应回 401 token_revoked，实际 %d：%s", w.Code, w.Body.String())
	}
	w = doBillingRequest(t, r, http.MethodGet, "/api/v1/auth/me", "", bearerHeader(changed.Token))
	if w.Code != http.StatusOK {
		t.Fatalf("新 token 应可用，实际 %d", w.Code)
	}

	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/auth/logout", "", bearerHeader(changed.Token))
	if w.Code != http.StatusOK {
		t.Fatalf("登出应回 200，实际 %d：%s", w.Code, w.Body.String())
	}
	w = doBillingRequest(t, r, http.MethodGet, "/api/v1/auth/me", "", bearerHeader(changed.Token))
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "token_revoked") {
		t.Fatalf("登出后 token 应失效，实际 %d：%s", w.Code, w.Body.String())
	}
}

func TestBanHTTP(t *testing.T) {
	r, _ := setupBillingRouter(t)
	admin := map[string]string{"X-Admin-Token": "admin-test-token"}
	reg := registerFull(t, r, "banhttpuser", "")

	w := doBillingRequest(t, r, http.MethodPost, "/api/v1/admin/ban", `{"username":"banhttpuser","banned":true}`, admin)
	if w.Code != http.StatusOK {
		t.Fatalf("封禁应回 200，实际 %d：%s", w.Code, w.Body.String())
	}
	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/auth/login", `{"username":"banhttpuser","password":"password123"}`, nil)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "account_banned") {
		t.Fatalf("封禁后登录应回 403 account_banned，实际 %d：%s", w.Code, w.Body.String())
	}
	w = doBillingRequest(t, r, http.MethodGet, "/api/v1/auth/me", "", bearerHeader(reg.Token))
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "account_banned") {
		t.Fatalf("封禁后旧 token 调 me 应回 403，实际 %d：%s", w.Code, w.Body.String())
	}
	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/chat/interact", `{"user_id":"banchat","message":"你好"}`, bearerHeader(reg.Token))
	if w.Code != http.StatusForbidden {
		t.Fatalf("封禁后聊天闸门应回 403，实际 %d：%s", w.Code, w.Body.String())
	}

	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/admin/ban", `{"username":"banhttpuser","banned":false}`, admin)
	if w.Code != http.StatusOK {
		t.Fatalf("解封应回 200，实际 %d", w.Code)
	}
	w = doBillingRequest(t, r, http.MethodGet, "/api/v1/auth/me", "", bearerHeader(reg.Token))
	if w.Code != http.StatusOK {
		t.Fatalf("解封后旧 token 应恢复可用，实际 %d：%s", w.Code, w.Body.String())
	}
}

func TestInviteAndCheckinHTTP(t *testing.T) {
	r, _ := setupBillingRouter(t)
	inviter := registerFull(t, r, "invitehost1", "")
	if inviter.Account.InviteCode == "" {
		t.Fatalf("注册响应应带 invite_code，实际 %+v", inviter.Account)
	}
	w := doBillingRequest(t, r, http.MethodPost, "/api/v1/auth/register", `{"username":"invitebad1","password":"password123","invite_code":"ZZZZZZZZ"}`, nil)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid_invite_code") {
		t.Fatalf("无效邀请码应回 400 invalid_invite_code，实际 %d：%s", w.Code, w.Body.String())
	}
	invitee := registerFull(t, r, "inviteguest1", inviter.Account.InviteCode)
	if invitee.Account.BalanceFen != 150 {
		t.Fatalf("被邀请人余额应为 150，实际 %+v", invitee.Account)
	}
	if got := meBalanceFen(t, r, inviter.Token); got != 200 {
		t.Fatalf("邀请人余额应为 200，实际 %d", got)
	}

	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/auth/checkin", "", bearerHeader(invitee.Token))
	if w.Code != http.StatusOK {
		t.Fatalf("签到应回 200，实际 %d：%s", w.Code, w.Body.String())
	}
	var checkinResp struct {
		BalanceFen int64 `json:"balance_fen"`
		AmountFen  int64 `json:"amount_fen"`
		Streak     int   `json:"streak"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &checkinResp)
	if checkinResp.AmountFen != 10 || checkinResp.Streak != 1 || checkinResp.BalanceFen != 160 {
		t.Fatalf("签到响应不符：%+v", checkinResp)
	}
	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/auth/checkin", "", bearerHeader(invitee.Token))
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "already_checked_in") {
		t.Fatalf("重复签到应回 409 already_checked_in，实际 %d：%s", w.Code, w.Body.String())
	}
	w = doBillingRequest(t, r, http.MethodGet, "/api/v1/auth/me", "", bearerHeader(invitee.Token))
	var me struct {
		Checkin struct {
			CheckedInToday bool  `json:"checked_in_today"`
			AmountFen      int64 `json:"amount_fen"`
			Streak         int   `json:"streak"`
		} `json:"checkin"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &me)
	if !me.Checkin.CheckedInToday || me.Checkin.Streak != 1 || me.Checkin.AmountFen != 10 {
		t.Fatalf("me 签到视图不符：%+v", me.Checkin)
	}
}

func TestAdminSummaryAndPage(t *testing.T) {
	snap := snapshotPayConfig()
	t.Cleanup(snap.restore)
	config.Settings.PayMockEnabled = true
	r, store := setupBillingRouter(t)
	_ = store
	token := registerViaBillingHTTP(t, r, "summaryuser1")
	admin := map[string]string{"X-Admin-Token": "admin-test-token"}

	w := doBillingRequest(t, r, http.MethodPost, "/api/v1/pay/orders", `{"provider":"mock","amount_fen":500}`, bearerHeader(token))
	if w.Code != http.StatusCreated {
		t.Fatalf("Mock 下单失败 %d：%s", w.Code, w.Body.String())
	}
	var created struct {
		OrderID string `json:"order_id"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/pay/mock/"+created.OrderID+"/pay", "", bearerHeader(token))
	if w.Code != http.StatusOK {
		t.Fatalf("Mock 确认支付失败 %d：%s", w.Code, w.Body.String())
	}

	w = doBillingRequest(t, r, http.MethodGet, "/api/v1/admin/summary", "", admin)
	if w.Code != http.StatusOK {
		t.Fatalf("查统计应回 200，实际 %d：%s", w.Code, w.Body.String())
	}
	var summary struct {
		Users           int   `json:"users"`
		TotalBalanceFen int64 `json:"total_balance_fen"`
		PaidOrders      int   `json:"paid_orders"`
		RevenueFen      int64 `json:"revenue_fen"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &summary)
	if summary.Users != 1 || summary.TotalBalanceFen != 600 || summary.PaidOrders != 1 || summary.RevenueFen != 500 {
		t.Fatalf("统计不符：%+v", summary)
	}

	w = doBillingRequest(t, r, http.MethodGet, "/admin", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /admin 应回 200，实际 %d", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, "X-Admin-Token") || !strings.Contains(body, "localStorage") || !strings.Contains(body, "admin_token") {
		t.Errorf("/admin 页面应包含 Token 输入与 localStorage 记忆逻辑")
	}
	if strings.Contains(body, "cdn") || strings.Contains(body, "https://") {
		t.Errorf("/admin 页面不应含外部资源引用")
	}
}
