package api

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
)

func bearerToken(c *gin.Context) string {
	h := strings.TrimSpace(c.GetHeader("Authorization"))
	if h == "" {
		return strings.TrimSpace(c.Query("token"))
	}
	parts := strings.Fields(h)
	if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
		return parts[1]
	}
	if len(parts) == 1 {
		return parts[0]
	}
	return ""
}

func resolveAccountToken(token string) (*billing.Account, bool) {
	if strings.TrimSpace(token) == "" {
		return nil, false
	}
	acc, err := billing.DefaultStore.VerifyToken(token)
	if err != nil {
		return nil, false
	}
	return acc, true
}

func resolveRequestAccount(c *gin.Context) (*billing.Account, bool) {
	return resolveAccountToken(bearerToken(c))
}

func writeLoginRequired(c *gin.Context) {
	c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"code": "login_required", "detail": "请先登录"})
}

func writeInsufficientBalance(c *gin.Context, balanceFen int64) {
	c.Header("X-Balance-Fen", strconv.FormatInt(balanceFen, 10))
	c.AbortWithStatusJSON(http.StatusPaymentRequired, gin.H{"code": "insufficient_balance", "balance_fen": balanceFen, "detail": "余额不足"})
}

func requireLoginMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		acc, ok := resolveRequestAccount(c)
		if !ok {
			writeLoginRequired(c)
			return
		}
		c.Set("account_id", acc.ID)
		c.Request = c.Request.WithContext(billing.WithAccountID(c.Request.Context(), acc.ID))
		c.Next()
	}
}

func billingGateMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		acc, ok := resolveRequestAccount(c)
		if !ok {
			writeLoginRequired(c)
			return
		}
		if acc.BalanceFen <= 0 {
			writeInsufficientBalance(c, acc.BalanceFen)
			return
		}
		c.Set("account_id", acc.ID)
		c.Request = c.Request.WithContext(billing.WithAccountID(c.Request.Context(), acc.ID))
		c.Next()
	}
}
