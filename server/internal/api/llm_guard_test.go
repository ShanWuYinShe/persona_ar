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

var guardAuthToken string

func setAllowClientLLMConfigForTest(t *testing.T, v bool) {
	t.Helper()
	old := config.Settings.AllowClientLLMConfig
	config.Settings.AllowClientLLMConfig = v
	t.Cleanup(func() { config.Settings.AllowClientLLMConfig = old })
}

func setupGuardRouter(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	llm.DefaultManager.Configure(llm.ProviderConfig{Provider: "mock"})
	t.Cleanup(func() { llm.DefaultManager.Configure(llm.ProviderConfig{Provider: "mock"}) })
	// 聊天接口现要求登录：装临时计费存储与测试账号，doGuardJSON 自动带上 token。
	oldStore := billing.DefaultStore
	billing.DefaultStore = billing.NewStore(t.TempDir(), "guard-test-secret", 100)
	t.Cleanup(func() { billing.DefaultStore = oldStore })
	_, tok, err := billing.DefaultStore.Register("guarduser", "password123")
	if err != nil {
		t.Fatalf("注册守卫测试账号失败：%v", err)
	}
	guardAuthToken = tok
	r := gin.New()
	RegisterRoutes(r)
	return r
}

func doGuardJSON(t *testing.T, r *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if guardAuthToken != "" {
		req.Header.Set("Authorization", "Bearer "+guardAuthToken)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// TestLLMConfigLockedByDefault 验证默认锁定下写配置被 403、GET 只回受限字段。
func TestLLMConfigLockedByDefault(t *testing.T) {
	setAllowClientLLMConfigForTest(t, false)
	r := setupGuardRouter(t)

	w := doGuardJSON(t, r, http.MethodPost, "/api/v1/llm/config", `{"provider":"openai","base_url":"http://127.0.0.1:1","api_key":"sk-locked","model":"m"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("锁定下 POST /llm/config 应回 403，实际 %d：%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "服务端大模型由部署方配置，客户端不可修改") {
		t.Errorf("403 文案不符：%s", w.Body.String())
	}

	w = doGuardJSON(t, r, http.MethodGet, "/api/v1/llm/config", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET /llm/config 应回 200，实际 %d", w.Code)
	}
	var view map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil {
		t.Fatalf("解析 GET 响应失败：%v", err)
	}
	if len(view) != 3 || view["mode"] == nil || view["provider"] == nil || view["model"] == nil {
		t.Errorf("GET 应只回 mode/provider/model，实际 %v", view)
	}
	if _, ok := view["api_key"]; ok {
		t.Errorf("GET 不应返回 api_key 字段")
	}
	if _, ok := view["base_url"]; ok {
		t.Errorf("GET 不应返回 base_url 字段")
	}
}

// TestLLMTestCustomConfigLocked 验证：带自定义 key 的连通性测试被 403，不带参数的普通测试放行。
func TestLLMTestCustomConfigLocked(t *testing.T) {
	setAllowClientLLMConfigForTest(t, false)
	r := setupGuardRouter(t)

	w := doGuardJSON(t, r, http.MethodPost, "/api/v1/llm/test", `{"api_key":"sk-secret-check-123"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("携带自定义 api_key 的 /llm/test 应回 403，实际 %d：%s", w.Code, w.Body.String())
	}

	w = doGuardJSON(t, r, http.MethodPost, "/api/v1/llm/test", `{}`)
	if w.Code != http.StatusOK {
		t.Fatalf("不带自定义参数的 /llm/test 应放行（mock 启发式），实际 %d：%s", w.Code, w.Body.String())
	}
}

// TestLLMConfigAllowedWhenEnabled 验证本地开发开关打开后可写配置，但响应中绝不回带密钥。
func TestLLMConfigAllowedWhenEnabled(t *testing.T) {
	setAllowClientLLMConfigForTest(t, true)
	r := setupGuardRouter(t)

	w := doGuardJSON(t, r, http.MethodPost, "/api/v1/llm/config", `{"provider":"mock","api_key":"sk-LEAKCHECK999","model":"guard-model"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("开关打开时 POST /llm/config 应回 200，实际 %d：%s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "sk-LEAKCHECK999") || strings.Contains(w.Body.String(), "api_key") {
		t.Errorf("POST 响应不应包含 api_key/密钥，实际：%s", w.Body.String())
	}

	w = doGuardJSON(t, r, http.MethodGet, "/api/v1/llm/config", "")
	var view map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &view)
	if view["model"] != "guard-model" || view["mode"] != "heuristic" {
		t.Errorf("期望 model=guard-model mode=heuristic，实际 %v", view)
	}
	if strings.Contains(w.Body.String(), "sk-LEAKCHECK999") {
		t.Errorf("GET 响应泄漏了密钥")
	}
}

// TestASRConfigLockedByDefault 验证 ASR 配置端点与 LLM 同开关锁定，GET 只回三字段。
func TestASRConfigLockedByDefault(t *testing.T) {
	setAllowClientLLMConfigForTest(t, false)
	r := setupGuardRouter(t)

	w := doGuardJSON(t, r, http.MethodPost, "/api/v1/asr/config", `{"provider":"whisper","base_url":"http://127.0.0.1:1","api_key":"sk-asr","model":"whisper-1"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("锁定下 POST /asr/config 应回 403，实际 %d：%s", w.Code, w.Body.String())
	}

	w = doGuardJSON(t, r, http.MethodGet, "/api/v1/asr/config", "")
	var view map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &view)
	if len(view) != 3 || view["provider"] == nil || view["model"] == nil || view["language"] == nil {
		t.Errorf("GET /asr/config 应只回 provider/model/language，实际 %v", view)
	}
}

// TestMessageLengthLimit 验证超长 message 在聊天/视觉接口回 400（校验在调用引擎之前）。
func TestMessageLengthLimit(t *testing.T) {
	old := config.Settings.MaxMessageRunes
	config.Settings.MaxMessageRunes = 5
	defer func() { config.Settings.MaxMessageRunes = old }()
	r := setupGuardRouter(t)

	w := doGuardJSON(t, r, http.MethodPost, "/api/v1/chat/interact", `{"user_id":"guard_len_user","message":"123456"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("超长 chat message 应回 400，实际 %d：%s", w.Code, w.Body.String())
	}

	w = doGuardJSON(t, r, http.MethodPost, "/api/v1/vision/interact", `{"user_id":"guard_len_user","message":"123456","image_base64":"ZmFrZQ=="}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("超长 vision message 应回 400，实际 %d：%s", w.Code, w.Body.String())
	}
}
