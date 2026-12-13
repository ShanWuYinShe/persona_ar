package api

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
)

func RegisterAuthRoutes(rg *gin.RouterGroup, authLimiter *chatRateLimiter) {
	group := rg.Group("/auth")
	{
		group.POST("/register", authLimiter.handler(), handleRegister)
		group.POST("/login", authLimiter.handler(), handleLogin)
		group.GET("/me", requireLoginMiddleware(), handleMe)
		group.POST("/redeem", requireLoginMiddleware(), handleRedeem)
	}
}

type authCredentialRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func handleRegister(c *gin.Context) {
	var req authCredentialRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_request", "detail": "请求参数不合法"})
		return
	}
	acc, token, err := billing.DefaultStore.Register(req.Username, req.Password)
	if err != nil {
		if errors.Is(err, billing.ErrUsernameTaken) {
			c.JSON(http.StatusConflict, gin.H{"code": "username_taken", "detail": "用户名已存在"})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_request", "detail": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"token": token, "account": acc.Public()})
}

func handleLogin(c *gin.Context) {
	var req authCredentialRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_request", "detail": "请求参数不合法"})
		return
	}
	acc, token, err := billing.DefaultStore.Authenticate(req.Username, req.Password)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"code": "invalid_credentials", "detail": "用户名或密码不正确"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"token": token, "account": acc.Public()})
}

func handleMe(c *gin.Context) {
	accountID := c.GetString("account_id")
	acc, ok := billing.DefaultStore.AccountByID(accountID)
	if !ok {
		writeLoginRequired(c)
		return
	}
	calls, costFen := billing.DefaultStore.UsageToday(accountID)
	c.JSON(http.StatusOK, gin.H{
		"account": acc.Public(),
		"usage": gin.H{
			"today_calls":    calls,
			"today_cost_fen": costFen,
		},
	})
}

func handleRedeem(c *gin.Context) {
	var req struct {
		Code string `json:"code"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_code", "detail": "兑换码无效"})
		return
	}
	balance, err := billing.DefaultStore.Redeem(c.GetString("account_id"), req.Code)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_code", "detail": "兑换码无效或已被使用"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"balance_fen": balance})
}
