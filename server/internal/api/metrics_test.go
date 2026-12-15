package api

import (
	"net/http"
	"strings"
	"testing"
)

func TestMetricsEndpointExposesHTTPAndBusinessMetrics(t *testing.T) {
	r, _ := setupBillingRouter(t)
	// 制造一次有路由模板的请求与一次未匹配路径。
	doBillingRequest(t, r, http.MethodGet, "/api/v1/auth/me", "", nil)
	doBillingRequest(t, r, http.MethodGet, "/definitely/not/a/route", "", nil)
	w := doBillingRequest(t, r, http.MethodGet, "/metrics", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("/metrics 应 200，实际 %d", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "text/plain") {
		t.Fatalf("/metrics Content-Type 应为 text/plain，实际 %q", ct)
	}
	body := w.Body.String()
	for _, want := range []string{
		"persona_http_requests_total{",
		"route=\"/api/v1/auth/me\"",
		"route=\"unmatched\"",
		"persona_http_request_duration_seconds_sum{",
		"persona_uptime_seconds ",
		"persona_users ",
		"persona_balance_fen_total ",
		"persona_revenue_fen_total ",
		"persona_active_members ",
		"persona_paid_orders ",
		"persona_build_info{version=",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("/metrics 缺少 %q：%s", want, body)
		}
	}
	if strings.Contains(strings.ToLower(body), "token") || strings.Contains(body, "DevPass") {
		t.Fatalf("/metrics 不应暴露任何令牌或口令：%s", body)
	}
}
