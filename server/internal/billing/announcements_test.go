package billing

import (
	"path/filepath"
	"testing"
	"time"
)

func TestAnnouncementsLifecycleAndWindow(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "billing")
	s := NewStore(dir, "announcement-test-secret", 100)
	if _, err := s.CreateAnnouncement("admin", "", "body", nil, nil); err != ErrInvalidAnnouncement {
		t.Fatalf("空标题应拒绝，实际 %v", err)
	}
	now := time.Now()
	future := now.Add(time.Hour)
	past := now.Add(-time.Hour)
	expires := now.Add(time.Hour)
	active, err := s.CreateAnnouncement("ops", "系统维护", "今晚 23:00 维护", nil, &expires)
	if err != nil {
		t.Fatalf("创建公告失败：%v", err)
	}
	if _, err := s.CreateAnnouncement("ops", "未来公告", "future", &future, nil); err != nil {
		t.Fatalf("创建未来公告失败：%v", err)
	}
	if _, err := s.CreateAnnouncement("ops", "过期公告", "past", &past, &past); err != ErrInvalidAnnouncement {
		t.Fatalf("结束早于开始应拒绝，实际 %v", err)
	}
	_, _ = s.CreateAnnouncement("ops", "已过期", "past", nil, &past)
	if _, err := s.CreateAnnouncement("ops", "反序", "x", &now, &past); err != ErrInvalidAnnouncement {
		t.Fatalf("时间反序应拒绝，实际 %v", err)
	}
	got := s.ActiveAnnouncements(now)
	if len(got) != 1 || got[0].ID != active.ID {
		t.Fatalf("仅应返回生效公告，实际 %+v", got)
	}
	if len(s.ListAnnouncements()) != 3 {
		t.Fatalf("全部公告应为 3 条，实际 %d", len(s.ListAnnouncements()))
	}
	// 过期后不再生效。
	if again := s.ActiveAnnouncements(now.Add(2 * time.Hour)); len(again) != 1 || again[0].Title != "未来公告" {
		t.Fatalf("未来公告在生效时间后应变为生效，实际 %+v", again)
	}
	// 重新加载持久化数据。
	s2 := NewStore(dir, "announcement-test-secret", 100)
	if len(s2.ListAnnouncements()) != 3 {
		t.Fatalf("重启后公告应保留 3 条，实际 %d", len(s2.ListAnnouncements()))
	}
	if !s2.DeleteAnnouncement(active.ID) || s2.DeleteAnnouncement(active.ID) {
		t.Errorf("删除公告应返回 true 且仅一次")
	}
}
