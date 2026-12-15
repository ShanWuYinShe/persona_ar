package api

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestAccountExportAndDeletionEndpoints(t *testing.T) {
	r, _ := setupBillingRouter(t)
	admin := map[string]string{"X-Admin-Token": "admin-test-token"}
	user := registerFull(t, r, "complianceapi", "")

	w := doBillingRequest(t, r, http.MethodGet, "/api/v1/auth/export", "", bearerHeader(user.Token))
	if w.Code != http.StatusOK {
		t.Fatalf("导出应 200，实际 %d：%s", w.Code, w.Body.String())
	}
	var exp map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &exp)
	if exp["account"] == nil || exp["ledger"] == nil || exp["membership"] == nil {
		t.Fatalf("导出应包含 account/ledger/membership：%s", w.Body.String())
	}

	w = doBillingRequest(t, r, http.MethodDelete, "/api/v1/auth/account", `{"password":"wrong-pass"}`, bearerHeader(user.Token))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("密码错误应 401，实际 %d：%s", w.Code, w.Body.String())
	}
	w = doBillingRequest(t, r, http.MethodDelete, "/api/v1/auth/account", `{"password":"password123"}`, bearerHeader(user.Token))
	if w.Code != http.StatusConflict {
		t.Fatalf("有余额应 409，实际 %d：%s", w.Code, w.Body.String())
	}
	if w = doBillingRequest(t, r, http.MethodPost, "/api/v1/admin/balance", `{"username":"complianceapi","balance_fen":0}`, admin); w.Code != http.StatusOK {
		t.Fatalf("清零失败 %d：%s", w.Code, w.Body.String())
	}
	w = doBillingRequest(t, r, http.MethodDelete, "/api/v1/auth/account", `{"password":"password123"}`, bearerHeader(user.Token))
	if w.Code != http.StatusOK {
		t.Fatalf("注销应 200，实际 %d：%s", w.Code, w.Body.String())
	}
	w = doBillingRequest(t, r, http.MethodGet, "/api/v1/auth/me", "", bearerHeader(user.Token))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("注销后旧 token 应 401，实际 %d", w.Code)
	}
}
