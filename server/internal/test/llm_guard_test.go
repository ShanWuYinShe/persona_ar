package test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
)

func guardPost(t *testing.T, r http.Handler, path string, payload map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	data, _ := json.Marshal(payload)
	req, _ := http.NewRequest("POST", path, bytes.NewBuffer(data))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// TestLLMConfigLockedHTTP 验证默认锁定下客户端改 LLM/ASR 配置回 403，且 GET 只回受限字段、
// mode 与 /healthz 的 llm_mode 一致。
func TestLLMConfigLockedHTTP(t *testing.T) {
	oldAllow := config.Settings.AllowClientLLMConfig
	config.Settings.AllowClientLLMConfig = false
	defer func() { config.Settings.AllowClientLLMConfig = oldAllow }()
	r := setupTestRouter()

	w := guardPost(t, r, "/api/v1/llm/config", map[string]string{
		"provider": "openai", "base_url": "http://127.0.0.1:1", "api_key": "sk-locked", "model": "m",
	})
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "服务端大模型由部署方配置，客户端不可修改") {
		t.Fatalf("锁定下 POST /llm/config 应回 403 与统一文案，实际 %d：%s", w.Code, w.Body.String())
	}

	w = guardPost(t, r, "/api/v1/llm/test", map[string]string{"api_key": "sk-locked"})
	if w.Code != http.StatusForbidden {
		t.Fatalf("携带自定义 api_key 的 /llm/test 应回 403，实际 %d：%s", w.Code, w.Body.String())
	}

	var health map[string]interface{}
	wh := httptest.NewRecorder()
	reqH, _ := http.NewRequest("GET", "/healthz", nil)
	r.ServeHTTP(wh, reqH)
	_ = json.Unmarshal(wh.Body.Bytes(), &health)

	wGet := httptest.NewRecorder()
	reqGet, _ := http.NewRequest("GET", "/api/v1/llm/config", nil)
	r.ServeHTTP(wGet, reqGet)
	var view map[string]interface{}
	_ = json.Unmarshal(wGet.Body.Bytes(), &view)
	if len(view) != 3 || view["mode"] != health["llm_mode"] {
		t.Errorf("GET /llm/config 应只回 mode/provider/model 且 mode 与 healthz 一致，healthz=%v view=%v", health["llm_mode"], view)
	}

	w = guardPost(t, r, "/api/v1/asr/config", map[string]string{
		"provider": "whisper", "base_url": "http://127.0.0.1:1", "api_key": "sk-asr", "model": "whisper-1",
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("锁定下 POST /asr/config 应回 403，实际 %d：%s", w.Code, w.Body.String())
	}
	wGet = httptest.NewRecorder()
	reqGet, _ = http.NewRequest("GET", "/api/v1/asr/config", nil)
	r.ServeHTTP(wGet, reqGet)
	var asrView map[string]interface{}
	_ = json.Unmarshal(wGet.Body.Bytes(), &asrView)
	if len(asrView) != 3 || asrView["provider"] == nil || asrView["model"] == nil || asrView["language"] == nil {
		t.Errorf("GET /asr/config 应只回 provider/model/language，实际 %v", asrView)
	}
}

// TestChatRateLimitHTTP 验证 IP+user_id 令牌桶在真实路由上生效：突发耗尽后 429 带 Retry-After，
// IP 为主键（user_id 只进日志）：同 IP 换 user_id 同样被限。桶参数在建路由前经配置设为 burst=3。
func TestChatRateLimitHTTP(t *testing.T) {
	oldBurst, oldPerMinute := config.Settings.ChatRateLimitBurst, config.Settings.ChatRateLimitPerMinute
	config.Settings.ChatRateLimitBurst = 3
	config.Settings.ChatRateLimitPerMinute = 30
	defer func() {
		config.Settings.ChatRateLimitBurst = oldBurst
		config.Settings.ChatRateLimitPerMinute = oldPerMinute
	}()
	r := setupTestRouter()

	for i := 0; i < 3; i++ {
		w := guardPost(t, r, "/api/v1/chat/interact", map[string]string{"user_id": "guard_rate_user", "message": "你好"})
		if w.Code != http.StatusOK {
			t.Fatalf("第 %d 次 chat 应放行，实际 %d：%s", i+1, w.Code, w.Body.String())
		}
	}
	w := guardPost(t, r, "/api/v1/chat/interact", map[string]string{"user_id": "guard_rate_user", "message": "你好"})
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("突发耗尽后应回 429，实际 %d：%s", w.Code, w.Body.String())
	}
	if w.Header().Get("Retry-After") == "" {
		t.Errorf("429 应带 Retry-After 头")
	}

	// IP 主键：同 IP 换 user_id 同样被限，随机 user_id 绕不过去。
	w = guardPost(t, r, "/api/v1/chat/interact", map[string]string{"user_id": "guard_rate_other", "message": "你好"})
	if w.Code != http.StatusTooManyRequests {
		t.Errorf("同 IP 换 user_id 应同样回 429（IP 主键），实际 %d：%s", w.Code, w.Body.String())
	}
}
