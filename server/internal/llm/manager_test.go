package llm

import (
	"context"
	"io"
	"net/http"
	"testing"
)

func TestManagerProviderSelection(t *testing.T) {
	// 本地 httptest 地址仅用于断言规范化后的 baseURL，建 client 本身不发请求。
	srv, captured := startCapturedServer(t, func(w http.ResponseWriter, r *http.Request) {
		writeChatCompletion(w, "ok")
	})
	tests := []struct {
		name          string
		cfg           ProviderConfig
		wantHeuristic bool
		wantBaseURL   string
		wantAPIKey    string
		wantModel     string
	}{
		{
			name:          "空 provider 无 key 回退启发式",
			cfg:           ProviderConfig{},
			wantHeuristic: true,
		},
		{
			name:          "空 provider 有 key 仍回退",
			cfg:           ProviderConfig{BaseURL: "https://api.example.com/v1", APIKey: "sk-test", Model: "m"},
			wantHeuristic: true,
		},
		{
			name:          "mock provider 回退",
			cfg:           ProviderConfig{Provider: "mock", BaseURL: srv.URL, APIKey: "sk-test", Model: "m"},
			wantHeuristic: true,
		},
		{
			name:          "builtin provider 回退",
			cfg:           ProviderConfig{Provider: "builtin", BaseURL: srv.URL, APIKey: "sk-test", Model: "m"},
			wantHeuristic: true,
		},
		{
			name:          "heuristic provider 回退",
			cfg:           ProviderConfig{Provider: "heuristic", BaseURL: srv.URL, APIKey: "sk-test", Model: "m"},
			wantHeuristic: true,
		},
		{
			name:          "openai 无 key 且非 ollama 回退",
			cfg:           ProviderConfig{Provider: "openai", BaseURL: "https://api.example.com/v1", Model: "m"},
			wantHeuristic: true,
		},
		{
			name:          "openai 空白 key 回退",
			cfg:           ProviderConfig{Provider: "openai", BaseURL: "https://api.example.com/v1", APIKey: "   ", Model: "m"},
			wantHeuristic: true,
		},
		{
			name:          "openai 有 key 远程 URL",
			cfg:           ProviderConfig{Provider: "openai", BaseURL: "https://api.example.com/v1", APIKey: " sk-test ", Model: "gpt-test"},
			wantHeuristic: false,
			wantBaseURL:   "https://api.example.com/v1",
			wantAPIKey:    "sk-test",
			wantModel:     "gpt-test",
		},
		{
			name:          "openai 有 key 本地 URL 补 /v1",
			cfg:           ProviderConfig{Provider: "openai", BaseURL: srv.URL, APIKey: "sk-test", Model: "local-model"},
			wantHeuristic: false,
			wantBaseURL:   srv.URL + "/v1",
			wantAPIKey:    "sk-test",
			wantModel:     "local-model",
		},
		{
			name:          "openai 有 key 空 base_url 默认 OpenAI 地址",
			cfg:           ProviderConfig{Provider: "openai", APIKey: "sk-test", Model: "m"},
			wantHeuristic: false,
			wantBaseURL:   "https://api.openai.com/v1",
			wantAPIKey:    "sk-test",
			wantModel:     "m",
		},
		{
			name:          "ollama 无 key 例外建 client",
			cfg:           ProviderConfig{Provider: "ollama", BaseURL: "http://localhost:11434", Model: "llama-test"},
			wantHeuristic: false,
			wantBaseURL:   "http://localhost:11434/v1",
			wantAPIKey:    "",
			wantModel:     "llama-test",
		},
		{
			name:          "provider 大小写与空格不敏感",
			cfg:           ProviderConfig{Provider: " OpenAI ", BaseURL: "https://api.example.com/v1", APIKey: "sk-test", Model: "m"},
			wantHeuristic: false,
			wantBaseURL:   "https://api.example.com/v1",
			wantAPIKey:    "sk-test",
			wantModel:     "m",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mgr := &Manager{}
			mgr.Configure(tc.cfg)
			if got := mgr.IsHeuristicMode(); got != tc.wantHeuristic {
				t.Fatalf("IsHeuristicMode(): 期望 %v，实际 %v（cfg=%+v）", tc.wantHeuristic, got, tc.cfg)
			}
			client := mgr.GetClient()
			if tc.wantHeuristic {
				if client != nil {
					t.Fatalf("GetClient(): 期望 nil（启发式模式），实际 %T", client)
				}
				return
			}
			oc, ok := client.(*OpenAICompatibleClient)
			if !ok {
				t.Fatalf("GetClient(): 期望 *OpenAICompatibleClient，实际 %T", client)
			}
			if oc.baseURL != tc.wantBaseURL {
				t.Fatalf("client.baseURL: 期望 %q，实际 %q", tc.wantBaseURL, oc.baseURL)
			}
			if oc.apiKey != tc.wantAPIKey {
				t.Fatalf("client.apiKey: 期望 %q，实际 %q", tc.wantAPIKey, oc.apiKey)
			}
			if oc.model != tc.wantModel {
				t.Fatalf("client.model: 期望 %q，实际 %q", tc.wantModel, oc.model)
			}
		})
	}
	if got := captured.recordCount(); got != 0 {
		t.Fatalf("仅选择 provider 不应发请求: 期望捕获 0 次，实际 %d 次", got)
	}
}

