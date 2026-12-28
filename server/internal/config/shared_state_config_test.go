package config

import "testing"

func TestLoadConfigSharedStateBackend(t *testing.T) {
	t.Setenv("SHARED_STATE_BACKEND", "")
	t.Setenv("REDIS_URL", "")
	t.Setenv("REDIS_KEY_PREFIX", "")
	cfg := LoadConfig()
	if cfg.NormalizedSharedStateBackend() != "memory" {
		t.Fatalf("默认共享状态后端应为 memory: %+v", cfg)
	}
	if cfg.RedisKeyPrefix != "persona_ar:" {
		t.Fatalf("默认 Redis 键前缀不符: %q", cfg.RedisKeyPrefix)
	}

	t.Setenv("SHARED_STATE_BACKEND", " REDIS ")
	t.Setenv("REDIS_URL", "redis://example.invalid:6379/0")
	t.Setenv("REDIS_KEY_PREFIX", "test-ns:")
	cfg = LoadConfig()
	if cfg.NormalizedSharedStateBackend() != "redis" || cfg.RedisURL != "redis://example.invalid:6379/0" ||
		cfg.RedisKeyPrefix != "test-ns:" {
		t.Fatalf("Redis 配置未正确读取/规范化: %+v", cfg)
	}

	var nilCfg *Config
	if nilCfg.NormalizedSharedStateBackend() != "memory" {
		t.Fatal("nil Config 应安全回退 memory")
	}
}
