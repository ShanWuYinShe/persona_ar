package redisstate

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestNormalizePrefix(t *testing.T) {
	for input, want := range map[string]string{
		"":        "persona_ar:",
		":":       "persona_ar:",
		" name: ": "name:",
		"ns::":    "ns:",
	} {
		if got := normalizePrefix(input); got != want {
			t.Errorf("normalizePrefix(%q)=%q，期望 %q", input, got, want)
		}
	}
}

func redisTestStores(t *testing.T, count int) ([]*Store, *time.Time) {
	t.Helper()
	rawURL := strings.TrimSpace(os.Getenv("PERSONA_TEST_REDIS_URL"))
	if rawURL == "" {
		t.Skip("PERSONA_TEST_REDIS_URL 未设置，跳过 Redis 集成测试")
	}
	prefix := fmt.Sprintf("persona_test_%d", time.Now().UnixNano())
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	stores := make([]*Store, 0, count)
	for i := 0; i < count; i++ {
		store, err := Open(context.Background(), rawURL, prefix)
		if err != nil {
			t.Fatalf("连接测试 Redis 失败: %v", err)
		}
		store.now = func() time.Time { return now }
		stores = append(stores, store)
	}
	t.Cleanup(func() {
		for _, store := range stores {
			_ = store.Close()
		}
	})
	return stores, &now
}

func TestRedisTokenBucketIsAtomicAcrossInstances(t *testing.T) {
	stores, now := redisTestStores(t, 2)
	const (
		workers   = 20
		burst     = 3
		scope     = "chat"
		clientKey = "198.51.100.10"
	)
	start := make(chan struct{})
	results := make(chan struct {
		allowed bool
		retry   time.Duration
		err     error
	}, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			allowed, retry, err := stores[i%len(stores)].TakeToken(
				context.Background(), scope, clientKey, 1, burst, time.Minute,
			)
			results <- struct {
				allowed bool
				retry   time.Duration
				err     error
			}{allowed: allowed, retry: retry, err: err}
		}(i)
	}
	close(start)
	wg.Wait()
	close(results)

	allowedCount := 0
	for result := range results {
		if result.err != nil {
			t.Fatalf("Redis 令牌桶失败: %v", result.err)
		}
		if result.allowed {
			allowedCount++
		} else if result.retry <= 0 {
			t.Fatalf("拒绝请求应返回正数 retry_after: %v", result.retry)
		}
	}
	if allowedCount != burst {
		t.Fatalf("两个实例共享 burst=%d，并发 20 次只能放行 %d 次，实际 %d", burst, burst, allowedCount)
	}

	if allowed, _, err := stores[0].TakeToken(
		context.Background(), "auth", clientKey, 1, 1, time.Minute,
	); err != nil || !allowed {
		t.Fatalf("不同 scope 不应共享令牌桶: allowed=%v err=%v", allowed, err)
	}

	*now = now.Add(2 * time.Second)
	for i := 0; i < 2; i++ {
		if allowed, _, err := stores[i].TakeToken(
			context.Background(), scope, clientKey, 1, burst, time.Minute,
		); err != nil || !allowed {
			t.Fatalf("补充 2 秒后第 %d 次应放行: allowed=%v err=%v", i+1, allowed, err)
		}
	}
	if allowed, retry, err := stores[0].TakeToken(
		context.Background(), scope, clientKey, 1, burst, time.Minute,
	); err != nil || allowed || retry <= 0 {
		t.Fatalf("补充的 2 枚令牌耗尽后应拒绝: allowed=%v retry=%v err=%v", allowed, retry, err)
	}
}

func TestRedisDailyQuotaIsAtomicAndResetsByUTCDay(t *testing.T) {
	stores, now := redisTestStores(t, 2)
	ctx := context.Background()

	// 用户 A 已被用户上限拦截时，不应继续消耗全局额度，B 仍应得到最后一个全局名额。
	allowed, err := stores[0].AcquireDaily(ctx, "user-a", 1, 2)
	if err != nil || !allowed {
		t.Fatalf("A 首次应放行: allowed=%v err=%v", allowed, err)
	}
	allowed, err = stores[1].AcquireDaily(ctx, "user-a", 1, 2)
	if err != nil || allowed {
		t.Fatalf("A 第二次应被用户上限拒绝: allowed=%v err=%v", allowed, err)
	}
	allowed, err = stores[0].AcquireDaily(ctx, "user-b", 1, 2)
	if err != nil || !allowed {
		t.Fatalf("B 应得到剩余全局名额: allowed=%v err=%v", allowed, err)
	}
	allowed, err = stores[1].AcquireDaily(ctx, "user-c", 1, 2)
	if err != nil || allowed {
		t.Fatalf("全局 2 次耗尽后 C 应被拒: allowed=%v err=%v", allowed, err)
	}

	// 跨 UTC 日重置后，执行并发全局/单用户双重限制。
	*now = now.Add(24 * time.Hour)
	const workers = 20
	start := make(chan struct{})
	results := make(chan struct {
		user    string
		allowed bool
		err     error
	}, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		user := "concurrent-a"
		if i%2 == 1 {
			user = "concurrent-b"
		}
		wg.Add(1)
		go func(i int, user string) {
			defer wg.Done()
			<-start
			allowed, err := stores[i%len(stores)].AcquireDaily(ctx, user, 5, 7)
			results <- struct {
				user    string
				allowed bool
				err     error
			}{user: user, allowed: allowed, err: err}
		}(i, user)
	}
	close(start)
	wg.Wait()
	close(results)

	totalAllowed := 0
	perUser := map[string]int{}
	for result := range results {
		if result.err != nil {
			t.Fatalf("并发配额检查失败: %v", result.err)
		}
		if result.allowed {
			totalAllowed++
			perUser[result.user]++
		}
	}
	if totalAllowed != 7 {
		t.Fatalf("全局上限 7 的并发结果应恰好 7 次，实际 %d", totalAllowed)
	}
	if perUser["concurrent-a"] > 5 || perUser["concurrent-b"] > 5 {
		t.Fatalf("单用户上限 5 被突破: %+v", perUser)
	}
}
