// Package pgstore 是 Phase 1 的 Postgres 持久层实现（文件 Store 仍为当前生产实现）。
//
// 当前已实现完整 billing.Backend：账号/令牌、余额/流水、兑换码、会员/签到、公告、管理审计；
// 完整 pay.Backend：充值订单、支付确认、退款与退款失败状态机；
// 以及 persona.MemoryStore / persona.StateStore：长期记忆与对话状态。
// 这些契约均有编译期接口断言。
// pay 的 CompletePaidAtomic / CompleteRefundAtomic 可在同一事务内完成订单状态与 billing 余额/流水，
// 但必须在接线时显式启用 pay.Service.EnableAtomicSettlement；默认文件路径仍走回调。
// 文件数据迁移由 cmd/persona-import 先 dry-run 校验，再在空库中单事务导入。
// 运行时由 STORAGE_BACKEND=file|postgres 选择；postgres 模式会统一设置 DefaultStore/DefaultEngine
// 并启用原子结算（见 docs/architecture/multi-instance.md）。
// 切换初始化时需调用 SetTokenSecret 对齐文件 Store 的 HMAC 密钥（或由 config.Settings.AuthSecret 提供）。
package pgstore

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ShanWuYinShe/persona_ar/server/internal/pgmigrate"
)

// Migrate 委托无业务副作用的 pgmigrate；保留本入口供服务与现有测试使用。
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	return pgmigrate.Migrate(ctx, pool)
}
