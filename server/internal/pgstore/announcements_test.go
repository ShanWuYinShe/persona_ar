package pgstore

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

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
)

// testStore 创建独立 schema 的临时 Postgres Store；PERSONA_TEST_PG_DSN 未配置时跳过。
// CI 的 test-server job 提供 Postgres service 并设置该变量，本地可用 SSH 隧道指向临时 PG。
func testStore(t *testing.T) (*Store, *pgxpool.Config) {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("PERSONA_TEST_PG_DSN"))
	if dsn == "" {
		t.Skip("PERSONA_TEST_PG_DSN 未设置，跳过 Postgres 集成测试")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("连接测试 Postgres 失败: %v", err)
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })
	schema := fmt.Sprintf("pgstore_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("创建测试 schema 失败: %v", err)
	}
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = admin.Exec(c, "DROP SCHEMA "+schema+" CASCADE")
	})
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("解析 DSN 失败: %v", err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	st, err := OpenConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("OpenConfig 失败: %v", err)
	}
	st.SetQueryTimeout(90 * time.Second) // 本地经 SSH 隧道跑集成测试时 RTT 较慢；CI localhost 用默认 5s 即可
	t.Cleanup(st.Close)
	return st, cfg
}

func TestPostgresAnnouncementsAndAudit(t *testing.T) {
	st, cfg := testStore(t)
	now := time.Now().UTC().Truncate(time.Minute)
	active, err := st.CreateAnnouncement("ops", " 系统维护 ", "今晚升级", nil, nil)
	if err != nil {
		t.Fatalf("创建即时公告失败: %v", err)
	}
	if active.ID == "" || active.Title != "系统维护" || active.Body != "今晚升级" || active.CreatedBy != "ops" || active.CreatedAt.IsZero() {
		t.Fatalf("创建返回不符合预期: %+v", active)
	}
	if active.StartsAt != nil || active.EndsAt != nil {
		t.Fatalf("未传时间应保持 nil: %+v", active)
	}

	future := now.Add(time.Hour)
	if _, err := st.CreateAnnouncement("ops", "未来公告", "future", &future, nil); err != nil {
		t.Fatalf("创建未来公告失败: %v", err)
	}
	past := now.Add(-2 * time.Hour)
	expired := now.Add(-time.Hour)
	if _, err := st.CreateAnnouncement("ops", "已过期", "expired", &past, &expired); err != nil {
		t.Fatalf("创建过期公告失败: %v", err)
	}
	for _, c := range []struct {
		name     string
		title    string
		body     string
		startsAt *time.Time
		endsAt   *time.Time
	}{
		{"空标题", " ", "正文", nil, nil},
		{"标题过长", string(make([]rune, 81)), "正文", nil, nil},
		{"空正文", "标题", "", nil, nil},
		{"时间反序", "标题", "正文", &now, &past},
	} {
		if _, err := st.CreateAnnouncement("ops", c.title, c.body, c.startsAt, c.endsAt); !errors.Is(err, billing.ErrInvalidAnnouncement) {
			t.Errorf("%s 应返回 ErrInvalidAnnouncement，实际 %v", c.name, err)
		}
	}

	list := st.ListAnnouncements()
	if len(list) != 3 {
		t.Fatalf("应有 3 条公告，实际 %d", len(list))
	}
	got := st.ActiveAnnouncements(now)
	if len(got) != 1 || got[0].ID != active.ID {
		t.Fatalf("当前仅即时公告生效，实际 %+v", got)
	}
	got = st.ActiveAnnouncements(now.Add(2 * time.Hour))
	if len(got) != 2 || got[0].Title != "未来公告" {
		t.Fatalf("两小时后应含未来公告（新建在前），实际 %+v", got)
	}

	for i := 0; i < 6; i++ {
		if _, err := st.CreateAnnouncement("ops", "补充公告", "x", nil, nil); err != nil {
			t.Fatalf("补充公告失败: %v", err)
		}
	}
	if got := st.ActiveAnnouncements(now); len(got) != 5 {
		t.Fatalf("生效公告最多 5 条，实际 %d", len(got))
	}

	if st.DeleteAnnouncement(active.ID) != true || st.DeleteAnnouncement(active.ID) != false {
		t.Fatal("删除应第一次 true、第二次 false")
	}

	st.AppendAdminAudit("ops", "create_announcement", active.ID, "系统维护")
	st.AppendAdminAudit("finance", "topup", "acct_x", "amount_fen=100")
	st.AppendAdminAudit("ops", "delete_announcement", active.ID, "")
	log := st.AdminAuditLog(2)
	if len(log) != 2 || log[0].Actor != "ops" || log[0].Action != "delete_announcement" || log[1].Actor != "finance" {
		t.Fatalf("审计应倒序返回最近 2 条，实际 %+v", log)
	}
	if all := st.AdminAuditLog(0); len(all) != 3 {
		t.Fatalf("limit<=0 应返回全部 3 条，实际 %d", len(all))
	}
	if only := st.AdminAuditLog(1); len(only) != 1 || only[0].Target != active.ID {
		t.Fatalf("limit=1 不符: %+v", only)
	}

	if err := Migrate(context.Background(), st.Pool()); err != nil {
		t.Fatalf("重复迁移应幂等: %v", err)
	}
	// 关闭重开：数据必须持久化。
	st.Close()
	st2, err := OpenConfig(context.Background(), cfg)
	if err != nil {
		t.Fatalf("重开 Postgres Store 失败: %v", err)
	}
	defer st2.Close()
	if len(st2.ListAnnouncements()) != 8 || len(st2.AdminAuditLog(0)) != 3 {
		t.Fatalf("重开后公告/审计数量不符: announcements=%d audit=%d", len(st2.ListAnnouncements()), len(st2.AdminAuditLog(0)))
	}
}
