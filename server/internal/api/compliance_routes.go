package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
	"github.com/ShanWuYinShe/persona_ar/server/internal/persona"
)

// handleExportAccount 导出当前登录账号的数据（账号资料、会员、签到、账单流水、
// 长期记忆与各 persona 的聊天历史/好感度状态）。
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
		"ledger":      entries,
		"memories":    persona.DefaultMemoryManager.GetMemories(accountID, "", 0),
		"chat_states": persona.DefaultEngine.ExportUserStates(accountID),
	})
}

// handleDeleteAccount 注销账号：需密码确认。仍有余额或有效会员时默认拒绝，用户明确确认放弃
// （confirm_forfeit=true）后仍可注销；成功后清理该用户的长期记忆与对话状态。
func handleDeleteAccount(c *gin.Context) {
	var req struct {
		Password       string `json:"password"`
		ConfirmForfeit bool   `json:"confirm_forfeit"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Password == "" {
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_request", "detail": "请输入密码确认注销"})
		return
	}
	accountID := c.GetString("account_id")
	err := billing.DefaultStore.DeleteAccountWithForfeit(accountID, req.Password, req.ConfirmForfeit)
	if err != nil {
		switch {
		case errors.Is(err, billing.ErrPasswordIncorrect):
			c.JSON(http.StatusUnauthorized, gin.H{"code": "wrong_password", "detail": "密码不正确"})
		case errors.Is(err, billing.ErrBalanceNotZero):
			balance, _ := billing.DefaultStore.Balance(accountID)
			c.JSON(http.StatusConflict, gin.H{
				"code": "balance_not_zero", "detail": "账号仍有余额；确认放弃剩余余额后可注销",
				"balance_fen": balance, "requires_forfeit_confirmation": true,
			})
		case errors.Is(err, billing.ErrActiveMembership):
			info := billing.MembershipInfo{}
			if acc, ok := billing.DefaultStore.AccountByID(accountID); ok {
				info = billing.MembershipInfoFor(acc)
			}
			c.JSON(http.StatusConflict, gin.H{
				"code": "active_membership", "detail": "会员仍在有效期内；确认放弃未到期会员权益后可注销",
				"requires_forfeit_confirmation": true, "membership_active": info.Active, "membership_expires_at": info.ExpiresAt,
			})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"code": "internal_error", "detail": "注销失败"})
		}
		return
	}
	// 账号注销后同步清除个人数据，避免残留聊天历史/长期记忆。
	clearedMemories := persona.DefaultMemoryManager.DeleteUserMemories(accountID)
	clearedChatStates := persona.DefaultEngine.DeleteUserStates(accountID)
	c.JSON(http.StatusOK, gin.H{
		"status": "deleted", "cleared_memories": clearedMemories, "cleared_chat_states": clearedChatStates,
	})
}
