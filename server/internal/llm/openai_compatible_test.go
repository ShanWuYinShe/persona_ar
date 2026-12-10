package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// capturedRequest 记录 httptest handler 收到的请求，供断言请求体/头。
type capturedRequest struct {
	mu            sync.Mutex
	count         int
	method        string
	path          string
	contentType   string
	accept        string
	authorization string
	body          []byte
}

func startCapturedServer(t *testing.T, respond http.HandlerFunc) (*httptest.Server, *capturedRequest) {
	t.Helper()
	captured := &capturedRequest{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		captured.mu.Lock()
		captured.count++
		captured.method = r.Method
		captured.path = r.URL.Path
		captured.contentType = r.Header.Get("Content-Type")
		captured.accept = r.Header.Get("Accept")
		captured.authorization = r.Header.Get("Authorization")
		captured.body = append([]byte(nil), body...)
		captured.mu.Unlock()
		respond(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, captured
}

func (c *capturedRequest) recordCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.count
}

func (c *capturedRequest) requestMeta() (method, path, contentType, accept, authorization string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.method, c.path, c.contentType, c.accept, c.authorization
}

type decodedChatRequest struct {
	Model    string `json:"model"`
	Messages []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"messages"`
	Temperature float64 `json:"temperature"`
	MaxTokens   int     `json:"max_tokens"`
	Stream      bool    `json:"stream"`
}

func (c *capturedRequest) decode(t *testing.T) decodedChatRequest {
	t.Helper()
	c.mu.Lock()
	body := append([]byte(nil), c.body...)
	count := c.count
	c.mu.Unlock()
	if count != 1 {
		t.Fatalf("捕获请求数: 期望 1，实际 %d", count)
	}
	var req decodedChatRequest
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatalf("请求体不是合法 JSON: %v（body=%s）", err, body)
	}
	return req
}

func decodeTextContent(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("期望消息 content 为字符串，实际为 %s: %v", raw, err)
	}
	return s
}

func writeChatCompletion(w http.ResponseWriter, content string) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"choices": []map[string]interface{}{
			{"message": map[string]string{"content": content}},
		},
	})
}

func mustErrContains(t *testing.T, err error, wants ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回 error（包含 %q），实际为 nil", wants)
	}
	for _, want := range wants {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error 内容: 期望包含 %q，实际 %q", want, err.Error())
		}
	}
}

func sseLine(content string) string {
	payload, _ := json.Marshal(map[string]interface{}{
		"choices": []map[string]interface{}{
			{"delta": map[string]string{"content": content}},
		},
	})
	return "data: " + string(payload) + "\n"
}

func TestOpenAICompleteSuccess(t *testing.T) {
	srv, captured := startCapturedServer(t, func(w http.ResponseWriter, r *http.Request) {
		writeChatCompletion(w, "  你好，世界  ")
	})
	// srv.URL 无路径，NormalizeOpenAIBaseURL 会补 /v1，故期望路径为 /v1/chat/completions。
	client := NewOpenAICompatibleClient(srv.URL, "test-api-key", "test-model")
	messages := []Message{
		{Role: RoleSystem, Content: "你是助手"},
		{Role: RoleUser, Content: "你好"},
	}
	got, err := client.Complete(context.Background(), messages, &ChatOptions{Temperature: 0.3, MaxTokens: 42})
	if err != nil {
		t.Fatalf("Complete: 期望无 error，实际 %v", err)
	}
	if want := "你好，世界"; got != want {
		t.Fatalf("Complete 返回值: 期望 %q（实现会 TrimSpace），实际 %q", want, got)
	}

	method, path, contentType, _, authorization := captured.requestMeta()
	if method != http.MethodPost {
		t.Fatalf("请求方法: 期望 POST，实际 %q", method)
	}
	if want := "/v1/chat/completions"; path != want {
		t.Fatalf("请求路径: 期望 %q，实际 %q", want, path)
	}
	if contentType != "application/json" {
		t.Fatalf("Content-Type: 期望 application/json，实际 %q", contentType)
	}
	if want := "Bearer test-api-key"; authorization != want {
		t.Fatalf("Authorization: 期望 %q，实际 %q", want, authorization)
	}

	req := captured.decode(t)
	if req.Model != "test-model" {
		t.Fatalf("请求体 model: 期望 %q，实际 %q", "test-model", req.Model)
	}
	if req.Stream {
		t.Fatalf("请求体 stream: Complete 期望 false，实际 true")
	}
	if req.Temperature != 0.3 {
		t.Fatalf("请求体 temperature: 期望 0.3，实际 %v", req.Temperature)
	}
	if req.MaxTokens != 42 {
		t.Fatalf("请求体 max_tokens: 期望 42，实际 %d", req.MaxTokens)
	}
	if len(req.Messages) != 2 {
		t.Fatalf("请求体 messages 长度: 期望 2，实际 %d", len(req.Messages))
	}
	if req.Messages[0].Role != "system" || decodeTextContent(t, req.Messages[0].Content) != "你是助手" {
		t.Fatalf("请求体 messages[0]: 期望 system/你是助手，实际 %s/%s", req.Messages[0].Role, req.Messages[0].Content)
	}
	if req.Messages[1].Role != "user" || decodeTextContent(t, req.Messages[1].Content) != "你好" {
		t.Fatalf("请求体 messages[1]: 期望 user/你好，实际 %s/%s", req.Messages[1].Role, req.Messages[1].Content)
	}
}

func TestOpenAICompleteDefaultsWhenOptionsNil(t *testing.T) {
	srv, captured := startCapturedServer(t, func(w http.ResponseWriter, r *http.Request) {
		writeChatCompletion(w, "ok")
	})
	client := NewOpenAICompatibleClient(srv.URL+"/v1", "", "m")
	if _, err := client.Complete(context.Background(), []Message{{Role: RoleUser, Content: "hi"}}, nil); err != nil {
		t.Fatalf("Complete(opts=nil): 期望无 error，实际 %v", err)
	}
	req := captured.decode(t)
	if req.Temperature != 0.7 {
		t.Fatalf("默认 temperature: 期望 0.7，实际 %v", req.Temperature)
	}
	if req.MaxTokens != 300 {
		t.Fatalf("默认 max_tokens: 期望 300，实际 %d", req.MaxTokens)
	}
	// apiKey 为空时实现不设置 Authorization 头。
	if _, _, _, _, authorization := captured.requestMeta(); authorization != "" {
		t.Fatalf("空 apiKey 的 Authorization: 期望为空，实际 %q", authorization)
	}
}

func TestOpenAICompleteErrors(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		wants  []string
	}{
		{
			name:   "非 200 带 error JSON",
			status: http.StatusInternalServerError,
			body:   `{"error":{"message":"boom"}}`,
			wants:  []string{"code=500", "boom"},
		},
		{
			name:   "200 非法 JSON",
			status: http.StatusOK,
			body:   `this is not json`,
			wants:  []string{"decode response failed"},
		},
		{
			// 实现不解析顶层 error 字段：200+{"error":...} 会落入空 choices 分支。
			name:   "200 error 对象被当作空 choices",
			status: http.StatusOK,
			body:   `{"error":{"message":"quota exceeded"}}`,
			wants:  []string{"empty choices"},
		},
		{
			name:   "200 空 choices",
			status: http.StatusOK,
			body:   `{"choices":[]}`,
			wants:  []string{"empty choices"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := startCapturedServer(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			})
			client := NewOpenAICompatibleClient(srv.URL, "test-api-key", "test-model")
			got, err := client.Complete(context.Background(), []Message{{Role: RoleUser, Content: "hi"}}, nil)
			if got != "" {
				t.Fatalf("Complete 出错时返回值: 期望空字符串，实际 %q", got)
			}
			mustErrContains(t, err, tc.wants...)
		})
	}
}

func TestOpenAIStreamSuccess(t *testing.T) {
	srv, captured := startCapturedServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, ": ping\n")
		_, _ = io.WriteString(w, sseLine("你"))
		_, _ = io.WriteString(w, sseLine("")) // 空 delta 内容被实现跳过
		_, _ = io.WriteString(w, sseLine("好"))
		_, _ = io.WriteString(w, sseLine("世界"))
		_, _ = io.WriteString(w, "data: [DONE]\n")
	})
	client := NewOpenAICompatibleClient(srv.URL, "test-api-key", "test-model")
	var chunks []string
	err := client.Stream(context.Background(), []Message{{Role: RoleUser, Content: "hi"}}, &ChatOptions{Temperature: 0.2, MaxTokens: 10}, func(chunk string) error {
		chunks = append(chunks, chunk)
		return nil
	})
	if err != nil {
		t.Fatalf("Stream: 期望无 error，实际 %v", err)
	}
	if got := strings.Join(chunks, ""); got != "你好世界" {
		t.Fatalf("Stream 拼接内容: 期望 %q，实际 %q（chunks=%q）", "你好世界", got, chunks)
	}
	if len(chunks) != 3 || chunks[0] != "你" || chunks[1] != "好" || chunks[2] != "世界" {
		t.Fatalf("Stream 分片顺序: 期望 [你 好 世界]，实际 %q", chunks)
	}

	req := captured.decode(t)
	if !req.Stream {
		t.Fatalf("请求体 stream: Stream 期望 true，实际 false")
	}
	if req.Model != "test-model" || req.Temperature != 0.2 || req.MaxTokens != 10 {
		t.Fatalf("请求体字段: 期望 model=test-model temperature=0.2 max_tokens=10，实际 model=%q temperature=%v max_tokens=%d", req.Model, req.Temperature, req.MaxTokens)
	}
	if _, _, _, accept, _ := captured.requestMeta(); accept != "text/event-stream" {
		t.Fatalf("Accept: 期望 text/event-stream，实际 %q", accept)
	}
}

func TestOpenAIStreamSkipsInvalidChunks(t *testing.T) {
	srv, _ := startCapturedServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {invalid json}\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[]}\n")
		_, _ = io.WriteString(w, "garbage line\n")
		_, _ = io.WriteString(w, sseLine("有效"))
		_, _ = io.WriteString(w, "data: [DONE]\n")
	})
	client := NewOpenAICompatibleClient(srv.URL, "test-api-key", "test-model")
	var chunks []string
	err := client.Stream(context.Background(), []Message{{Role: RoleUser, Content: "hi"}}, nil, func(chunk string) error {
		chunks = append(chunks, chunk)
		return nil
	})
	// 实现对非法 chunk 静默跳过（Unmarshal 失败不返回 error），最终仍正常结束。
	if err != nil {
		t.Fatalf("Stream 非法分片: 期望无 error，实际 %v", err)
	}
	if len(chunks) != 1 || chunks[0] != "有效" {
		t.Fatalf("Stream 非法分片过滤: 期望仅 [有效]，实际 %q", chunks)
	}
}

func TestOpenAIStreamEOFWithoutDone(t *testing.T) {
	srv, _ := startCapturedServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, sseLine("截断"))
		// 不发 [DONE] 直接返回（连接关闭），实现以 EOF break 并 return nil。
	})
	client := NewOpenAICompatibleClient(srv.URL, "test-api-key", "test-model")
	var chunks []string
	err := client.Stream(context.Background(), []Message{{Role: RoleUser, Content: "hi"}}, nil, func(chunk string) error {
		chunks = append(chunks, chunk)
		return nil
	})
	if err != nil {
		t.Fatalf("Stream 无 [DONE] EOF: 期望无 error，实际 %v", err)
	}
	if len(chunks) != 1 || chunks[0] != "截断" {
		t.Fatalf("Stream EOF 内容: 期望 [截断]，实际 %q", chunks)
	}
}

func TestOpenAIStreamOnChunkError(t *testing.T) {
	srv, _ := startCapturedServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, sseLine("一"))
		_, _ = io.WriteString(w, sseLine("二"))
		_, _ = io.WriteString(w, "data: [DONE]\n")
	})
	client := NewOpenAICompatibleClient(srv.URL, "test-api-key", "test-model")
	sentinel := errors.New("stop-consuming")
	calls := 0
	err := client.Stream(context.Background(), []Message{{Role: RoleUser, Content: "hi"}}, nil, func(chunk string) error {
		calls++
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("Stream onChunk 出错: 期望返回哨兵 error，实际 %v", err)
	}
	if calls != 1 {
		t.Fatalf("Stream onChunk 调用次数: 期望 1 次（首个分片即停），实际 %d", calls)
	}
}

func TestOpenAIStreamHTTPError(t *testing.T) {
	srv, _ := startCapturedServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":{"message":"boom"}}`)
	})
	client := NewOpenAICompatibleClient(srv.URL, "test-api-key", "test-model")
	chunks := 0
	err := client.Stream(context.Background(), []Message{{Role: RoleUser, Content: "hi"}}, nil, func(chunk string) error {
		chunks++
		return nil
	})
	mustErrContains(t, err, "code=500", "boom")
	if chunks != 0 {
		t.Fatalf("Stream 非 200 时 onChunk 次数: 期望 0，实际 %d", chunks)
	}
}