func TestManagerTestConnectionHeuristicReturnsNil(t *testing.T) {
	// 遗留：Manager.TestConnection 在 createClient 返回 nil 时直接 return nil（manager.go），
	// 因此无 key / mock / 空 provider 等启发式配置下「测试连接」恒成功，无法反映真实失败。
	// 本测试按现状锁定行为；业务代码不在本次改动范围，问题记入 PR 遗留。
	mgr := &Manager{}
	cases := []ProviderConfig{
		{},
		{Provider: "mock"},
		{Provider: "openai", BaseURL: "https://api.example.com/v1", Model: "m"},
	}
	for _, cfg := range cases {
		if err := mgr.TestConnection(context.Background(), cfg); err != nil {
			t.Fatalf("TestConnection(%+v): 期望 nil（现状：启发式直接放行），实际 %v", cfg, err)
		}
	}
}

func TestManagerTestConnectionRemote(t *testing.T) {
	t.Run("200 成功", func(t *testing.T) {
		srv, captured := startCapturedServer(t, func(w http.ResponseWriter, r *http.Request) {
			writeChatCompletion(w, "ok")
		})
		mgr := &Manager{}
		cfg := ProviderConfig{Provider: "openai", BaseURL: srv.URL, APIKey: "test-key", Model: "test-model"}
		if err := mgr.TestConnection(context.Background(), cfg); err != nil {
			t.Fatalf("TestConnection 200: 期望 nil，实际 %v", err)
		}
		req := captured.decode(t)
		if req.Model != "test-model" {
			t.Fatalf("TestConnection 请求 model: 期望 test-model，实际 %q", req.Model)
		}
		if req.MaxTokens != 5 {
			t.Fatalf("TestConnection 请求 max_tokens: 期望 5，实际 %d", req.MaxTokens)
		}
		if len(req.Messages) != 1 || decodeTextContent(t, req.Messages[0].Content) != "ping" {
			t.Fatalf("TestConnection 请求 messages: 期望单条 ping，实际 %+v", req.Messages)
		}
	})

	t.Run("500 失败", func(t *testing.T) {
		srv, _ := startCapturedServer(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{"error":{"message":"boom"}}`)
		})
		mgr := &Manager{}
		cfg := ProviderConfig{Provider: "openai", BaseURL: srv.URL, APIKey: "test-key", Model: "test-model"}
		err := mgr.TestConnection(context.Background(), cfg)
		mustErrContains(t, err, "code=500", "boom")
	})
}

func TestManagerGetConfigMasksAPIKey(t *testing.T) {
	mgr := &Manager{}
	mgr.Configure(ProviderConfig{Provider: "openai", BaseURL: "https://api.example.com/v1", APIKey: "1234567890abcdef", Model: "m"})
	if got, want := mgr.GetConfig().APIKey, "1234....cdef"; got != want {
		t.Fatalf("GetConfig 脱敏: 期望 %q，实际 %q", want, got)
	}
	// 脱敏只作用于返回副本，client 内部仍持完整 key。
	oc, ok := mgr.GetClient().(*OpenAICompatibleClient)
	if !ok {
		t.Fatalf("GetClient(): 期望 *OpenAICompatibleClient，实际 %T", mgr.GetClient())
	}
	if oc.apiKey != "1234567890abcdef" {
		t.Fatalf("client 内部 apiKey 不应被脱敏污染: 实际 %q", oc.apiKey)
	}

	mgr.Configure(ProviderConfig{Provider: "openai", BaseURL: "https://api.example.com/v1", APIKey: "short", Model: "m"})
	if got, want := mgr.GetConfig().APIKey, "short"; got != want {
		t.Fatalf("GetConfig 短 key 不脱敏: 期望 %q，实际 %q", want, got)
	}
}
