package asr

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestProviderSelection(t *testing.T) {
	// 依据 createProvider：_whisper/groq/faster-whisper/openai 且无 key 且 BaseURL 非 localhost/127.0.0.1 时降级 mock，其余未知 Provider 走 mock（manager.go:46-56）。
	cases := []struct {
		name string
		cfg  Config
		want string
	}{
		{"空配置", Config{}, "heuristic-mock"},
		{"显式 mock", Config{Provider: "mock"}, "heuristic-mock"},
		{"whisper 无 key 远程地址", Config{Provider: "whisper", BaseURL: "https://api.openai.com/v1"}, "heuristic-mock"},
		{"whisper 无 key 空 BaseURL", Config{Provider: "whisper"}, "heuristic-mock"},
		{"whisper 有 key", Config{Provider: "whisper", APIKey: "sk-test", BaseURL: "https://api.openai.com/v1"}, "whisper"},
		{"whisper 无 key 但 127.0.0.1", Config{Provider: "whisper", BaseURL: "http://127.0.0.1:8000/v1"}, "whisper"},
		{"whisper 无 key 但 localhost", Config{Provider: "whisper", BaseURL: "http://localhost:8000/v1"}, "whisper"},
		{"groq 有 key", Config{Provider: "groq", APIKey: "k"}, "groq"},
		{"faster-whisper 有 key", Config{Provider: "faster-whisper", APIKey: "k"}, "faster-whisper"},
		{"openai 有 key", Config{Provider: "openai", APIKey: "k"}, "openai"},
		{"未知 Provider", Config{Provider: "unknown", APIKey: "k"}, "heuristic-mock"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := NewManager(tc.cfg)
			if got := m.provider.Name(); got != tc.want {
				t.Fatalf("期望 provider %q，实际 %q (cfg=%+v)", tc.want, got, tc.cfg)
			}
		})
	}
}

func TestManagerUpdateConfigSwitchesProvider(t *testing.T) {
	m := NewManager(Config{Provider: "mock"})
	if got := m.provider.Name(); got != "heuristic-mock" {
		t.Fatalf("初始期望 heuristic-mock，实际 %q", got)
	}
	m.UpdateConfig(Config{Provider: "whisper", APIKey: "k", BaseURL: "http://127.0.0.1:9000/v1"})
	if got := m.provider.Name(); got != "whisper" {
		t.Fatalf("UpdateConfig 后期望 whisper（manager.go:87-93），实际 %q", got)
	}
	m.UpdateConfig(Config{Provider: "mock"})
	if got := m.provider.Name(); got != "heuristic-mock" {
		t.Fatalf("切回 mock 期望 heuristic-mock，实际 %q", got)
	}
}

func TestManagerTranscribeSuccessViaWhisper(t *testing.T) {
	srv := newTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("{\"text\":\"manager hello\"}")) }))
	m := NewManager(Config{Provider: "whisper", APIKey: "k", BaseURL: srv.URL})
	text, err := m.Transcribe(context.Background(), []byte("audio"), "a.wav")
	if err != nil || text != "manager hello" {
		t.Fatalf("期望 (manager hello, nil)，实际 (%q, %v)", text, err)
	}
}

func TestManagerTranscribeFallbackOnError(t *testing.T) {
	// 依据 manager.go:75-82：provider 返回 error 且 ctx 未取消时回退 HeuristicMock，成功则返回 (fallbackText, nil)，不向上抛原 error。
	cases := []struct {
		name   string
		status int
		body   string
	}{
		{"500", http.StatusInternalServerError, "boom"},
		{"非法 JSON", http.StatusOK, "not-json"},
		{"error 字段", http.StatusOK, "{\"error\":{\"message\":\"bad\"}}"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			m := NewManager(Config{Provider: "whisper", APIKey: "k", BaseURL: srv.URL})
			text, err := m.Transcribe(context.Background(), []byte("audio"), "a.wav")
			if err != nil {
				t.Fatalf("回退 mock 期望 err=nil，实际 %v", err)
			}
			if strings.TrimSpace(text) == "" {
				t.Fatalf("回退 mock 期望非空文本，实际 %q", text)
			}
		})
	}
}

func TestManagerTranscribeTimeoutNoFallback(t *testing.T) {
	// 依据 manager.go:72-74：Transcribe 后若 ctx.Err()!=nil 直接返回 ctx.Err()，不走 mock 回退。
	srv := newTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(600 * time.Millisecond):
			_, _ = w.Write([]byte("{\"text\":\"late\"}"))
		}
	}))
	m := NewManager(Config{Provider: "whisper", APIKey: "k", BaseURL: srv.URL})
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	text, err := m.Transcribe(ctx, []byte("audio"), "a.wav")
	elapsed := time.Since(start)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("期望 DeadlineExceeded，实际 text=%q err=%v", text, err)
	}
	if text != "" {
		t.Fatalf("期望超时文本为空（不回退 mock），实际 %q", text)
	}
	if elapsed > 1500*time.Millisecond {
		t.Fatalf("期望及时返回 <1.5s，实际 %v", elapsed)
	}
}

