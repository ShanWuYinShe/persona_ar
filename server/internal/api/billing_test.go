package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
	"github.com/ShanWuYinShe/persona_ar/server/internal/llm"
)

func setupBillingRouter(t *testing.T) (*gin.Engine, *billing.Store) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	oldStore := billing.DefaultStore
	store := billing.NewStore(t.TempDir(), "api-billing-secret", 100)
	billing.DefaultStore = store
	t.Cleanup(func() { billing.DefaultStore = oldStore })
	oldAdmin := config.Settings.AdminToken
	config.Settings.AdminToken = "admin-test-token"
	t.Cleanup(func() { config.Settings.AdminToken = oldAdmin })
	llm.DefaultManager.Configure(llm.ProviderConfig{Provider: "mock"})
	t.Cleanup(func() { llm.DefaultManager.Configure(llm.ProviderConfig{Provider: "mock"}) })
	r := gin.New()
	RegisterRoutes(r)
	return r, store
}

func doBillingRequest(t *testing.T, r *gin.Engine, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var reader *strings.Reader
	if body != "" {
		reader = strings.NewReader(body)
	} else {
		reader = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func bearerHeader(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token}
}

func registerViaBillingHTTP(t *testing.T, r *gin.Engine, username string) string {
	t.Helper()
	w := doBillingRequest(t, r, http.MethodPost, "/api/v1/auth/register", `{"username":"`+username+`","password":"password123"}`, nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("注册 %s 应回 201，实际 %d：%s", username, w.Code, w.Body.String())
	}
	var resp struct {
		Token   string `json:"token"`
		Account struct {
			BalanceFen int64 `json:"balance_fen"`
		} `json:"account"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || resp.Token == "" {
		t.Fatalf("注册响应解析失败 err=%v body=%s", err, w.Body.String())
	}
	return resp.Token
}

func TestAuthRegisterLoginMe(t *testing.T) {
	r, _ := setupBillingRouter(t)

	w := doBillingRequest(t, r, http.MethodPost, "/api/v1/auth/register", `{"username":"alice_1","password":"password123"}`, nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("注册应回 201，实际 %d：%s", w.Code, w.Body.String())
	}
	var reg struct {
		Token   string `json:"token"`
		Account struct {
			Username   string `json:"username"`
			BalanceFen int64  `json:"balance_fen"`
		} `json:"account"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &reg)
	if reg.Token == "" || reg.Account.BalanceFen != 100 {
		t.Fatalf("注册应返回 token 与赠送 100 分，实际 %+v", reg)
	}

	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/auth/register", `{"username":"alice_1","password":"password123"}`, nil)
	if w.Code != http.StatusConflict {
		t.Fatalf("重名注册应回 409，实际 %d：%s", w.Code, w.Body.String())
	}
	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/auth/register", `{"username":"ab","password":"password123"}`, nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("过短用户名应回 400，实际 %d", w.Code)
	}
	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/auth/login", `{"username":"alice_1","password":"wrong-password"}`, nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("错误密码应回 401，实际 %d", w.Code)
	}
	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/auth/login", `{"username":"alice_1","password":"password123"}`, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("正确登录应回 200，实际 %d：%s", w.Code, w.Body.String())
	}

	w = doBillingRequest(t, r, http.MethodGet, "/api/v1/auth/me", "", nil)
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "login_required") {
		t.Fatalf("未登录 me 应回 401 login_required，实际 %d：%s", w.Code, w.Body.String())
	}
	w = doBillingRequest(t, r, http.MethodGet, "/api/v1/auth/me", "", bearerHeader(reg.Token))
	if w.Code != http.StatusOK {
		t.Fatalf("带 token 的 me 应回 200，实际 %d：%s", w.Code, w.Body.String())
	}
	var me struct {
		Account struct {
			Username   string `json:"username"`
			BalanceFen int64  `json:"balance_fen"`
		} `json:"account"`
		Usage struct {
			TodayCalls   int   `json:"today_calls"`
			TodayCostFen int64 `json:"today_cost_fen"`
		} `json:"usage"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &me)
	if me.Account.Username != "alice_1" || me.Usage.TodayCalls != 0 {
		t.Errorf("me 内容不符：%+v", me)
	}
}

// TestChatGate401And402 验证聊天闸门：未登录 401 login_required，余额 0 时 402 insufficient_balance 且不进入引擎。
func TestChatGate401And402(t *testing.T) {
	r, store := setupBillingRouter(t)

	w := doBillingRequest(t, r, http.MethodPost, "/api/v1/chat/interact", `{"user_id":"gate_user","message":"你好"}`, nil)
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "login_required") {
		t.Fatalf("未登录 chat 应回 401 login_required，实际 %d：%s", w.Code, w.Body.String())
	}

	token := registerViaBillingHTTP(t, r, "bob_gate")
	if _, err := store.SetBalance("bob_gate", 0); err != nil {
		t.Fatalf("设零余额失败：%v", err)
	}
	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/chat/interact", `{"user_id":"gate_user","message":"你好"}`, bearerHeader(token))
	if w.Code != http.StatusPaymentRequired || !strings.Contains(w.Body.String(), "insufficient_balance") {
		t.Fatalf("余额 0 应回 402 insufficient_balance，实际 %d：%s", w.Code, w.Body.String())
	}
	var body struct {
		Code       string `json:"code"`
		BalanceFen int64  `json:"balance_fen"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if body.BalanceFen != 0 {
		t.Errorf("402 应携带 balance_fen=0，实际 %d", body.BalanceFen)
	}
}

