package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func TestAnnouncementAdminCreateListAndDelete(t *testing.T) {
	r, _ := setupBillingRouter(t)
	admin := map[string]string{"X-Admin-Token": "admin-test-token"}
	future := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	w := doBillingRequest(t, r, http.MethodPost, "/api/v1/admin/announcements", `{"title":"维护通知","body":"今晚升级","starts_at":"`+future+`"}`, admin)
	if w.Code != http.StatusOK {
		t.Fatalf("发布公告应 200，实际 %d：%s", w.Code, w.Body.String())
	}
	var created struct {
		Announcement struct {
			ID string `json:"id"`
		} `json:"announcement"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	if created.Announcement.ID == "" {
		t.Fatalf("应返回公告 id：%s", w.Body.String())
	}
	// 未来公告不在公开列表。
	w = doBillingRequest(t, r, http.MethodGet, "/api/v1/announcements", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("公告列表应 200，实际 %d", w.Code)
	}
	if len(w.Body.String()) == 0 {
		t.Fatalf("公告列表不应为空响应")
	}
	// 立即生效公告：空 starts_at。
	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/admin/announcements", `{"title":"欢迎","body":"新功能上线"}`, admin)
	if w.Code != http.StatusOK {
		t.Fatalf("发布公告应 200，实际 %d：%s", w.Code, w.Body.String())
	}
	w = doBillingRequest(t, r, http.MethodGet, "/api/v1/announcements", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("公告列表应 200，实际 %d", w.Code)
	}
	if !contains(w.Body.String(), "欢迎") || contains(w.Body.String(), "维护通知") {
		t.Fatalf("公开列表应只含立即生效公告：%s", w.Body.String())
	}
	w = doBillingRequest(t, r, http.MethodDelete, "/api/v1/admin/announcements/"+created.Announcement.ID, "", admin)
	if w.Code != http.StatusOK {
		t.Fatalf("删除公告应 200，实际 %d", w.Code)
	}
	w = doBillingRequest(t, r, http.MethodGet, "/api/v1/admin/audit?limit=10", "", admin)
	if w.Code != http.StatusOK || !contains(w.Body.String(), "create_announcement") || !contains(w.Body.String(), "delete_announcement") {
		t.Fatalf("审计应记录公告发布/删除：%s", w.Body.String())
	}
}