func hangUntilDisconnect(w http.ResponseWriter, r *http.Request) {
	select {
	case <-time.After(5 * time.Second):
		writeChatCompletion(w, "too late")
	case <-r.Context().Done():
	}
}

func TestOpenAICompleteTimeout(t *testing.T) {
	srv, _ := startCapturedServer(t, hangUntilDisconnect)
	client := NewOpenAICompatibleClient(srv.URL, "test-api-key", "test-model")
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	got, err := client.Complete(ctx, []Message{{Role: RoleUser, Content: "hi"}}, nil)
	elapsed := time.Since(start)
	if got != "" {
		t.Fatalf("Complete 超时返回值: 期望空字符串，实际 %q", got)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Complete 超时 error: 期望链包含 context.DeadlineExceeded，实际 %v", err)
	}
	if elapsed >= 2*time.Second {
		t.Fatalf("Complete 超时耗时: 期望 <2s（ctx 100ms 生效），实际 %v", elapsed)
	}
}

func TestOpenAIStreamTimeoutBeforeHeaders(t *testing.T) {
	srv, _ := startCapturedServer(t, hangUntilDisconnect)
	client := NewOpenAICompatibleClient(srv.URL, "test-api-key", "test-model")
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	chunks := 0
	start := time.Now()
	err := client.Stream(ctx, []Message{{Role: RoleUser, Content: "hi"}}, nil, func(chunk string) error {
		chunks++
		return nil
	})
	elapsed := time.Since(start)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Stream 超时 error: 期望链包含 context.DeadlineExceeded，实际 %v", err)
	}
	if chunks != 0 {
		t.Fatalf("Stream 超时 onChunk 次数: 期望 0，实际 %d", chunks)
	}
	if elapsed >= 2*time.Second {
		t.Fatalf("Stream 超时耗时: 期望 <2s（ctx 100ms 生效），实际 %v", elapsed)
	}
}

