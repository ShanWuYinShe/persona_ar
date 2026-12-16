package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
)

// handleActiveAnnouncements 公开：当前生效的公告（最多 5 条，新建在前）。
func handleActiveAnnouncements(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"announcements": billing.DefaultStore.ActiveAnnouncements(time.Now())})
}

func handleAdminAnnouncements(c *gin.Context) {
	if !adminAuthorized(c) {
		return
	}
	c.JSON(http.StatusOK, gin.H{"announcements": billing.DefaultStore.ListAnnouncements()})
}

func handleAdminCreateAnnouncement(c *gin.Context) {
	if !adminAuthorized(c) {
		return
	}
	var req struct {
		Title    string `json:"title"`
		Body     string `json:"body"`
		StartsAt string `json:"starts_at"`
		EndsAt   string `json:"ends_at"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_request", "detail": "请求参数不合法"})
		return
	}
	parseTime := func(raw string) (*time.Time, bool) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return nil, true
		}
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return nil, false
		}
		return &t, true
	}
	startsAt, ok1 := parseTime(req.StartsAt)
	endsAt, ok2 := parseTime(req.EndsAt)
	if !ok1 || !ok2 {
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_time", "detail": "时间需为 RFC3339（如 2026-12-16T09:00:00+08:00）"})
		return
	}
	a, err := billing.DefaultStore.CreateAnnouncement(adminActor(c), req.Title, req.Body, startsAt, endsAt)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_announcement", "detail": err.Error()})
		return
	}
	auditAdmin(c, "create_announcement", a.ID, a.Title)
	c.JSON(http.StatusOK, gin.H{"announcement": a})
}

func handleAdminDeleteAnnouncement(c *gin.Context) {
	if !adminAuthorized(c) {
		return
	}
	id := c.Param("id")
	if !billing.DefaultStore.DeleteAnnouncement(id) {
		c.JSON(http.StatusNotFound, gin.H{"code": "not_found", "detail": "公告不存在"})
		return
	}
	auditAdmin(c, "delete_announcement", id, "")
	c.JSON(http.StatusOK, gin.H{"status": "deleted"})
}
