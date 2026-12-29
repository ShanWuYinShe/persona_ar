package bootstrap

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/ShanWuYinShe/persona_ar/server/internal/api"
	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
	"github.com/ShanWuYinShe/persona_ar/server/internal/llm"
	"github.com/ShanWuYinShe/persona_ar/server/internal/redisstate"
	"github.com/ShanWuYinShe/persona_ar/server/internal/space"
)

// SharedStateRuntime 持有可选 Redis 共享运行态，并在关闭时恢复进程内默认实现。
type SharedStateRuntime struct {
	backend string
	redis   *redisstate.Store
	space   *space.RedisHub
	oldHub  space.Service
}

func (r *SharedStateRuntime) Backend() string {
	if r == nil || r.backend == "" {
		return "memory"
	}
	return r.backend
}

func (r *SharedStateRuntime) Close() {
	api.SetRateLimitBackend(nil)
	if llm.DefaultManager != nil {
		llm.DefaultManager.SetQuotaBackend(nil)
	}
	if r != nil && r.space != nil {
		r.space.Close()
		space.DefaultHub = r.oldHub
		r.space = nil
	}
	if r == nil || r.redis == nil {
		return
	}
	if err := r.redis.Close(); err != nil {
		log.Printf("[共享状态] 关闭 Redis 连接失败: %v", err)
	}
	r.redis = nil
}

// ConfigureSharedState 根据 SHARED_STATE_BACKEND 装配共享限流与 LLM 配额。
// redis 模式要求业务数据已使用 Postgres，避免文件多写者与共享限额被错误组合。
func ConfigureSharedState(ctx context.Context) (*SharedStateRuntime, error) {
	cfg := config.Settings
	backend := cfg.NormalizedSharedStateBackend()
	switch backend {
	case "memory":
		api.SetRateLimitBackend(nil)
		if llm.DefaultManager != nil {
			llm.DefaultManager.SetQuotaBackend(nil)
		}
		return &SharedStateRuntime{backend: "memory"}, nil
	case "redis":
		if !cfg.UsesPostgresStorage() {
			return nil, fmt.Errorf("SHARED_STATE_BACKEND=redis 要求 STORAGE_BACKEND=postgres")
		}
		if strings.TrimSpace(cfg.RedisURL) == "" {
			return nil, fmt.Errorf("SHARED_STATE_BACKEND=redis 时必须设置 REDIS_URL")
		}
		store, err := redisstate.Open(ctx, cfg.RedisURL, cfg.RedisKeyPrefix)
		if err != nil {
			if strings.Contains(err.Error(), "parse redis url") {
				return nil, fmt.Errorf("初始化 Redis 共享状态失败: REDIS_URL 格式无效")
			}
			return nil, fmt.Errorf("初始化 Redis 共享状态失败: %w", err)
		}
		redisSpace, err := space.NewRedisHub(ctx, store, space.DefaultConfig())
		if err != nil {
			_ = store.Close()
			return nil, fmt.Errorf("初始化 Redis Space Hub 失败: %w", err)
		}
		oldHub := space.DefaultHub
		api.SetRateLimitBackend(store)
		if llm.DefaultManager != nil {
			llm.DefaultManager.SetQuotaBackend(store)
		}
		space.DefaultHub = redisSpace
		return &SharedStateRuntime{backend: "redis", redis: store, space: redisSpace, oldHub: oldHub}, nil
	default:
		return nil, fmt.Errorf("不支持的 SHARED_STATE_BACKEND=%q（仅支持 memory 或 redis）", backend)
	}
}
