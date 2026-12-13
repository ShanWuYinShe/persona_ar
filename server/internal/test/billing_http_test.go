package test

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"

	"github.com/ShanWuYinShe/persona_ar/server/internal/api"
	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
	"github.com/ShanWuYinShe/persona_ar/server/internal/llm"
	"github.com/ShanWuYinShe/persona_ar/server/internal/model"
)

// setupRawRouter 不注入测试登录态，供计费闸门专项用例验证 401/402 与关闭码。
func setupRawRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	api.RegisterRoutes(r)
	return r
}

func billingPost(t *testing.T, r http.Handler, path, body, token string) *httptest.ResponseRecorder {
	t.Helper()
	req, _ := http.NewRequest("POST", path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func registerBillingUser(t *testing.T, r http.Handler, username string) (string, string) {
	t.Helper()
	w := billingPost(t, r, "/api/v1/auth/register", `{"username":"`+username+`","password":"password123"}`, "")
	if w.Code != http.StatusCreated {
		t.Fatalf("注册 %s 应回 201，实际 %d：%s", username, w.Code, w.Body.String())
	}
	var resp struct {
		Token   string `json:"token"`
		Account struct {
			ID string `json:"id"`
		} `json:"account"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || resp.Token == "" || resp.Account.ID == "" {
		t.Fatalf("注册响应解析失败 err=%v body=%s", err, w.Body.String())
	}
	return resp.Account.ID, resp.Token
}

// billingFakeUpstream 回报固定 usage 的假上游（流式与非流式），统计调用次数。
type billingFakeUpstream struct {
	calls            atomic.Int32
	promptTokens     int
	completionTokens int
}

func (f *billingFakeUpstream) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls.Add(1)
		var probe struct {
			Stream bool `json:"stream"`
		}
		_ = json.NewDecoder(r.Body).Decode(&probe)
		content := "你好呀<emotion:JOY> <action:WAVE> <expr:SMILE>"
		if probe.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			writeSSE := func(v interface{}) {
				b, _ := json.Marshal(v)
				_, _ = w.Write([]byte("data: "))
				_, _ = w.Write(append(b, byte(10), byte(10)))
			}
			writeSSE(map[string]interface{}{"choices": []map[string]interface{}{{"delta": map[string]string{"content": content}}}})
			writeSSE(map[string]interface{}{"choices": []map[string]int{}, "usage": map[string]int{"prompt_tokens": f.promptTokens, "completion_tokens": f.completionTokens, "total_tokens": f.promptTokens + f.completionTokens}})
			_, _ = w.Write([]byte("data: [DONE]"))
			_, _ = w.Write([]byte{byte(10), byte(10)})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"choices": []map[string]interface{}{{"message": map[string]string{"content": content}}},
			"usage":   map[string]int{"prompt_tokens": f.promptTokens, "completion_tokens": f.completionTokens, "total_tokens": f.promptTokens + f.completionTokens},
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func configureBillingFakeLLM(t *testing.T, srvURL string) {
	t.Helper()
	llm.DefaultManager.Configure(llm.ProviderConfig{Provider: "openai", BaseURL: srvURL, APIKey: "test-key", Model: "fake-model"})
	t.Cleanup(func() { llm.DefaultManager.Configure(llm.ProviderConfig{Provider: "mock"}) })
}

// TestBillingGateHTTP 验证 HTTP 闸门全链路：未登录 401 → 登录后按真实 usage 扣 8 分（100→92）且响应头/字段一致 → 余额清零后 402 且不再调用上游。
func TestBillingGateHTTP(t *testing.T) {
	r := setupRawRouter()
	upstream := &billingFakeUpstream{promptTokens: 10000, completionTokens: 10000}
	configureBillingFakeLLM(t, upstream.server(t).URL)

	w := billingPost(t, r, "/api/v1/chat/interact", `{"user_id":"bill_http_user","message":"你好呀"}`, "")
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "login_required") {
		t.Fatalf("未登录 chat 应回 401 login_required，实际 %d：%s", w.Code, w.Body.String())
	}

	_, token := registerBillingUser(t, r, "billhttp1")
	w = billingPost(t, r, "/api/v1/chat/interact", `{"user_id":"bill_http_user","persona_id":"hoshino","message":"你好呀"}`, token)
	if w.Code != http.StatusOK {
		t.Fatalf("带 token 且有余额的 chat 应回 200，实际 %d：%s", w.Code, w.Body.String())
	}
	if got := w.Header().Get("X-Balance-Fen"); got != "92" {
		t.Errorf("X-Balance-Fen 应为结算后 92，实际 %q", got)
	}
	var resp model.ChatResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析聊天响应失败：%v", err)
	}
	if resp.BalanceFen != 92 {
		t.Errorf("响应 balance_fen 应为 92，实际 %d", resp.BalanceFen)
	}
	if upstream.calls.Load() != 1 {
		t.Fatalf("上游应被调用 1 次，实际 %d", upstream.calls.Load())
	}

	if _, err := billing.DefaultStore.SetBalance("billhttp1", 0); err != nil {
		t.Fatalf("设零余额失败：%v", err)
	}
	w = billingPost(t, r, "/api/v1/chat/interact", `{"user_id":"bill_http_user","persona_id":"hoshino","message":"你好呀"}`, token)
	if w.Code != http.StatusPaymentRequired || !strings.Contains(w.Body.String(), "insufficient_balance") {
		t.Fatalf("余额 0 应回 402 insufficient_balance，实际 %d：%s", w.Code, w.Body.String())
	}
	if upstream.calls.Load() != 1 {
		t.Fatalf("402 时不应再调用上游，实际次数 %d", upstream.calls.Load())
	}
}

// TestBillingWSGate 验证连麦闸门：无 token 关闭码 4401、余额 0 关闭码 4402、带 token 的流式轮次同样按 usage 结算。
func TestBillingWSGate(t *testing.T) {
	r := setupRawRouter()
	server := httptest.NewServer(r)
	defer server.Close()
	upstream := &billingFakeUpstream{promptTokens: 10000, completionTokens: 10000}
	configureBillingFakeLLM(t, upstream.server(t).URL)

	wsBase := "ws" + strings.TrimPrefix(server.URL, "http") + "/api/v1/ws/continuous"
	expectClose := func(name, url string, wantCode int) {
		t.Helper()
		conn, _, err := websocket.DefaultDialer.Dial(url, nil)
		if err != nil {
			t.Fatalf("%s 拨号失败：%v", name, err)
		}
		defer conn.Close()
		_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		_, _, err = conn.ReadMessage()
		var closeErr *websocket.CloseError
		if !errors.As(err, &closeErr) || closeErr.Code != wantCode {
			t.Fatalf("%s 应以关闭码 %d 关闭，实际 err=%v", name, wantCode, err)
		}
	}

	expectClose("无 token", wsBase+"?user_id=bill_ws_anon", 4401)

	_, zeroToken := registerBillingUser(t, r, "billwszero")
	if _, err := billing.DefaultStore.SetBalance("billwszero", 0); err != nil {
		t.Fatalf("设零余额失败：%v", err)
	}
	expectClose("余额 0", wsBase+"?user_id=bill_ws_zero&token="+zeroToken, 4402)

	_, token := registerBillingUser(t, r, "billwsfunded")
	conn, _, err := websocket.DefaultDialer.Dial(wsBase+"?user_id=bill_ws_user&token="+token, nil)
	if err != nil {
		t.Fatalf("带 token 拨号失败：%v", err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))

	var ready map[string]interface{}
	if err := conn.ReadJSON(&ready); err != nil {
		t.Fatalf("读 ready 帧失败：%v", err)
	}
	if ready["type"] != "ready" {
		t.Fatalf("首帧应为 ready，实际 %v", ready["type"])
	}
	if err := conn.WriteJSON(map[string]interface{}{"type": "text_message", "persona_id": "hoshino", "text": "你好呀"}); err != nil {
		t.Fatalf("发送 text_message 失败：%v", err)
	}
	for {
		var frame map[string]json.RawMessage
		if err := conn.ReadJSON(&frame); err != nil {
			t.Fatalf("读取帧失败：%v", err)
		}
		var typ string
		_ = json.Unmarshal(frame["type"], &typ)
		switch typ {
		case "thinking_start", "stream_chunk":
			continue
		case "response_complete":
			var balance float64
			_ = json.Unmarshal(frame["balance_fen"], &balance)
			if balance != 92 {
				t.Fatalf("WS 流式结算后余额应为 92，实际 %v", balance)
			}
			if upstream.calls.Load() != 1 {
				t.Fatalf("上游流式应被调用 1 次，实际 %d", upstream.calls.Load())
			}
			return
		default:
			t.Fatalf("unexpected frame type: %v", typ)
		}
	}
}