// TestAdminEndpoints 验证管理员鉴权（未配置 503、错 token 401）与充值/兑换码/设余额/流水查询。
func TestAdminEndpoints(t *testing.T) {
	r, _ := setupBillingRouter(t)
	token := registerViaBillingHTTP(t, r, "carol_admin")

	oldAdmin := config.Settings.AdminToken
	config.Settings.AdminToken = ""
	w := doBillingRequest(t, r, http.MethodGet, "/api/v1/admin/users", "", map[string]string{"X-Admin-Token": "anything"})
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("未配置 ADMIN_TOKEN 时管理接口应回 503，实际 %d：%s", w.Code, w.Body.String())
	}
	config.Settings.AdminToken = oldAdmin

	w = doBillingRequest(t, r, http.MethodGet, "/api/v1/admin/users", "", map[string]string{"X-Admin-Token": "wrong-token"})
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("错误管理员 token 应回 401，实际 %d", w.Code)
	}
	admin := map[string]string{"X-Admin-Token": "admin-test-token"}

	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/admin/topup", `{"username":"carol_admin","amount_fen":50,"note":"test"}`, admin)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "150") {
		t.Fatalf("充值应成功且余额 150，实际 %d：%s", w.Code, w.Body.String())
	}
	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/admin/topup", `{"username":"nosuchuser","amount_fen":50}`, admin)
	if w.Code != http.StatusNotFound {
		t.Fatalf("给不存在用户充值应回 404，实际 %d", w.Code)
	}

	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/admin/codes", `{"amount_fen":25,"count":2}`, admin)
	if w.Code != http.StatusOK {
		t.Fatalf("生成兑换码应回 200，实际 %d：%s", w.Code, w.Body.String())
	}
	var codesResp struct {
		Codes []string `json:"codes"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &codesResp)
	if len(codesResp.Codes) != 2 {
		t.Fatalf("应生成 2 张兑换码，实际 %v", codesResp.Codes)
	}

	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/auth/redeem", `{"code":"`+codesResp.Codes[0]+`"}`, bearerHeader(token))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "175") {
		t.Fatalf("兑换应入账到 175，实际 %d：%s", w.Code, w.Body.String())
	}
	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/auth/redeem", `{"code":"`+codesResp.Codes[0]+`"}`, bearerHeader(token))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("重复兑换应回 400，实际 %d", w.Code)
	}

	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/admin/balance", `{"username":"carol_admin","balance_fen":33}`, admin)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "\"balance_fen\":33") {
		t.Fatalf("设余额应回 200 且余额 33，实际 %d：%s", w.Code, w.Body.String())
	}

	w = doBillingRequest(t, r, http.MethodGet, "/api/v1/admin/ledger?username=carol_admin", "", admin)
	if w.Code != http.StatusOK {
		t.Fatalf("查流水应回 200，实际 %d", w.Code)
	}
	var ledgerResp struct {
		Entries []struct {
			Type string `json:"type"`
		} `json:"entries"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &ledgerResp)
	found := map[string]bool{}
	for _, e := range ledgerResp.Entries {
		found[e.Type] = true
	}
	for _, want := range []string{"signup_bonus", "topup", "redeem", "admin_adjust"} {
		if !found[want] {
			t.Errorf("流水缺少类型 %s，实际 %v", want, found)
		}
	}
}

// TestAuthRateLimit 验证登录接口单独 IP 限流：突发耗尽后回 429。
func TestAuthRateLimit(t *testing.T) {
	r, _ := setupBillingRouter(t)
	// 不按固定第 11 次断言：bcrypt 慢的 runner 上 10/min 桶会补入新令牌，
	// 但只要尝试间隔小于补令牌周期，突发额度必然在有限次内耗尽并出现 429。
	saw429 := false
	for i := 0; i < 40; i++ {
		w := doBillingRequest(t, r, http.MethodPost, "/api/v1/auth/login", `{"username":"nosuchuser","password":"wrong-password"}`, nil)
		if w.Code == http.StatusTooManyRequests {
			saw429 = true
			break
		}
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("第 %d 次登录尝试应回 401 或 429，实际 %d：%s", i+1, w.Code, w.Body.String())
		}
	}
	if !saw429 {
		t.Fatalf("40 次登录尝试内应至少触发一次限流 429")
	}
}