func TestOpenAIStreamTimeoutMidStream(t *testing.T) {
	srv, _ := startCapturedServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, ok := w.(http.Flusher)
		if !ok {
			return
		}
		_, _ = io.WriteString(w, sseLine("首"))
		flusher.Flush()
		select {
		case <-time.After(5 * time.Second):
		case <-r.Context().Done():
		}
	})
	client := NewOpenAICompatibleClient(srv.URL, "test-api-key", "test-model")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	var chunks []string
	start := time.Now()
	err := client.Stream(ctx, []Message{{Role: RoleUser, Content: "hi"}}, nil, func(chunk string) error {
		chunks = append(chunks, chunk)
		return nil
	})
	elapsed := time.Since(start)
	if err == nil {
		t.Fatalf("Stream 中途超时: 期望返回 error，实际 nil（chunks=%q）", chunks)
	}
	if len(chunks) != 1 || chunks[0] != "首" {
		t.Fatalf("Stream 中途超时已收分片: 期望 [首]，实际 %q", chunks)
	}
	if elapsed >= 2*time.Second {
		t.Fatalf("Stream 中途超时耗时: 期望 <2s，实际 %v（err=%v）", elapsed, err)
	}
}

func TestFormatMessagesForOpenAI(t *testing.T) {
	got := formatMessagesForOpenAI([]Message{
		{Role: RoleUser, Content: "看图"},
		{Role: RoleUser, Content: "图里是？", ImageURL: "data:image/png;base64,AAA"},
	})
	if len(got) != 2 {
		t.Fatalf("formatMessages 长度: 期望 2，实际 %d", len(got))
	}
	if got[0]["role"] != "user" || got[0]["content"] != "看图" {
		t.Fatalf("无图消息: 期望 role=user content=看图，实际 %v", got[0])
	}
	parts, ok := got[1]["content"].([]map[string]interface{})
	if !ok || len(parts) != 2 {
		t.Fatalf("带图消息 content: 期望 2 段数组，实际 %T %v", got[1]["content"], got[1]["content"])
	}
	if parts[0]["type"] != "text" || parts[0]["text"] != "图里是？" {
		t.Fatalf("带图消息第 1 段: 期望 text/图里是？，实际 %v", parts[0])
	}
	imageURL, ok := parts[1]["image_url"].(map[string]string)
	if parts[1]["type"] != "image_url" || !ok || imageURL["url"] != "data:image/png;base64,AAA" {
		t.Fatalf("带图消息第 2 段: 期望 image_url 且 url 匹配，实际 %v", parts[1])
	}
}

func TestNormalizeOpenAIBaseURL(t *testing.T) {
	tests := []struct{ raw, want string }{
		{"", "https://api.openai.com/v1"},
		{"https://api.deepseek.com", "https://api.deepseek.com/v1"},
		{"https://api.deepseek.com/", "https://api.deepseek.com/v1"},
		{"https://api.openai.com/v1", "https://api.openai.com/v1"},
		{"https://api.openai.com/v1/", "https://api.openai.com/v1"},
		{"https://ark.cn-beijing.volces.com/api/paas/v4", "https://ark.cn-beijing.volces.com/api/paas/v4"},
		{"http://localhost:11434", "http://localhost:11434/v1"},
		{"http://127.0.0.1:8080/v1beta/openai", "http://127.0.0.1:8080/v1beta/openai"},
	}
	for _, tc := range tests {
		if got := NormalizeOpenAIBaseURL(tc.raw); got != tc.want {
			t.Fatalf("NormalizeOpenAIBaseURL(%q): 期望 %q，实际 %q", tc.raw, tc.want, got)
		}
	}
}
