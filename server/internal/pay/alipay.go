package pay

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"log"
	"net/url"
	"time"
)

// AlipayConfig 支付宝手机网站支付配置（密钥只从文件路径读取）。
type AlipayConfig struct {
	AppID          string
	PrivateKeyPath string
	PublicKeyPath  string
	NotifyURL      string
	Gateway        string
	ReturnURL      string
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
