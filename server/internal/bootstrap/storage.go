package bootstrap

import (
	"context"
	"fmt"
	"strings"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
	"github.com/ShanWuYinShe/persona_ar/server/internal/persona"
	"github.com/ShanWuYinShe/persona_ar/server/internal/pgstore"
)

// StorageRuntime 持有进程启动时打开的共享存储资源；文件后端无需额外清理。
type StorageRuntime struct {
	backend string
	pg      *pgstore.Store
}

func (r *StorageRuntime) Backend() string {
	if r == nil || r.backend == "" {
		return "file"
	}
	return r.backend
}

func (r *StorageRuntime) Close() {
	if r == nil || r.pg == nil {
		return
	}
	r.pg.Close()
	r.pg = nil
}

// ConfigureStorage 根据 STORAGE_BACKEND 初始化全局业务存储。
// postgres 模式在返回前完成连接、迁移以及 billing/pay/persona 的统一装配；失败时不修改全局默认。
func ConfigureStorage(ctx context.Context) (*StorageRuntime, error) {
	cfg := config.Settings
	backend := cfg.NormalizedStorageBackend()
	switch backend {
	case "file":
		return &StorageRuntime{backend: "file"}, nil
	case "postgres":
		if cfg == nil || strings.TrimSpace(cfg.DatabaseURL) == "" {
			return nil, fmt.Errorf("STORAGE_BACKEND=postgres 时必须设置 DATABASE_URL")
		}
		if strings.TrimSpace(cfg.AuthSecret) == "" {
			return nil, fmt.Errorf("STORAGE_BACKEND=postgres 时必须显式设置 AUTH_SECRET")
		}
		store, err := pgstore.Open(ctx, cfg.DatabaseURL)
		if err != nil {
			if strings.Contains(err.Error(), "parse dsn") {
				return nil, fmt.Errorf("初始化 Postgres 存储失败: DATABASE_URL 格式无效")
			}
			return nil, fmt.Errorf("初始化 Postgres 存储失败: %w", err)
		}
		applyPostgresStore(store)
		return &StorageRuntime{backend: "postgres", pg: store}, nil
	default:
		return nil, fmt.Errorf("不支持的 STORAGE_BACKEND=%q（仅支持 file 或 postgres）", backend)
	}
}

func applyPostgresStore(store *pgstore.Store) {
	billing.DefaultStore = store
	persona.DefaultMemoryManager = persona.NewMemoryManagerWithStore(store)
	persona.DefaultEngine = persona.NewEngineWithStore(store)
}
