package persona

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
	"github.com/ShanWuYinShe/persona_ar/server/internal/llm"
)

// fakeLLMUpstream 统计外部调用次数并回报固定 usage，供预授权/结算断言。
type fakeLLMUpstream struct {
	calls            atomic.Int32
	promptTokens     int
	completionTokens int
}

func (f *fakeLLMUpstream) server(t *testing.T) *httptest.Server {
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

// setupBillingEngineTest 安装临时 billing 存储、假上游 LLM 与既有假 TTS 引擎，返回引擎、存储、账号与上游计数器。
func setupBillingEngineTest(t *testing.T, promptTokens, completionTokens int) (*Engine, *billing.Store, *billing.Account, *fakeLLMUpstream) {
	t.Helper()
	oldStore := billing.DefaultStore
	newStore := billing.NewStore(filepath.Join(t.TempDir(), "billing"), "persona-test-secret", 100)
	billing.DefaultStore = newStore
	t.Cleanup(func() { billing.DefaultStore = oldStore })
	oldIn, oldOut := config.Settings.LLMPriceInputFenPer1K, config.Settings.LLMPriceOutputFenPer1K
	config.Settings.LLMPriceInputFenPer1K, config.Settings.LLMPriceOutputFenPer1K = 0.2, 0.6
	t.Cleanup(func() {
		config.Settings.LLMPriceInputFenPer1K, config.Settings.LLMPriceOutputFenPer1K = oldIn, oldOut
		llm.DefaultManager.Configure(llm.ProviderConfig{Provider: "mock"})
	})
	upstream := &fakeLLMUpstream{promptTokens: promptTokens, completionTokens: completionTokens}
	srv := upstream.server(t)
	llm.DefaultManager.Configure(llm.ProviderConfig{Provider: "openai", BaseURL: srv.URL, APIKey: "test-key", Model: "fake-model"})
	eng, _ := newVoiceCaptureEngine(t)
	acc, _, err := billing.DefaultStore.Register("billuser", "password123")
	if err != nil {
		t.Fatalf("注册计费账号失败：%v", err)
	}
	return eng, newStore, acc, upstream
}

// TestChatBillingSettleSuccess 验证成功调用按真实 usage 结算：10000/10000 输入输出共扣 8 分并写流水。
func TestChatBillingSettleSuccess(t *testing.T) {
	eng, store, acc, upstream := setupBillingEngineTest(t, 10000, 10000)
	ctx := billing.WithAccountID(context.Background(), acc.ID)
	resp, err := eng.ChatWithPersonaVoice(ctx, "bill_user", "hoshino", "你好呀", "", "", "", "")
	if err != nil {
		t.Fatalf("带账号聊天失败：%v", err)
	}
	if upstream.calls.Load() != 1 {
		t.Fatalf("上游应被调用 1 次，实际 %d", upstream.calls.Load())
	}
	if resp.BalanceFen != 92 {
		t.Errorf("结算后余额应为 92，实际 %d", resp.BalanceFen)
	}
	var charge *billing.LedgerEntry
	for i, e := range store.LedgerByUsername("billuser", 100) {
		if e.Type == billing.LedgerLLMCharge {
			charge = &store.LedgerByUsername("billuser", 100)[i]
		}
	}
	if charge == nil {
		t.Fatalf("应有一条 llm_charge 流水")
	}
	if charge.CostFen != 8 || charge.BalanceAfter != 92 || charge.PromptTokens != 10000 || charge.CompletionTokens != 10000 || charge.Model != "fake-model" || charge.RequestID == "" {
		t.Errorf("流水不符：%+v", *charge)
	}
}

// TestChatBillingInsufficientPreauthNoCall 验证余额 0 时预授权直接拒绝且不发起 LLM 调用。
func TestChatBillingInsufficientPreauthNoCall(t *testing.T) {
	eng, store, acc, upstream := setupBillingEngineTest(t, 10000, 10000)
	if _, err := store.SetBalance("billuser", 0); err != nil {
		t.Fatalf("设零余额失败：%v", err)
	}
	ctx := billing.WithAccountID(context.Background(), acc.ID)
	_, err := eng.ChatWithPersonaVoice(ctx, "bill_user", "hoshino", "你好呀", "", "", "", "")
	var insufficient *InsufficientBalanceError
	if !errors.As(err, &insufficient) {
		t.Fatalf("余额 0 应回 InsufficientBalanceError，实际 err=%v", err)
	}
	if insufficient.BalanceFen != 0 {
		t.Errorf("错误应携带余额 0，实际 %d", insufficient.BalanceFen)
	}
	if upstream.calls.Load() != 0 {
		t.Fatalf("预授权失败时不应发起 LLM 调用，实际上游次数 %d", upstream.calls.Load())
	}
}

// TestChatBillingHeuristicNoCharge 验证启发式兜底不扣费且响应带当前余额。
func TestChatBillingHeuristicNoCharge(t *testing.T) {
	eng, store, acc, upstream := setupBillingEngineTest(t, 10000, 10000)
	llm.DefaultManager.Configure(llm.ProviderConfig{Provider: "mock"})
	ctx := billing.WithAccountID(context.Background(), acc.ID)
	resp, err := eng.ChatWithPersonaVoice(ctx, "bill_user", "hoshino", "你好呀", "", "", "", "")
	if err != nil {
		t.Fatalf("启发式聊天失败：%v", err)
	}
	if upstream.calls.Load() != 0 {
		t.Fatalf("启发式模式不应调用上游，实际 %d 次", upstream.calls.Load())
	}
	if resp.BalanceFen != 100 {
		t.Errorf("启发式不扣费，余额应仍为 100，实际 %d", resp.BalanceFen)
	}
	for _, e := range store.LedgerByUsername("billuser", 100) {
		if e.Type == billing.LedgerLLMCharge {
			t.Fatalf("启发式不应产生 llm_charge 流水：%+v", e)
		}
	}
}
