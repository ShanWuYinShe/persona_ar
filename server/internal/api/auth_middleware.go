package api

import (
	"errors"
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

// resolveAccountTokenFull 校验 token 并区分失败类型：空=通过，login_required/token_revoked/account_banned 为拒绝原因码。
func resolveAccountTokenFull(token string) (*billing.Account, string) {
	if strings.TrimSpace(token) == "" {
		return nil, "login_required"
	}
	acc, err := billing.DefaultStore.VerifyToken(token)
	if err != nil {
		if errors.Is(err, billing.ErrTokenRevoked) {
			return nil, "token_revoked"
		}
		return nil, "login_required"
	}
	if acc.Banned {
		return nil, "account_banned"
	}
	return acc, ""
}

func resolveAccountToken(token string) (*billing.Account, bool) {
	acc, code := resolveAccountTokenFull(token)
	return acc, code == ""
}

func resolveRequestAccount(c *gin.Context) (*billing.Account, string) {
	return resolveAccountTokenFull(bearerToken(c))
}

func writeLoginRequired(c *gin.Context) {
	c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"code": "login_required", "detail": "请先登录"})
}

func writeAuthReject(c *gin.Context, code string) {
	switch code {
	case "token_revoked":
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"code": "token_revoked", "detail": "登录凭证已失效，请重新登录"})
	case "account_banned":
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"code": "account_banned", "detail": "账号已被封禁"})
	default:
		writeLoginRequired(c)
	}
}

func writeInsufficientBalance(c *gin.Context, balanceFen int64) {
	c.Header("X-Balance-Fen", strconv.FormatInt(balanceFen, 10))
	c.AbortWithStatusJSON(http.StatusPaymentRequired, gin.H{"code": "insufficient_balance", "balance_fen": balanceFen, "detail": "余额不足"})
}

func requireLoginMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		acc, code := resolveRequestAccount(c)
		if code != "" {
			writeAuthReject(c, code)
			return
		}
		c.Set("account_id", acc.ID)
		c.Request = c.Request.WithContext(billing.WithAccountID(c.Request.Context(), acc.ID))
		c.Next()
	}
}

func billingGateMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		acc, code := resolveRequestAccount(c)
		if code != "" {
			writeAuthReject(c, code)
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
