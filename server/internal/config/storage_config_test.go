package config

import "testing"

func TestLoadConfigStorageBackend(t *testing.T) {
	t.Setenv("STORAGE_BACKEND", "")
	t.Setenv("DATABASE_URL", "")
	cfg := LoadConfig()
	if cfg.NormalizedStorageBackend() != "file" || cfg.UsesPostgresStorage() {
		t.Fatalf("默认存储后端应为 file: %+v", cfg)
	}

	t.Setenv("STORAGE_BACKEND", " POSTGRES ")
	t.Setenv("DATABASE_URL", "postgres://test@example.invalid/persona")
	cfg = LoadConfig()
	if cfg.NormalizedStorageBackend() != "postgres" || !cfg.UsesPostgresStorage() {
		t.Fatalf("postgres 配置未规范化: %+v", cfg)
	}
	if cfg.DatabaseURL != "postgres://test@example.invalid/persona" {
		t.Fatalf("DATABASE_URL 未读取: %q", cfg.DatabaseURL)
	}

	var nilCfg *Config
	if nilCfg.NormalizedStorageBackend() != "file" || nilCfg.UsesPostgresStorage() {
		t.Fatal("nil Config 应安全回退 file")
	}
}
