package api

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

type recordingRateLimitBackend struct {
	mu      sync.Mutex
	calls   int
	scope   string
	key     string
	allowed bool
	err     error
}

func (b *recordingRateLimitBackend) TakeToken(
	_ context.Context,
	scope, key string,
	_ float64,
	_ int,
	_ time.Duration,
) (bool, time.Duration, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls++
	b.scope = scope
	b.key = key
	return b.allowed, 250 * time.Millisecond, b.err
}

func TestRateLimitersUseSharedBackendAndFallbackOnError(t *testing.T) {
	old := currentRateLimitBackend()
	t.Cleanup(func() { SetRateLimitBackend(old) })

	backend := &recordingRateLimitBackend{allowed: true}
	SetRateLimitBackend(backend)
	limiter := newRateLimiter(RateLimitConfig{RequestsPerSecond: 2, Burst: 2})
	allowed, retry := limiter.takeContext(context.Background(), "198.51.100.20", time.Now())
	if !allowed || retry != 250*time.Millisecond {
		t.Fatalf("共享后端结果应直接透传: allowed=%v retry=%v", allowed, retry)
	}
	backend.mu.Lock()
	if backend.calls != 1 || backend.scope != "global-ip" || backend.key != "198.51.100.20" {
		t.Fatalf("全局限流未调用共享后端: %+v", backend)
	}
	backend.mu.Unlock()

	chat := newChatRateLimiterWithScope("auth-test", 60, 2)
	if allowed, _ := chat.takeContext(context.Background(), "key-a", time.Now()); !allowed {
		t.Fatal("聊天限流共享后端允许时应放行")
	}
	backend.mu.Lock()
	if backend.calls != 2 || backend.scope != "auth-test" || backend.key != "key-a" {
		t.Fatalf("子限流器未使用独立 scope: %+v", backend)
	}
	backend.mu.Unlock()

	backend.err = errors.New("redis unavailable")
	local := newRateLimiter(RateLimitConfig{RequestsPerSecond: 1, Burst: 1})
	now := time.Now()
	if allowed, _ := local.takeContext(context.Background(), "fallback-ip", now); !allowed {
		t.Fatal("共享后端故障时首次本地回退应放行")
	}
	if allowed, retry := local.takeContext(context.Background(), "fallback-ip", now); allowed || retry <= 0 {
		t.Fatalf("共享后端故障时本地令牌桶应继续限流: allowed=%v retry=%v", allowed, retry)
	}
	SetRateLimitBackend(nil)
}
