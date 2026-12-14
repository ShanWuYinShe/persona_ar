package api

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
)

func RegisterMembershipRoutes(rg *gin.RouterGroup) {
	group := rg.Group("/membership")
	{
		group.GET("", requireLoginMiddleware(), handleMembership)
		group.POST("/purchase", requireLoginMiddleware(), handlePurchaseMembership)
	}
}

func handleMembership(c *gin.Context) {
	acc, ok := billing.DefaultStore.AccountByID(c.GetString("account_id"))
	if !ok {
		writeLoginRequired(c)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"membership": billing.MembershipInfoFor(acc),
		"plans":      billing.MembershipPlans(),
	})
}

func handlePurchaseMembership(c *gin.Context) {
	var req struct {
		PlanID string `json:"plan_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_request", "detail": "请求参数不合法"})
		return
	}
	acc, err := billing.DefaultStore.PurchaseMembership(c.GetString("account_id"), req.PlanID)
	if err != nil {
		switch {
		case errors.Is(err, billing.ErrInvalidMembershipPlan):
			c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_plan", "detail": "会员套餐不存在"})
		case errors.Is(err, billing.ErrInsufficientBalance):
			balance, _ := billing.DefaultStore.Balance(c.GetString("account_id"))
			c.JSON(http.StatusPaymentRequired, gin.H{"code": "insufficient_balance", "detail": "余额不足", "balance_fen": balance})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"code": "internal_error", "detail": "开通失败"})
		}
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"membership":  billing.MembershipInfoFor(acc),
		"balance_fen": acc.BalanceFen,
	})
}
