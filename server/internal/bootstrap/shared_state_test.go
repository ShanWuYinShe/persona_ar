package bootstrap

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ShanWuYinShe/persona_ar/server/internal/api"
	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
	"github.com/ShanWuYinShe/persona_ar/server/internal/llm"
	"github.com/ShanWuYinShe/persona_ar/server/internal/space"
)

func TestConfigureSharedStateValidation(t *testing.T) {
	oldSettings := config.Settings
	t.Cleanup(func() { config.Settings = oldSettings })
	ctx := context.Background()

	config.Settings = &config.Config{StorageBackend: "file", SharedStateBackend: "memory"}
	runtime, err := ConfigureSharedState(ctx)
	if err != nil || runtime.Backend() != "memory" {
		t.Fatalf("memory 后端配置失败: runtime=%+v err=%v", runtime, err)
	}
	runtime.Close()

	config.Settings = &config.Config{StorageBackend: "file", SharedStateBackend: "redis"}
	if _, err := ConfigureSharedState(ctx); err == nil || !strings.Contains(err.Error(), "STORAGE_BACKEND=postgres") {
		t.Fatalf("redis 模式必须拒绝文件后端: %v", err)
	}

	config.Settings = &config.Config{StorageBackend: "postgres", SharedStateBackend: "redis"}
	if _, err := ConfigureSharedState(ctx); err == nil || !strings.Contains(err.Error(), "REDIS_URL") {
		t.Fatalf("redis 模式缺 URL 应失败: %v", err)
	}

	const secret = "redis-secret-must-not-leak"
	config.Settings = &config.Config{
		StorageBackend:     "postgres",
		SharedStateBackend: "redis",
		RedisURL:           "redis://user:" + secret + "@[::1/0",
	}
	if _, err := ConfigureSharedState(ctx); err == nil {
		t.Fatal("畸形 REDIS_URL 应失败")
	} else if strings.Contains(err.Error(), secret) {
		t.Fatalf("错误信息泄漏了 Redis 口令: %v", err)
	}
}

func TestConfigureSharedStateRedisSharesLimitersAndQuota(t *testing.T) {
	rawURL := strings.TrimSpace(os.Getenv("PERSONA_TEST_REDIS_URL"))
	if rawURL == "" {
		t.Skip("PERSONA_TEST_REDIS_URL 未设置，跳过 Redis 启动装配测试")
	}
	oldSettings := config.Settings
	config.Settings = &config.Config{
		StorageBackend:       "postgres",
		SharedStateBackend:   "redis",
		RedisURL:             rawURL,
		RedisKeyPrefix:       fmt.Sprintf("bootstrap_test_%d:", time.Now().UnixNano()),
		LLMDailyCallsPerUser: 1,
		LLMDailyCallsGlobal:  10,
	}
	t.Cleanup(func() {
		api.SetRateLimitBackend(nil)
		llm.DefaultManager.SetQuotaBackend(nil)
		config.Settings = oldSettings
	})

	runtime, err := ConfigureSharedState(context.Background())
	if err != nil {
		t.Fatalf("Redis 共享状态初始化失败: %v", err)
	}
	t.Cleanup(runtime.Close)
	if runtime.Backend() != "redis" {
		t.Fatalf("共享状态后端应为 redis: %q", runtime.Backend())
	}
	if _, ok := space.DefaultHub.(*space.RedisHub); !ok {
		t.Fatalf("Redis 模式未替换 Space Hub: %T", space.DefaultHub)
	}

	newRouter := func() *gin.Engine {
		gin.SetMode(gin.TestMode)
		router := gin.New()
		router.Use(api.RateLimit(api.RateLimitConfig{RequestsPerSecond: 1, Burst: 1}))
		router.GET("/probe", func(c *gin.Context) { c.Status(http.StatusOK) })
		return router
	}
	request := func(router *gin.Engine) int {
		req := httptest.NewRequest(http.MethodGet, "/probe", nil)
		req.RemoteAddr = "198.51.100.30:1234"
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, req)
		return resp.Code
	}
	first, second := newRouter(), newRouter()
	if code := request(first); code != http.StatusOK {
		t.Fatalf("首个实例应放行: %d", code)
	}
	if code := request(second); code != http.StatusTooManyRequests {
		t.Fatalf("另一实例应共享同一 IP 桶并返回 429，实际 %d", code)
	}

	if !llm.DefaultManager.TryAcquireCallContext(context.Background(), "shared-quota-user") {
		t.Fatal("共享 LLM 配额首次调用应放行")
	}
	if llm.DefaultManager.TryAcquireCallContext(context.Background(), "shared-quota-user") {
		t.Fatal("共享 LLM 配额跨实例应识别单用户上限")
	}
}
