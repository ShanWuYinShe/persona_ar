package api

import (
	"net/http"
	"testing"

	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
)

func TestAdminMultiActorAndAudit(t *testing.T) {
	r, _ := setupBillingRouter(t)
	old := config.Settings.AdminTokens
	config.Settings.AdminTokens = "ops:ops-token-123,finance:fin-token-456"
	defer func() { config.Settings.AdminTokens = old }()
	registerFull(t, r, "audituser", "")

	// 具名管理员可执行管理操作，且非法 token 仍被拒绝。
	w := doBillingRequest(t, r, http.MethodPost, "/api/v1/admin/topup", `{"username":"audituser","amount_fen":50}`, map[string]string{"X-Admin-Token": "ops-token-123"})
	if w.Code != http.StatusOK {
		t.Fatalf("具名管理员充值应 200，实际 %d：%s", w.Code, w.Body.String())
	}
	if w = doBillingRequest(t, r, http.MethodGet, "/api/v1/admin/summary", "", map[string]string{"X-Admin-Token": "wrong-token"}); w.Code != http.StatusUnauthorized {
		t.Fatalf("错误 token 应 401，实际 %d", w.Code)
	}
	if w = doBillingRequest(t, r, http.MethodGet, "/api/v1/admin/me", "", map[string]string{"X-Admin-Token": "ops-token-123"}); w.Code != http.StatusOK || !contains(w.Body.String(), "ops") {
		t.Fatalf("/admin/me 应返回 ops，实际 %d：%s", w.Code, w.Body.String())
	}
	if w = doBillingRequest(t, r, http.MethodPost, "/api/v1/admin/ban", `{"username":"audituser","banned":true}`, map[string]string{"X-Admin-Token": "fin-token-456"}); w.Code != http.StatusOK {
		t.Fatalf("第二名管理员应可封禁，实际 %d", w.Code)
	}
	w = doBillingRequest(t, r, http.MethodGet, "/api/v1/admin/audit?limit=10", "", map[string]string{"X-Admin-Token": "admin-test-token"})
	if w.Code != http.StatusOK {
		t.Fatalf("审计接口应 200，实际 %d", w.Code)
	}
	body := w.Body.String()
	if !contains(body, "ops") || !contains(body, "topup") || !contains(body, "finance") || !contains(body, "ban") {
		t.Fatalf("审计应包含两名管理员的操作记录：%s", body)
	}
	if contains(body, "ops-token-123") || contains(body, "fin-token-456") {
		t.Fatalf("审计不得包含管理员令牌：%s", body)
	}
}

func contains(s, sub string) bool { return len(s) >= len(sub) && indexOf(s, sub) >= 0 }

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
