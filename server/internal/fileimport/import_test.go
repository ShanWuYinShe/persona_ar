package fileimport

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ShanWuYinShe/persona_ar/server/internal/persona"
	"github.com/ShanWuYinShe/persona_ar/server/internal/pgstore"
)

func importTestStore(t *testing.T) *pgstore.Store {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("PERSONA_TEST_PG_DSN"))
	if dsn == "" {
		t.Skip("PERSONA_TEST_PG_DSN 未设置，跳过 Postgres 导入集成测试")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("连接测试 Postgres 失败: %v", err)
	}
	schema := fmt.Sprintf("fileimport_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		_ = admin.Close(context.Background())
		t.Fatalf("创建测试 schema 失败: %v", err)
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		_ = admin.Close(context.Background())
		t.Fatalf("解析 DSN 失败: %v", err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	st, err := pgstore.OpenConfig(ctx, cfg)
	if err != nil {
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		_ = admin.Close(context.Background())
		t.Fatalf("打开测试 Store 失败: %v", err)
	}
	st.SetQueryTimeout(90 * time.Second)
	t.Cleanup(func() {
		st.Close()
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = admin.Exec(c, "DROP SCHEMA "+schema+" CASCADE")
		_ = admin.Close(context.Background())
	})
	return st
}

func TestPostgresImportFromFileSnapshot(t *testing.T) {
	root := t.TempDir()
	writeValidFixture(t, root)
	snapshot, err := Load(root)
	if err != nil {
		t.Fatalf("加载导入快照失败: %v", err)
	}
	st := importTestStore(t)
	report, err := Import(context.Background(), st.Pool(), snapshot)
	if err != nil {
		t.Fatalf("导入 Postgres 失败: %v", err)
	}
	if report.Accounts != 2 || report.TotalBalanceFen != 500 || report.Orders != 1 ||
		report.Refunds != 1 || report.LedgerEntries != 2 || report.Memories != 2 {
		t.Fatalf("导入报告不符: %+v", report)
	}

	acc, ok := st.AccountByID("acct_a")
	if !ok || acc.Username != "alice" || acc.BalanceFen != 500 || acc.TokenVersion != 1 || acc.InviteCode != "SAME" {
		t.Fatalf("导入账号数据不符: ok=%v %+v", ok, acc)
	}
	entries, _ := st.LedgerForAccount("acct_a", "", nil, 10)
	if len(entries) != 2 || entries[0].DeltaFen != -100 || entries[0].BalanceAfter != 500 ||
		entries[1].DeltaFen != 600 || entries[1].BalanceAfter != 600 {
		t.Fatalf("导入流水顺序/金额不符: %+v", entries)
	}
	order, ok := st.Get("pay_a")
	if !ok || order.Status != "paid" || order.RefundedFen != 100 ||
		len(order.Refunds) != 1 || order.Refunds[0].RefundNo != "rf_1" ||
		order.Refunds[0].Status != "success" {
		t.Fatalf("导入订单/退款不符: ok=%v %+v", ok, order)
	}
	if audit := st.AdminAuditLog(10); len(audit) != 1 || audit[0].Action != "topup" {
		t.Fatalf("导入管理审计不符: %+v", audit)
	}
	if announcements := st.ListAnnouncements(); len(announcements) != 1 || announcements[0].ID != "ann_1" {
		t.Fatalf("导入公告不符: %+v", announcements)
	}
	mgr := persona.NewMemoryManagerWithStore(st)
	memories := mgr.GetMemories("acct_a", "hoshino", 0)
	if len(memories) != 2 || memories[0].ID != "mem_1" || memories[0].Importance != 5 ||
		memories[1].ID != "mem_3" {
		t.Fatalf("导入记忆不符合合并与排序规则: %+v", memories)
	}
	engine := persona.NewEngineWithStore(st)
	if active := engine.GetActivePersonaID("acct_a"); active != "luna" {
		t.Fatalf("导入活跃角色不符: %q", active)
	}
	states := engine.ExportUserStates("acct_a")
	if len(states) != 1 || states[0].PersonaID != "hoshino" ||
		states[0].Affinity != 30 || states[0].DialogueCount != 2 ||
		len(states[0].History) != 1 {
		t.Fatalf("导入对话状态不符: %+v", states)
	}

	var codeCount int
	if err := st.Pool().QueryRow(context.Background(),
		`SELECT count(*) FROM redeem_codes WHERE code='BILL-AAA' AND amount_fen=100`,
	).Scan(&codeCount); err != nil || codeCount != 1 {
		t.Fatalf("导入兑换码不符: count=%d err=%v", codeCount, err)
	}

	if _, err := Import(context.Background(), st.Pool(), snapshot); !errors.Is(err, ErrTargetNotEmpty) {
		t.Fatalf("非空目标库必须拒绝重复导入，实际: %v", err)
	}
	if bal, _ := st.Balance("acct_a"); bal != 500 {
		t.Fatalf("拒绝重复导入后余额应保持 500，实际 %d", bal)
	}
}

func TestPostgresImportRollsBackOnWriteFailure(t *testing.T) {
	root := t.TempDir()
	writeValidFixture(t, root)
	snapshot, err := Load(root)
	if err != nil {
		t.Fatalf("加载导入快照失败: %v", err)
	}
	st := importTestStore(t)
	ctx := context.Background()
	if _, err := st.Pool().Exec(ctx, `
		CREATE FUNCTION reject_import_memory() RETURNS trigger
		LANGUAGE plpgsql AS $$
		BEGIN
			RAISE EXCEPTION 'forced import failure';
		END
		$$`); err != nil {
		t.Fatalf("创建故障注入函数失败: %v", err)
	}
	if _, err := st.Pool().Exec(ctx, `
		CREATE TRIGGER reject_import_memory_trigger
		BEFORE INSERT ON memories
		FOR EACH ROW EXECUTE FUNCTION reject_import_memory()`); err != nil {
		t.Fatalf("创建故障注入触发器失败: %v", err)
	}

	if _, err := Import(ctx, st.Pool(), snapshot); err == nil || !strings.Contains(err.Error(), "导入长期记忆失败") {
		t.Fatalf("故障注入应使导入失败，实际: %v", err)
	}
	var remaining int64
	if err := st.Pool().QueryRow(ctx, `
		SELECT (SELECT count(*) FROM accounts)
		     + (SELECT count(*) FROM redeem_codes)
		     + (SELECT count(*) FROM orders)
		     + (SELECT count(*) FROM order_refunds)
		     + (SELECT count(*) FROM ledger)
		     + (SELECT count(*) FROM admin_audit)
		     + (SELECT count(*) FROM announcements)
		     + (SELECT count(*) FROM memories)`).Scan(&remaining); err != nil {
		t.Fatalf("检查回滚结果失败: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("导入失败后事务必须整体回滚，仍有 %d 条业务数据", remaining)
	}
}
