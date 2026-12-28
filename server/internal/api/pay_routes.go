package api

import (
	"errors"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
	"github.com/ShanWuYinShe/persona_ar/server/internal/pay"
)

func billingDataDir() string {
	if config.Settings != nil && config.Settings.BillingDir != "" {
		return config.Settings.BillingDir
	}
	cwd, _ := os.Getwd()
	return filepath.Join(cwd, "data", "billing")
}

// newPayService 按当前配置装配支付服务（渠道密钥只从文件路径读取，未配置的渠道 enabled=false）。
func newPayService() *pay.Service {
	cfg := config.Settings
	var wechatCfg pay.WechatConfig
	var alipayCfg pay.AlipayConfig
	mockEnabled := false
	var ttl time.Duration
	if cfg != nil {
		wechatCfg = pay.WechatConfig{
			AppID: cfg.WechatPayAppID, MchID: cfg.WechatPayMchID, SerialNo: cfg.WechatPaySerialNo,
			PrivateKeyPath: cfg.WechatPayPrivateKeyPath, APIV3Key: cfg.WechatPayAPIv3Key,
			PlatformPublicKeyPath: cfg.WechatPayPlatformPublicKeyPath, PlatformPublicKeyPEM: cfg.WechatPayPlatformPublicKey,
			NotifyURL: cfg.WechatPayNotifyURL, RefundNotifyURL: cfg.WechatPayRefundNotifyURL, APIBase: cfg.WechatPayAPIBase,
		}
		alipayCfg = pay.AlipayConfig{
			AppID: cfg.AlipayAppID, PrivateKeyPath: cfg.AlipayPrivateKeyPath, PublicKeyPath: cfg.AlipayPublicKeyPath,
			NotifyURL: cfg.AlipayNotifyURL, Gateway: cfg.AlipayGateway, ReturnURL: cfg.AlipayReturnURL, RefundNotifyURL: cfg.AlipayRefundNotifyURL,
		}
		mockEnabled = cfg.PayMockEnabled
		ttl = time.Duration(cfg.PayOrderTTLSeconds) * time.Second
	}
	providers := []pay.Provider{
		pay.NewWechatProvider(wechatCfg),
		pay.NewAlipayProvider(alipayCfg),
		&pay.MockProvider{EnabledFlag: mockEnabled},
	}
	credit := func(accountID string, amountFen int64, note string) (int64, error) {
		return billing.DefaultStore.CreditByAccountID(accountID, amountFen, billing.LedgerPaymentRecharge, note)
	}
	var store pay.Backend
	if shared, ok := billing.DefaultStore.(pay.Backend); ok {
		store = shared
	} else {
		payDir := billingDataDir()
		if billing.DefaultStore != nil {
			payDir = billing.DefaultStore.Dir()
		}
		store = pay.NewStore(payDir)
	}
	svc := pay.NewService(store, credit, providers, ttl)
	svc.EnableAtomicSettlement()
	svc.SetDebitFunc(func(accountID string, amountFen int64, note string) (int64, error) {
		return billing.DefaultStore.DebitByAccountID(accountID, amountFen, billing.LedgerPaymentRefund, note)
	})
	svc.SetBalanceFunc(func(accountID string) (int64, bool) {
		return billing.DefaultStore.Balance(accountID)
	})
	return svc
}

func RegisterPayRoutes(rg *gin.RouterGroup, svc *pay.Service) {
	orderLimiter := newChatRateLimiterWithScope("pay-order", 5, 5)
	orderLimiter.label = "支付下单限流"
	group := rg.Group("/pay")
	{
		group.GET("/providers", requireLoginMiddleware(), func(c *gin.Context) { handlePayProviders(c, svc) })
		group.POST("/orders", requireLoginMiddleware(), func(c *gin.Context) { handleCreatePayOrder(c, svc, orderLimiter) })
		group.GET("/orders/:order_id", requireLoginMiddleware(), func(c *gin.Context) { handleGetPayOrder(c, svc) })
		group.POST("/mock/:order_id/pay", requireLoginMiddleware(), func(c *gin.Context) { handleMockPay(c, svc) })
		group.POST("/notify/wechat", func(c *gin.Context) { handleWechatNotify(c, svc) })
		group.POST("/notify/wechat/refund", func(c *gin.Context) { handleWechatRefundNotify(c, svc) })
		group.POST("/notify/alipay", func(c *gin.Context) { handleAlipayNotify(c, svc) })
	}
}

func handlePayProviders(c *gin.Context, svc *pay.Service) {
	c.JSON(http.StatusOK, gin.H{
		"providers": svc.Providers(),
		"presets":   pay.PresetAmounts,
		"min_fen":   pay.MinAmountFen,
		"max_fen":   pay.MaxAmountFen,
	})
}

