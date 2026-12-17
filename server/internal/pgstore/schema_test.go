package pgstore

import (
	"context"
	"testing"
	"time"
)

// 确认初始迁移建出设计文档列出的全部核心表。
func TestPostgresInitialSchemaTables(t *testing.T) {
	st, _ := testStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, table := range []string{
		"accounts", "redeem_codes", "orders", "order_refunds", "ledger",
		"admin_audit", "announcements", "memories", "user_states", "user_active_persona",
	} {
		var exists bool
		if err := st.Pool().QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", table).Scan(&exists); err != nil {
			t.Fatalf("检查表 %s 失败: %v", table, err)
		}
		if !exists {
			t.Errorf("初始迁移缺少表 %s", table)
		}
	}
}