func TestManagerTranscribeContextCancelledBeforeStart(t *testing.T) {
	rec := &recordedRequest{}
	srv := newTestServer(t, rec.handler(func(w http.ResponseWriter) { _, _ = w.Write([]byte("{\"text\":\"x\"}")) }))
	m := NewManager(Config{Provider: "whisper", APIKey: "k", BaseURL: srv.URL})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	text, err := m.Transcribe(ctx, []byte("audio"), "a.wav")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("期望 Canceled（manager.go:62-64 入口检查），实际 text=%q err=%v", text, err)
	}
	if snap := rec.snapshot(); snap.hits != 0 {
		t.Fatalf("ctx 已取消应不发请求，期望 0 次，实际 %d", snap.hits)
	}
}

func TestManagerTranscribeEmptyAudioReturnsError(t *testing.T) {
	// whisper 与 mock 对空音频都报错，回退也失败时返回原 error（manager.go:82）。
	srv := newTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("{\"text\":\"x\"}")) }))
	m := NewManager(Config{Provider: "whisper", APIKey: "k", BaseURL: srv.URL})
	text, err := m.Transcribe(context.Background(), nil, "a.wav")
	if err == nil || !strings.Contains(err.Error(), "audio data is empty") {
		t.Fatalf("期望 audio data is empty，实际 text=%q err=%v", text, err)
	}
	if text != "" {
		t.Fatalf("期望文本为空，实际 %q", text)
	}
}

func TestManagerTestConnection(t *testing.T) {
	t.Run("mock 模式", func(t *testing.T) {
		// manager.go:126-131：provider 为 mock 时返回 (heuristic, nil)。
		m := NewManager(Config{Provider: "mock"})
		mode, err := m.TestConnectionWithMode()
		if err != nil || mode != "heuristic" {
			t.Fatalf("期望 (heuristic, nil)，实际 (%q, %v)", mode, err)
		}
		if err := m.TestConnection(); err != nil {
			t.Fatalf("TestConnection 期望 nil，实际 %v", err)
		}
	})
	t.Run("whisper 200", func(t *testing.T) {
		// manager.go:133-141 成功分支返回 external。
		srv := newTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("{\"text\":\"ok\"}")) }))
		m := NewManager(Config{Provider: "whisper", APIKey: "k", BaseURL: srv.URL})
		mode, err := m.TestConnectionWithMode()
		if err != nil || mode != "external" {
			t.Fatalf("期望 (external, nil)，实际 (%q, %v)", mode, err)
		}
		if err := m.TestConnection(); err != nil {
			t.Fatalf("TestConnection 期望 nil，实际 %v", err)
		}
	})
	t.Run("whisper 500 回退", func(t *testing.T) {
		// manager.go:133-138：外部失败但 mock 成功时返回 (heuristic-fallback, nil)，故 TestConnection() 也为 nil。
		// 遗留：只看 TestConnection 的 error 无法区分上游是否可用，必须用 WithMode。
		srv := newTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("boom"))
		}))
		m := NewManager(Config{Provider: "whisper", APIKey: "k", BaseURL: srv.URL})
		mode, err := m.TestConnectionWithMode()
		if err != nil || mode != "heuristic-fallback" {
			t.Fatalf("期望 (heuristic-fallback, nil)，实际 (%q, %v)", mode, err)
		}
		if err := m.TestConnection(); err != nil {
			t.Fatalf("TestConnection 期望 nil（回退掩盖上游错误），实际 %v", err)
		}
	})
}

func TestManagerGetConfigMasksAPIKey(t *testing.T) {
	// manager.go:95-107：长 key 保留首4尾4，短 key 全遮。
	m := NewManager(Config{Provider: "whisper", APIKey: "1234567890abcdef", BaseURL: "http://127.0.0.1/v1"})
	if got := m.GetConfig().APIKey; got != "1234....cdef" {
		t.Fatalf("期望 1234....cdef，实际 %q", got)
	}
	m2 := NewManager(Config{Provider: "whisper", APIKey: "abc", BaseURL: "http://127.0.0.1/v1"})
	if got := m2.GetConfig().APIKey; got != "****" {
		t.Fatalf("短 key 期望 ****，实际 %q", got)
	}
}
