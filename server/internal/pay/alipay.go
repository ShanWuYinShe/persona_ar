package pay

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// AlipayConfig 支付宝手机网站支付配置（密钥只从文件路径读取）。
type AlipayConfig struct {
	AppID           string
	PrivateKeyPath  string
	PublicKeyPath   string
	NotifyURL       string
	Gateway         string
	ReturnURL       string
	RefundNotifyURL string
}

// AlipayProvider 支付宝手机网站支付渠道（alipay.trade.wap.pay，页面跳转接口）。
type AlipayProvider struct {
	cfg  AlipayConfig
	priv *rsa.PrivateKey
	pub  *rsa.PublicKey
}

func NewAlipayProvider(cfg AlipayConfig) *AlipayProvider {
	if cfg.Gateway == "" {
		cfg.Gateway = "https://openapi.alipay.com/gateway.do"
	}
	p := &AlipayProvider{cfg: cfg}
	if cfg.PrivateKeyPath != "" {
		if key, err := loadPrivateKey(cfg.PrivateKeyPath); err == nil {
			p.priv = key
		} else {
			log.Printf("[pay][warn] 支付宝商户私钥加载失败：%v", err)
		}
	}
	if cfg.PublicKeyPath != "" {
		if key, err := loadPublicKey(cfg.PublicKeyPath); err == nil {
			p.pub = key
		} else {
			log.Printf("[pay][warn] 支付宝公钥加载失败：%v", err)
		}
	}
	return p
}

func (p *AlipayProvider) Info() ProviderInfo {
	return ProviderInfo{ID: ProviderAlipay, Label: "支付宝", Enabled: p.Enabled()}
}

func (p *AlipayProvider) Enabled() bool {
	c := p.cfg
	return c.AppID != "" && c.NotifyURL != "" && c.Gateway != "" && p.priv != nil && p.pub != nil
}

func (p *AlipayProvider) sign(content string) (string, error) {
	hashed := sha256.Sum256([]byte(content))
	sig, err := rsa.SignPKCS1v15(rand.Reader, p.priv, crypto.SHA256, hashed[:])
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(sig), nil
}

// CreatePayURL 构造手机网站支付收银台 URL（参数签名后整串跳转）。
func (p *AlipayProvider) CreatePayURL(_ context.Context, order *Order, _ string) (string, error) {
	if !p.Enabled() {
		return "", ErrProviderUnavailable
	}
	bizContent, err := json.Marshal(map[string]interface{}{
		"out_trade_no": order.ID,
		"total_amount": fenToYuan(order.AmountFen),
		"subject":      "PersonaAR 充值",
		"product_code": "QUICK_WAP_WAY",
		"time_expire":  order.ExpiresAt.Format("2006-01-02 15:04:05"),
	})
	if err != nil {
		return "", err
	}
	params := url.Values{}
	params.Set("app_id", p.cfg.AppID)
	params.Set("method", "alipay.trade.wap.pay")
	params.Set("charset", "utf-8")
	params.Set("sign_type", "RSA2")
	params.Set("timestamp", time.Now().Format("2006-01-02 15:04:05"))
	params.Set("version", "1.0")
	params.Set("biz_content", string(bizContent))
	params.Set("notify_url", p.cfg.NotifyURL)
	if p.cfg.ReturnURL != "" {
		params.Set("return_url", p.cfg.ReturnURL)
	}
	sig, err := p.sign(signContent(params, false))
	if err != nil {
		return "", err
	}
	params.Set("sign", sig)
	return p.cfg.Gateway + "?" + params.Encode(), nil
}

// Refund 调用 alipay.trade.refund：同步响应 code=10000 且 fund_change=Y 视为成功，fund_change 非 Y 视为已退过（幂等成功路径处理）。
func (p *AlipayProvider) Refund(ctx context.Context, order *Order, rec *RefundRecord, reason string) (RefundOutcome, error) {
	if !p.Enabled() {
		return RefundOutcome{}, ErrProviderUnavailable
	}
	if strings.TrimSpace(reason) == "" {
		reason = "退款"
	}
	bizContent, err := json.Marshal(map[string]interface{}{
		"out_trade_no":   order.ID,
		"refund_amount":  fenToYuan(rec.AmountFen),
		"out_request_no": rec.RefundNo,
		"refund_reason":  reason,
	})
	if err != nil {
		return RefundOutcome{}, err
	}
	params := url.Values{}
	params.Set("app_id", p.cfg.AppID)
	params.Set("method", "alipay.trade.refund")
	params.Set("charset", "utf-8")
	params.Set("sign_type", "RSA2")
	params.Set("timestamp", time.Now().Format("2006-01-02 15:04:05"))
	params.Set("version", "1.0")
	params.Set("biz_content", string(bizContent))
	sig, err := p.sign(signContent(params, false))
	if err != nil {
		return RefundOutcome{}, err
	}
	params.Set("sign", sig)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.cfg.Gateway, strings.NewReader(params.Encode()))
	if err != nil {
		return RefundOutcome{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded;charset=utf-8")
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return RefundOutcome{}, fmt.Errorf("支付宝退款请求失败: %w", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var envelope struct {
		Resp struct {
			Code         string `json:"code"`
			Msg          string `json:"msg"`
			SubCode      string `json:"sub_code"`
			SubMsg       string `json:"sub_msg"`
			FundChange   string `json:"fund_change"`
			TradeNo      string `json:"trade_no"`
			OutRequestNo string `json:"out_request_no"`
		} `json:"alipay_trade_refund_response"`
	}
	if err := json.Unmarshal(respBody, &envelope); err != nil {
		return RefundOutcome{}, fmt.Errorf("支付宝退款响应解析失败: %w", err)
	}
	r2 := envelope.Resp
	if r2.Code != "10000" {
		msg := r2.SubMsg
		if msg == "" {
			msg = r2.Msg
		}
		return RefundOutcome{Status: RefundFailed, Message: msg}, nil
	}
	if r2.FundChange == "Y" {
		return RefundOutcome{Status: RefundSuccess, ProviderRefundNo: r2.TradeNo}, nil
	}
	return RefundOutcome{Status: "already_refunded", ProviderRefundNo: r2.TradeNo, Message: "fund_change=N"}, nil
}
