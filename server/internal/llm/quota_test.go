package llm

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
)

type recordingQuotaBackend struct {
	allowed bool
	err     error
	gotCtx  context.Context
	userID  string
}

func (b *recordingQuotaBackend) AcquireDaily(
	ctx context.Context,
	userID string,
	_, _ int,
) (bool, error) {
	b.gotCtx = ctx
	b.userID = userID
	return b.allowed, b.err
}

// TestDailyCallQuotaLimitAndReset 验证两级配额：单用户上限、全局上限（随机 user_id 也绕不过）、跨日重置。
func TestDailyCallQuotaLimitAndReset(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	q := &dailyCallQuota{counts: make(map[string]*quotaEntry), global: &quotaEntry{}, now: func() time.Time { return now }}

	// 单用户上限 2（全局放宽到 1000）。
	if !q.tryAcquire("u1", 2, 1000) || !q.tryAcquire("u1", 2, 1000) {
		t.Fatalf("上限内应放行")
	}
	if q.tryAcquire("u1", 2, 1000) {
		t.Fatalf("单用户达到上限后应拒绝")
	}
	if !q.tryAcquire("u2", 2, 1000) {
		t.Fatalf("其他用户不应受 u1 单用户配额影响")
	}

	// 全局上限 3：u1 已用 2 次、u2 用 1 次正好耗尽全局，其余新 user_id 同样被拒绝。
	if q.tryAcquire("u3", 100, 3) {
		t.Fatalf("全局配额耗尽后，任何新 user_id 都应被拒绝")
	}
	// 全局超限当日只 warn 一次：第二次拒绝 logged 标记已为 true，不重复计数也不重复记日志。
	if q.tryAcquire("u4", 100, 3) {
		t.Fatalf("全局配额耗尽后应持续拒绝")
	}

	// 跨 UTC 日后两级配额同时重置。
	now = now.Add(24 * time.Hour)
	if !q.tryAcquire("u1", 2, 1000) {
		t.Fatalf("跨 UTC 日后应重置配额并放行")
	}
}

// TestManagerTryAcquireCall 验证 Manager 入口同时读取用户与全局配置上限，未初始化配额时放行。
func TestManagerTryAcquireCall(t *testing.T) {
	oldUser, oldGlobal := config.Settings.LLMDailyCallsPerUser, config.Settings.LLMDailyCallsGlobal
	config.Settings.LLMDailyCallsPerUser = 1
	config.Settings.LLMDailyCallsGlobal = 1000
	defer func() {
		config.Settings.LLMDailyCallsPerUser = oldUser
		config.Settings.LLMDailyCallsGlobal = oldGlobal
	}()

	mgr := NewManager()
	if !mgr.TryAcquireCall("u") {
		t.Fatalf("首次调用应放行")
	}
	if mgr.TryAcquireCall("u") {
		t.Fatalf("用户上限 1 时第二次应拒绝")
	}

	// 全局上限 1：第二个用户同样被拒绝（随机 user_id 绕不过全局闸门）。
	config.Settings.LLMDailyCallsPerUser = 100
	config.Settings.LLMDailyCallsGlobal = 1
	mgr2 := NewManager()
	if !mgr2.TryAcquireCall("a") {
		t.Fatalf("全局上限内首次调用应放行")
	}
	if mgr2.TryAcquireCall("b") {
		t.Fatalf("全局上限耗尽后其他用户也应被拒绝")
	}

	bare := &Manager{}
	if !bare.TryAcquireCall("u") {
		t.Fatalf("手工构造且配额未初始化的 Manager 应直接放行")
	}
}

func TestManagerUsesSharedQuotaBackendAndFailsClosed(t *testing.T) {
	mgr := NewManager()
	backend := &recordingQuotaBackend{allowed: true}
	mgr.SetQuotaBackend(backend)
	ctx := context.Background()

	if !mgr.TryAcquireCallContext(ctx, "shared-user") {
		t.Fatal("共享配额允许时应放行")
	}
	if backend.gotCtx != ctx || backend.userID != "shared-user" {
		t.Fatalf("Manager 未正确透传上下文或用户: user=%q ctx=%v", backend.userID, backend.gotCtx)
	}

	backend.err = errors.New("redis unavailable")
	if mgr.TryAcquireCallContext(ctx, "shared-user") {
		t.Fatal("共享配额故障时应拒绝外部 LLM 调用，让调用方回退启发式")
	}

	backend.err = nil
	backend.allowed = false
	if mgr.TryAcquireCallContext(ctx, "shared-user") {
		t.Fatal("共享配额拒绝时应返回 false")
	}
}
