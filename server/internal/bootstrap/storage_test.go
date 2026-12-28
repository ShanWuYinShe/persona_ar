package bootstrap

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
	"github.com/ShanWuYinShe/persona_ar/server/internal/persona"
)

func TestConfigureStorageValidation(t *testing.T) {
	oldSettings := config.Settings
	t.Cleanup(func() { config.Settings = oldSettings })
	ctx := context.Background()

	config.Settings = &config.Config{StorageBackend: "file"}
	runtime, err := ConfigureStorage(ctx)
	if err != nil || runtime.Backend() != "file" {
		t.Fatalf("file 后端配置失败: runtime=%+v err=%v", runtime, err)
	}
	runtime.Close()

	config.Settings = &config.Config{StorageBackend: "unknown"}
	if _, err := ConfigureStorage(ctx); err == nil || !strings.Contains(err.Error(), "不支持") {
		t.Fatalf("未知后端应失败，实际: %v", err)
	}

	config.Settings = &config.Config{StorageBackend: "postgres", AuthSecret: "test-secret"}
	if _, err := ConfigureStorage(ctx); err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Fatalf("postgres 缺 DSN 应失败，实际: %v", err)
	}

	config.Settings = &config.Config{StorageBackend: "postgres", DatabaseURL: "postgres://example.invalid/db"}
	if _, err := ConfigureStorage(ctx); err == nil || !strings.Contains(err.Error(), "AUTH_SECRET") {
		t.Fatalf("postgres 缺 AUTH_SECRET 应失败，实际: %v", err)
	}

	const secret = "bootstrap-secret-must-not-leak"
	config.Settings = &config.Config{
		StorageBackend: "postgres",
		DatabaseURL:    "postgres://user:" + secret + "@[::1/db",
		AuthSecret:     "test-secret",
	}
	if _, err := ConfigureStorage(ctx); err == nil {
		t.Fatal("畸形 DATABASE_URL 应失败")
	} else if strings.Contains(err.Error(), secret) {
		t.Fatalf("错误信息泄漏了 DSN 口令: %v", err)
	}
}

func TestConfigureStoragePostgresWiresSharedStore(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("PERSONA_TEST_PG_DSN"))
	if dsn == "" {
		t.Skip("PERSONA_TEST_PG_DSN 未设置，跳过 Postgres 启动装配测试")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("连接测试 Postgres 失败: %v", err)
	}
	schema := fmt.Sprintf("bootstrap_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		_ = admin.Close(context.Background())
		t.Fatalf("创建测试 schema 失败: %v", err)
	}
	separator := "?"
	if strings.Contains(dsn, "?") {
		separator = "&"
	}
	scopedDSN := dsn + separator + "options=-csearch_path%3D" + schema

	oldBilling := billing.DefaultStore
	oldMemory := persona.DefaultMemoryManager
	oldEngine := persona.DefaultEngine
	oldSettings := config.Settings
	config.Settings = &config.Config{
		StorageBackend: "postgres",
		DatabaseURL:    scopedDSN,
		AuthSecret:     "bootstrap-test-secret",
		SignupBonusFen: 100,
	}

	runtime, err := ConfigureStorage(ctx)
	if err != nil {
		config.Settings = oldSettings
		_ = admin.Close(context.Background())
		t.Fatalf("初始化 Postgres 运行时失败: %v", err)
	}
	t.Cleanup(func() {
		runtime.Close()
		billing.DefaultStore = oldBilling
		persona.DefaultMemoryManager = oldMemory
		persona.DefaultEngine = oldEngine
		config.Settings = oldSettings
		dropCtx, dropCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer dropCancel()
		_, _ = admin.Exec(dropCtx, "DROP SCHEMA "+schema+" CASCADE")
		_ = admin.Close(context.Background())
	})

	if runtime.Backend() != "postgres" {
		t.Fatalf("运行时后端应为 postgres: %q", runtime.Backend())
	}
	acc, _, err := billing.DefaultStore.Register("bootstrap_user", "password123")
	if err != nil {
		t.Fatalf("通过全局 billing 注册失败: %v", err)
	}
	if _, ok := runtime.pg.AccountByID(acc.ID); !ok {
		t.Fatal("billing.DefaultStore 未指向同一个 pgstore")
	}

	item := persona.DefaultMemoryManager.AddMemory(
		acc.ID, "hoshino", "共享存储记忆", persona.MemoryCategoryUserFact, 4,
	)
	if item.ID == "" {
		t.Fatal("全局记忆管理器未写入 Postgres")
	}
	if got := persona.DefaultMemoryManager.GetMemories(acc.ID, "hoshino", 0); len(got) != 1 || got[0].ID != item.ID {
		t.Fatalf("全局记忆管理器未读取同一 Postgres 存储: %+v", got)
	}

	if !persona.DefaultEngine.SwitchUserPersona(acc.ID, "luna") {
		t.Fatal("全局对话引擎切换角色失败")
	}
	if active, err := runtime.pg.ActivePersona(acc.ID); err != nil || active != "luna" {
		t.Fatalf("全局对话引擎未写入 Postgres 活跃角色: active=%q err=%v", active, err)
	}

	runtime.Close()
	runtime.Close()
}