func handleCreatePayOrder(c *gin.Context, svc *pay.Service, limiter *chatRateLimiter) {
	var req struct {
		Provider  string `json:"provider"`
		AmountFen int64  `json:"amount_fen"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_request", "detail": "请求参数不合法"})
		return
	}
	accountID := c.GetString("account_id")
	allowed, retryAfter := limiter.take(accountID, time.Now())
	if !allowed {
		sec := int(math.Ceil(retryAfter.Seconds()))
		if sec < 1 {
			sec = 1
		}
		c.Header("Retry-After", strconv.Itoa(sec))
		c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"code": "rate_limited", "detail": "下单过于频繁"})
		return
	}
	order, err := svc.CreateOrder(c.Request.Context(), accountID, req.Provider, req.AmountFen, c.ClientIP())
	if err != nil {
		writePayCreateError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{
		"order_id":   order.ID,
		"provider":   order.Provider,
		"amount_fen": order.AmountFen,
		"status":     order.Status,
		"pay_url":    order.PayURL,
	})
}

func writePayCreateError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, pay.ErrInvalidAmount):
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_amount", "detail": "金额需在 100..100000 分之间"})
	case errors.Is(err, pay.ErrUnknownProvider):
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_provider", "detail": "未知支付渠道"})
	case errors.Is(err, pay.ErrProviderUnavailable):
		c.JSON(http.StatusServiceUnavailable, gin.H{"code": "provider_unavailable", "detail": "支付渠道未配置"})
	default:
		log.Printf("[pay][warn] 下单失败: %v", err)
		c.JSON(http.StatusBadGateway, gin.H{"code": "provider_error", "detail": "支付渠道下单失败"})
	}
}

func handleGetPayOrder(c *gin.Context, svc *pay.Service) {
	order, err := svc.GetOwnOrder(c.Param("order_id"), c.GetString("account_id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": "order_not_found", "detail": "订单不存在"})
		return
	}
	c.JSON(http.StatusOK, order)
}

func handleMockPay(c *gin.Context, svc *pay.Service) {
	order, _, err := svc.HandleMockPay(c.Param("order_id"), c.GetString("account_id"))
	if err != nil {
		writePayOrderError(c, err)
		return
	}
	c.JSON(http.StatusOK, order)
}

func writePayOrderError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, pay.ErrOrderNotFound):
		c.JSON(http.StatusNotFound, gin.H{"code": "order_not_found", "detail": "订单不存在"})
	case errors.Is(err, pay.ErrOrderExpired):
		c.JSON(http.StatusBadRequest, gin.H{"code": "order_expired", "detail": "订单已过期"})
	case errors.Is(err, pay.ErrOrderNotPending):
		c.JSON(http.StatusBadRequest, gin.H{"code": "order_not_pending", "detail": "订单不在待支付状态"})
	case errors.Is(err, pay.ErrUnknownProvider):
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_provider", "detail": "该订单不是模拟渠道订单"})
	default:
		log.Printf("[pay][warn] mock 确认失败: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"code": "pay_confirm_failed", "detail": "确认支付失败"})
	}
}

func handleWechatNotify(c *gin.Context, svc *pay.Service) {
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "FAIL", "message": "读取报文失败"})
		return
	}
	headers := map[string]string{
		"Wechatpay-Timestamp": c.GetHeader("Wechatpay-Timestamp"),
		"Wechatpay-Nonce":     c.GetHeader("Wechatpay-Nonce"),
		"Wechatpay-Signature": c.GetHeader("Wechatpay-Signature"),
		"Wechatpay-Serial":    c.GetHeader("Wechatpay-Serial"),
	}
	if err := svc.HandleWechatNotify(headers, body); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, pay.ErrProviderUnavailable) {
			status = http.StatusServiceUnavailable
		} else {
			log.Printf("[pay][warn] 微信回调拒绝: %v", err)
		}
		c.JSON(status, gin.H{"code": "FAIL", "message": "处理失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": "SUCCESS", "message": "成功"})
}

func handleWechatRefundNotify(c *gin.Context, svc *pay.Service) {
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "FAIL", "message": "读取报文失败"})
		return
	}
	headers := map[string]string{
		"Wechatpay-Timestamp": c.GetHeader("Wechatpay-Timestamp"),
		"Wechatpay-Nonce":     c.GetHeader("Wechatpay-Nonce"),
		"Wechatpay-Signature": c.GetHeader("Wechatpay-Signature"),
		"Wechatpay-Serial":    c.GetHeader("Wechatpay-Serial"),
	}
	if err := svc.HandleWechatRefundNotify(headers, body); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, pay.ErrProviderUnavailable) {
			status = http.StatusServiceUnavailable
		} else {
			log.Printf("[pay][warn] 微信退款回调拒绝: %v", err)
		}
		c.JSON(status, gin.H{"code": "FAIL", "message": "处理失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": "SUCCESS", "message": "成功"})
}

func handleAlipayNotify(c *gin.Context, svc *pay.Service) {
	if err := c.Request.ParseForm(); err != nil {
		c.String(http.StatusBadRequest, "failure")
		return
	}
	if err := svc.HandleAlipayNotify(c.Request.PostForm); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, pay.ErrProviderUnavailable) {
			status = http.StatusServiceUnavailable
		} else {
			log.Printf("[pay][warn] 支付宝回调拒绝: %v", err)
		}
		c.String(status, "failure")
		return
	}
	c.String(http.StatusOK, "success")
}
