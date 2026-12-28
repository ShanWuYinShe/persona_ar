// Package pgstore 是 Phase 1 的 Postgres 持久层实现（文件 Store 仍为当前生产实现）。
//
// 当前已实现完整 billing.Backend：账号/令牌、余额/流水、兑换码、会员/签到、公告、管理审计；
// 完整 pay.Backend：充值订单、支付确认、退款与退款失败状态机；
// 以及 persona.MemoryStore / persona.StateStore：长期记忆与对话状态。
// 这些契约均有编译期接口断言。
// pay 的 CompletePaidAtomic / CompleteRefundAtomic 可在同一事务内完成订单状态与 billing 余额/流水，
// 但必须在接线时显式启用 pay.Service.EnableAtomicSettlement；默认文件路径仍走回调。
// 线上默认仍使用文件后端；完成接线、迁移导入与验收前不切换 DefaultStore/DefaultEngine
// （见 docs/architecture/multi-instance.md）。
// 切换初始化时需调用 SetTokenSecret 对齐文件 Store 的 HMAC 密钥（或由 config.Settings.AuthSecret 提供）。
package pgstore

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"sort"

	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

const migrationLockID int64 = 782311042

// Migrate 按文件名顺序执行嵌入的 SQL 迁移；已应用的版本记录在 schema_migrations。
// 使用会话级 advisory lock，防止多个实例同时启动时并发迁移。
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("pgstore: acquire migration conn: %w", err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", migrationLockID); err != nil {
		return fmt.Errorf("pgstore: migration lock: %w", err)
	}
	defer func() { _, _ = conn.Exec(context.Background(), "SELECT pg_advisory_unlock($1)", migrationLockID) }()

	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version text PRIMARY KEY,
		applied_at timestamptz NOT NULL DEFAULT now()
	)`); err != nil {
		return fmt.Errorf("pgstore: create schema_migrations: %w", err)
	}
	entries, err := fs.ReadDir(migrationFS, "migrations")
	if err != nil {
		return fmt.Errorf("pgstore: read migrations: %w", err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && len(e.Name()) > 4 && e.Name()[len(e.Name())-4:] == ".sql" {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		var exists bool
		if err := conn.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version=$1)", name).Scan(&exists); err != nil {
			return fmt.Errorf("pgstore: check migration %s: %w", name, err)
		}
		if exists {
			continue
		}
		body, err := fs.ReadFile(migrationFS, "migrations/"+name)
		if err != nil {
			return fmt.Errorf("pgstore: read migration %s: %w", name, err)
		}
		tx, err := conn.Begin(ctx)
		if err != nil {
			return fmt.Errorf("pgstore: begin migration %s: %w", name, err)
		}
		if _, err := tx.Exec(ctx, string(body)); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("pgstore: apply migration %s: %w", name, err)
		}
		if _, err := tx.Exec(ctx, "INSERT INTO schema_migrations(version) VALUES ($1)", name); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("pgstore: record migration %s: %w", name, err)
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("pgstore: commit migration %s: %w", name, err)
		}
	}
	return nil
}
