package api

import (
	"crypto/subtle"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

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
		group.POST("/refund", func(c *gin.Context) { handleAdminRefund(c, svc) })
		group.POST("/membership", handleAdminMembership)
		group.GET("/refunds", func(c *gin.Context) { handleAdminRefunds(c, svc) })
		group.GET("/reconciliation", func(c *gin.Context) { handleAdminReconciliation(c, svc) })
		group.GET("/orders/:order_id", func(c *gin.Context) { handleAdminGetOrder(c, svc) })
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

func handleAdminRefund(c *gin.Context, svc *pay.Service) {
	if !adminAuthorized(c) {
		return
	}
	var req struct {
		OrderID   string `json:"order_id"`
		AmountFen *int64 `json:"amount_fen"`
		Reason    string `json:"reason"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.OrderID) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_request", "detail": "需传 order_id"})
		return
	}
	hasAmount := req.AmountFen != nil
	var amount int64
	if hasAmount {
		amount = *req.AmountFen
	}
	result, err := svc.CreateRefund(c.Request.Context(), req.OrderID, amount, hasAmount, req.Reason)
	if err != nil {
		writeAdminRefundError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"refund_no":   result.RefundNo,
		"order_id":    result.OrderID,
		"amount_fen":  result.AmountFen,
		"status":      result.Status,
		"balance_fen": result.BalanceFen,
	})
}

func writeAdminRefundError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, pay.ErrOrderNotFound):
		c.JSON(http.StatusNotFound, gin.H{"code": "order_not_found", "detail": "订单不存在"})
	case errors.Is(err, pay.ErrAlreadyRefunded):
		c.JSON(http.StatusConflict, gin.H{"code": "already_refunded", "detail": "订单已全额退款"})
	case errors.Is(err, pay.ErrRefundInProgress):
		c.JSON(http.StatusConflict, gin.H{"code": "refund_in_progress", "detail": "已有退款处理中"})
	case errors.Is(err, pay.ErrInsufficientBalanceForRefund):
		c.JSON(http.StatusConflict, gin.H{"code": "insufficient_balance_for_refund", "detail": "账号余额不足以退款"})
	case errors.Is(err, pay.ErrInvalidAmount):
		c.JSON(http.StatusConflict, gin.H{"code": "invalid_amount", "detail": "退款金额不合法"})
	case errors.Is(err, pay.ErrOrderNotPending):
		c.JSON(http.StatusConflict, gin.H{"code": "order_not_paid", "detail": "订单不在已支付状态"})
	case errors.Is(err, pay.ErrProviderUnavailable):
		c.JSON(http.StatusServiceUnavailable, gin.H{"code": "provider_unavailable", "detail": "支付渠道未配置"})
	case errors.Is(err, pay.ErrUnknownProvider):
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_provider", "detail": "未知支付渠道"})
	default:
		log.Printf("[pay][warn] 管理退款失败: %v", err)
		c.JSON(http.StatusBadGateway, gin.H{"code": "provider_error", "detail": "渠道退款失败"})
	}
}

func handleAdminRefunds(c *gin.Context, svc *pay.Service) {
	if !adminAuthorized(c) {
		return
	}
	items := svc.ListRefunds(parseLimitQuery(c, 50))
	views := make([]gin.H, 0, len(items))
	for _, it := range items {
		username := ""
		if acc, ok := billing.DefaultStore.AccountByID(it.AccountID); ok {
			username = acc.Username
		}
		views = append(views, gin.H{
			"order_id": it.OrderID, "username": username, "account_id": it.AccountID,
			"provider": it.Provider, "refund_no": it.RefundNo, "amount_fen": it.AmountFen,
			"status": it.Status, "reason": it.Reason, "failure_reason": it.FailureReason,
			"provider_refund_no": it.ProviderRefundNo, "created_at": it.CreatedAt, "finished_at": it.FinishedAt,
		})
	}
	c.JSON(http.StatusOK, gin.H{"refunds": views})
}

func handleAdminGetOrder(c *gin.Context, svc *pay.Service) {
	if !adminAuthorized(c) {
		return
	}
	order, ok := svc.GetOrderAny(c.Param("order_id"))
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"code": "order_not_found", "detail": "订单不存在"})
		return
	}
	c.JSON(http.StatusOK, order)
}

func shanghaiDayForRecon(t time.Time) string {
	return t.In(time.FixedZone("Asia/Shanghai", 8*3600)).Format("2006-01-02")
}

// handleAdminReconciliation 按订单（paid_at/退款完成日）与 ledger（payment_recharge/payment_refund）当日汇总比对，差异列入 mismatches。
func handleAdminReconciliation(c *gin.Context, svc *pay.Service) {
	if !adminAuthorized(c) {
		return
	}
	date := strings.TrimSpace(c.Query("date"))
	if date == "" {
		date = shanghaiDayForRecon(time.Now())
	}
	if _, err := time.Parse("2006-01-02", date); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_request", "detail": "date 需为 YYYY-MM-DD"})
		return
	}
	recon := svc.Reconciliation(date)
	ledgerPayment, ledgerRefund := billing.DefaultStore.LedgerDaySums(date)
	mismatches := computeReconMismatches(svc, date)
	c.JSON(http.StatusOK, gin.H{
		"date":                recon.Date,
		"paid_orders":         recon.PaidOrders,
		"refunded_orders":     recon.RefundedOrders,
		"paid_amount_fen":     recon.PaidAmountFen,
		"refunded_amount_fen": recon.RefundedAmountFen,
		"net_amount_fen":      recon.NetAmountFen,
		"ledger_payment_fen":  ledgerPayment,
		"ledger_refund_fen":   ledgerRefund,
		"legacy_mismatch":     len(mismatches) > 0,
		"mismatches":          mismatches,
	})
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
		"members_active":    billing.DefaultStore.ActiveMembers(),
	})
}

func handleAdminMembership(c *gin.Context) {
	if !adminAuthorized(c) {
		return
	}
	var req struct {
		Username string `json:"username"`
		Days     int    `json:"days"`
		Note     string `json:"note"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_request", "detail": "请求参数不合法"})
		return
	}
	acc, err := billing.DefaultStore.GrantMembership(req.Username, req.Days, req.Note)
	if err != nil {
		writeAdminStoreError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok", "account": acc.Public(), "membership": billing.MembershipInfoFor(acc)})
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

func computeReconMismatches(svc *pay.Service, date string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		if s == "" || seen[s] {
			return
		}
		seen[s] = true
		out = append(out, s)
	}
	paymentNotes := map[string]bool{}
	for _, n := range billing.DefaultStore.LedgerNotesOnDay(billing.LedgerPaymentRecharge, date) {
		paymentNotes[n] = true
	}
	refundNotes := map[string]bool{}
	for _, n := range billing.DefaultStore.LedgerNotesOnDay(billing.LedgerPaymentRefund, date) {
		refundNotes[n] = true
	}
	expectedPaymentNotes := map[string]bool{}
	expectedRefundNotes := map[string]bool{}
	for _, o := range svc.AllOrders() {
		if o.PaidAt != nil && shanghaiDayForRecon(*o.PaidAt) == date {
			expectedKey := o.Provider + ":" + o.ProviderTradeNo
			expectedPaymentNotes[expectedKey] = true
			if !paymentNotes[expectedKey] {
				add(o.ID)
			}
		}
		for _, r := range o.Refunds {
			if r.Status == pay.RefundSuccess && r.FinishedAt != nil && shanghaiDayForRecon(*r.FinishedAt) == date {
				expectedKey := o.Provider + ":" + r.ProviderRefundNo + ":" + r.RefundNo
				expectedRefundNotes[expectedKey] = true
				if !refundNotes[expectedKey] {
					add(o.ID)
				}
			}
		}
	}
	for note := range paymentNotes {
		if !expectedPaymentNotes[note] {
			add(note)
		}
	}
	for note := range refundNotes {
		if !expectedRefundNotes[note] {
			add(note)
		}
	}
	if out == nil {
		out = []string{}
	}
	return out
}
