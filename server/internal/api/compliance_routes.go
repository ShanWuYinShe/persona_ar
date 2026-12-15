package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
)

// handleExportAccount 导出当前登录账号的数据（账号资料、会员、签到与全部账单流水）。
func handleExportAccount(c *gin.Context) {
	accountID := c.GetString("account_id")
	acc, ok := billing.DefaultStore.AccountByID(accountID)
	if !ok {
		writeLoginRequired(c)
		return
	}
	checkedToday, streak, todayAmount := billing.DefaultStore.CheckinStreak(accountID)
	entries, _ := billing.DefaultStore.LedgerForAccount(accountID, "", nil, 1000)
	c.JSON(http.StatusOK, gin.H{
		"exported_at": time.Now().Format(time.RFC3339),
		"account":     acc.Public(),
		"membership":  billing.MembershipInfoFor(acc),
		"checkin": gin.H{
			"checked_in_today": checkedToday,
			"amount_fen":       todayAmount,
			"streak":           streak,
		},
		"ledger": entries,
	})
}

// handleDeleteAccount 注销账号：需密码确认；余额不为 0 或会员有效期内会被拒绝。
func handleDeleteAccount(c *gin.Context) {
	var req struct {
		Password string `json:"password"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Password == "" {
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_request", "detail": "请输入密码确认注销"})
		return
	}
	accountID := c.GetString("account_id")
	err := billing.DefaultStore.DeleteAccount(accountID, req.Password)
	if err != nil {
		switch {
		case errors.Is(err, billing.ErrPasswordIncorrect):
			c.JSON(http.StatusUnauthorized, gin.H{"code": "wrong_password", "detail": "密码不正确"})
		case errors.Is(err, billing.ErrBalanceNotZero):
			balance, _ := billing.DefaultStore.Balance(accountID)
			c.JSON(http.StatusConflict, gin.H{"code": "balance_not_zero", "detail": "注销前请先消费完余额或联系管理员退款", "balance_fen": balance})
		case errors.Is(err, billing.ErrActiveMembership):
			c.JSON(http.StatusConflict, gin.H{"code": "active_membership", "detail": "会员有效期内暂不可注销"})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"code": "internal_error", "detail": "注销失败"})
		}
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "deleted"})
}
