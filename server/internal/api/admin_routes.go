package api

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
	"github.com/ShanWuYinShe/persona_ar/server/internal/pay"
)

func adminAuthorized(c *gin.Context) bool {
	want := ""
	if config.Settings != nil {
		want = config.Settings.AdminToken
	}
	if strings.TrimSpace(want) == "" {
		c.JSON(http.StatusServiceUnavailable, gin.H{"code": "admin_not_configured", "detail": "管理接口未配置"})
		return false
	}
	got := c.GetHeader("X-Admin-Token")
	if subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
		c.JSON(http.StatusUnauthorized, gin.H{"code": "admin_required", "detail": "管理员凭证无效"})
		return false
	}
	return true
}

func RegisterAdminRoutes(rg *gin.RouterGroup, svc *pay.Service) {
	group := rg.Group("/admin")
	{
		group.GET("/summary", func(c *gin.Context) { handleAdminSummary(c, svc) })
		group.POST("/ban", handleAdminBan)
		group.GET("/users", handleAdminUsers)
		group.POST("/topup", handleAdminTopup)
		group.POST("/codes", handleAdminCodes)
		group.POST("/balance", handleAdminBalance)
		group.GET("/ledger", handleAdminLedger)
	}
}

func parseLimitQuery(c *gin.Context, def int) int {
	raw := strings.TrimSpace(c.Query("limit"))
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return def
	}
	return n
}

func handleAdminUsers(c *gin.Context) {
	if !adminAuthorized(c) {
		return
	}
	users := billing.DefaultStore.ListUsers(parseLimitQuery(c, 50))
	c.JSON(http.StatusOK, gin.H{"users": users})
}

func handleAdminTopup(c *gin.Context) {
	if !adminAuthorized(c) {
		return
	}
	var req struct {
		Username  string `json:"username"`
		AmountFen int64  `json:"amount_fen"`
		Note      string `json:"note"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_request", "detail": "请求参数不合法"})
		return
	}
	acc, err := billing.DefaultStore.TopUp(req.Username, req.AmountFen, req.Note)
	if err != nil {
		writeAdminStoreError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok", "account": acc.Public()})
}

func handleAdminCodes(c *gin.Context) {
	if !adminAuthorized(c) {
		return
	}
	var req struct {
		AmountFen int64 `json:"amount_fen"`
		Count     int   `json:"count"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_request", "detail": "请求参数不合法"})
		return
	}
	codes, err := billing.DefaultStore.CreateCodes(req.AmountFen, req.Count)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_request", "detail": "amount_fen/count 不合法"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"codes": codes, "amount_fen": req.AmountFen})
}

func handleAdminBalance(c *gin.Context) {
	if !adminAuthorized(c) {
		return
	}
	var req struct {
		Username   string `json:"username"`
		BalanceFen int64  `json:"balance_fen"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_request", "detail": "请求参数不合法"})
		return
	}
	acc, err := billing.DefaultStore.SetBalance(req.Username, req.BalanceFen)
	if err != nil {
		writeAdminStoreError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok", "account": acc.Public()})
}

func handleAdminLedger(c *gin.Context) {
	if !adminAuthorized(c) {
		return
	}
	entries := billing.DefaultStore.LedgerByUsername(strings.TrimSpace(c.Query("username")), parseLimitQuery(c, 100))
	c.JSON(http.StatusOK, gin.H{"entries": entries})
}

func writeAdminStoreError(c *gin.Context, err error) {
	if errors.Is(err, billing.ErrUserNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"code": "user_not_found", "detail": "用户不存在"})
		return
	}
	c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_request", "detail": "金额不合法"})
}

func handleAdminSummary(c *gin.Context, svc *pay.Service) {
	if !adminAuthorized(c) {
		return
	}
	users, totalBalanceFen, revenueFen := billing.DefaultStore.SummaryStats()
	paidOrders := 0
	if svc != nil {
		paidOrders = svc.PaidOrdersCount()
	}
	c.JSON(http.StatusOK, gin.H{
		"users":             users,
		"total_balance_fen": totalBalanceFen,
		"paid_orders":       paidOrders,
		"revenue_fen":       revenueFen,
	})
}

func handleAdminBan(c *gin.Context) {
	if !adminAuthorized(c) {
		return
	}
	var req struct {
		Username string `json:"username"`
		Banned   *bool  `json:"banned"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Banned == nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_request", "detail": "需传 username 与 banned"})
		return
	}
	acc, err := billing.DefaultStore.SetBanned(req.Username, *req.Banned)
	if err != nil {
		writeAdminStoreError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok", "account": acc.Public()})
}
