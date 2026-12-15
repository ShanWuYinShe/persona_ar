package api

import (
	"errors"
	"net/http"
	"time"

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
		group.POST("/password", requireLoginMiddleware(), handleChangePassword)
		group.POST("/logout", requireLoginMiddleware(), handleLogout)
		group.POST("/checkin", requireLoginMiddleware(), handleCheckin)
		group.GET("/export", requireLoginMiddleware(), handleExportAccount)
		group.DELETE("/account", requireLoginMiddleware(), handleDeleteAccount)
	}
	billingGroup := rg.Group("/billing")
	{
		billingGroup.GET("/ledger", requireLoginMiddleware(), handleBillingLedger)
	}
}

type authCredentialRequest struct {
	Username   string `json:"username"`
	Password   string `json:"password"`
	InviteCode string `json:"invite_code"`
}

func handleRegister(c *gin.Context) {
	var req authCredentialRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_request", "detail": "请求参数不合法"})
		return
	}
	acc, token, err := billing.DefaultStore.RegisterWithInvite(req.Username, req.Password, req.InviteCode)
	if err != nil {
		if errors.Is(err, billing.ErrInvalidInviteCode) {
			c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_invite_code", "detail": "邀请码无效"})
			return
		}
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
		if errors.Is(err, billing.ErrAccountBanned) {
			c.JSON(http.StatusForbidden, gin.H{"code": "account_banned", "detail": "账号已被封禁"})
			return
		}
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
	checkedToday, streak, todayAmount := billing.DefaultStore.CheckinStreak(accountID)
	c.JSON(http.StatusOK, gin.H{
		"account": acc.Public(),
		"usage": gin.H{
			"today_calls":    calls,
			"today_cost_fen": costFen,
		},
		"checkin": gin.H{
			"checked_in_today": checkedToday,
			"amount_fen":       todayAmount,
			"streak":           streak,
		},
		"membership": billing.MembershipInfoFor(acc),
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

func handleChangePassword(c *gin.Context) {
	var req struct {
		OldPassword string `json:"old_password"`
		NewPassword string `json:"new_password"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_request", "detail": "请求参数不合法"})
		return
	}
	accountID := c.GetString("account_id")
	token, err := billing.DefaultStore.ChangePassword(accountID, req.OldPassword, req.NewPassword)
	if err != nil {
		switch {
		case errors.Is(err, billing.ErrInvalidCredentials):
			c.JSON(http.StatusUnauthorized, gin.H{"code": "invalid_credentials", "detail": "旧密码不正确"})
		case errors.Is(err, billing.ErrAccountBanned):
			c.JSON(http.StatusForbidden, gin.H{"code": "account_banned", "detail": "账号已被封禁"})
		default:
			c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_request", "detail": "新密码需为 8-64 位且不能与旧密码相同"})
		}
		return
	}
	acc, _ := billing.DefaultStore.AccountByID(accountID)
	c.JSON(http.StatusOK, gin.H{"token": token, "account": acc.Public()})
}

func handleLogout(c *gin.Context) {
	if err := billing.DefaultStore.BumpTokenVersion(c.GetString("account_id")); err != nil {
		writeLoginRequired(c)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func handleCheckin(c *gin.Context) {
	result, err := billing.DefaultStore.Checkin(c.GetString("account_id"))
	if err != nil {
		if errors.Is(err, billing.ErrAlreadyCheckedIn) && result != nil {
			c.JSON(http.StatusConflict, gin.H{
				"code":        "already_checked_in",
				"balance_fen": result.BalanceFen,
				"streak":      result.Streak,
				"amount_fen":  int64(0),
				"checkin":     gin.H{"checked_in_today": true, "amount_fen": int64(0), "streak": result.Streak},
			})
			return
		}
		if errors.Is(err, billing.ErrAccountBanned) {
			c.JSON(http.StatusForbidden, gin.H{"code": "account_banned", "detail": "账号已被封禁"})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_request", "detail": "签到失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"balance_fen": result.BalanceFen,
		"amount_fen":  result.AmountFen,
		"streak":      result.Streak,
		"checkin":     gin.H{"checked_in_today": true, "amount_fen": result.AmountFen, "streak": result.Streak},
	})
}

type billingLedgerView struct {
	TS               time.Time `json:"ts"`
	Type             string    `json:"type"`
	DeltaFen         int64     `json:"delta_fen"`
	CostFen          int64     `json:"cost_fen"`
	Model            string    `json:"model,omitempty"`
	PromptTokens     int       `json:"prompt_tokens"`
	CompletionTokens int       `json:"completion_tokens"`
	BalanceAfter     int64     `json:"balance_after"`
	Note             string    `json:"note,omitempty"`
	DiscountPercent  int       `json:"discount_percent,omitempty"`
}

func handleBillingLedger(c *gin.Context) {
	var before *time.Time
	if raw := c.Query("before"); raw != "" {
		t, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_request", "detail": "before 需为 RFC3339 时间"})
			return
		}
		before = &t
	}
	limit := parseLimitQuery(c, 50)
	entries, hasMore := billing.DefaultStore.LedgerForAccount(c.GetString("account_id"), c.Query("type"), before, limit)
	views := make([]billingLedgerView, 0, len(entries))
	for _, e := range entries {
		views = append(views, billingLedgerView{TS: e.TS, Type: e.Type, DeltaFen: e.DeltaFen, CostFen: e.CostFen, Model: e.Model, PromptTokens: e.PromptTokens, CompletionTokens: e.CompletionTokens, BalanceAfter: e.BalanceAfter, Note: e.Note, DiscountPercent: e.DiscountPercent})
	}
	c.JSON(http.StatusOK, gin.H{"entries": views, "has_more": hasMore})
}
