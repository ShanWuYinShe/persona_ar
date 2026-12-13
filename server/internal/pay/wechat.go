package pay

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

// WechatConfig 微信支付配置（密钥只从文件路径读取）。
type WechatConfig struct {
	AppID                 string
	MchID                 string
	SerialNo              string
	PrivateKeyPath        string
	APIV3Key              string
	PlatformPublicKeyPath string
	PlatformPublicKeyPEM  string
	NotifyURL             string
	RefundNotifyURL       string
	APIBase               string
}

// WechatProvider 微信支付 H5 渠道（POST /v3/pay/transactions/h5）。
type WechatProvider struct {
	cfg        WechatConfig
	priv       *rsa.PrivateKey
	pub        *rsa.PublicKey
	httpClient *http.Client
}

func NewWechatProvider(cfg WechatConfig) *WechatProvider {
	if cfg.APIBase == "" {
		cfg.APIBase = "https://api.mch.weixin.qq.com"
	}
	p := &WechatProvider{cfg: cfg, httpClient: &http.Client{Timeout: 15 * time.Second}}
	if cfg.PrivateKeyPath != "" {
		if key, err := loadPrivateKey(cfg.PrivateKeyPath); err == nil {
			p.priv = key
		} else {
			log.Printf("[pay][warn] 微信支付商户私钥加载失败：%v", err)
		}
	}
	if cfg.PlatformPublicKeyPath != "" {
		if key, err := loadPublicKey(cfg.PlatformPublicKeyPath); err == nil {
			p.pub = key
		} else {
			log.Printf("[pay][warn] 微信支付平台公钥加载失败：%v", err)
		}
	} else if strings.TrimSpace(cfg.PlatformPublicKeyPEM) != "" {
		if key, err := parsePublicKey([]byte(cfg.PlatformPublicKeyPEM)); err == nil {
			p.pub = key
		} else {
			log.Printf("[pay][warn] 微信支付平台公钥解析失败：%v", err)
		}
	}
	return p
}

func (p *WechatProvider) Info() ProviderInfo {
	return ProviderInfo{ID: ProviderWechat, Label: "微信支付", Enabled: p.Enabled()}
}

func (p *WechatProvider) Enabled() bool {
	c := p.cfg
	return c.AppID != "" && c.MchID != "" && c.SerialNo != "" && c.APIV3Key != "" && c.NotifyURL != "" && p.priv != nil && p.pub != nil
}

func randomNonce() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// authorization 按 APIv3 五段签名串构造 WECHATPAY2-SHA256-RSA2048 Authorization 头。
func (p *WechatProvider) authorization(method, urlPath, timestamp, nonce string, body []byte) (string, error) {
	signStr := method + "\n" + urlPath + "\n" + timestamp + "\n" + nonce + "\n" + string(body) + "\n"
	hashed := sha256.Sum256([]byte(signStr))
	sig, err := rsa.SignPKCS1v15(rand.Reader, p.priv, crypto.SHA256, hashed[:])
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("WECHATPAY2-SHA256-RSA2048 mchid=\"%s\",nonce_str=\"%s\",timestamp=\"%s\",serial_no=\"%s\",signature=\"%s\"", p.cfg.MchID, nonce, timestamp, p.cfg.SerialNo, base64.StdEncoding.EncodeToString(sig)), nil
}

// CreatePayURL 调用微信 H5 下单，返回 h5_url（5 分钟有效，禁止改写/拆分，上层原样透传）。
func (p *WechatProvider) CreatePayURL(ctx context.Context, order *Order, payerIP string) (string, error) {
	if !p.Enabled() {
		return "", ErrProviderUnavailable
	}
	if payerIP == "" {
		payerIP = "127.0.0.1"
	}
	cst := time.FixedZone("CST", 8*3600)
	payload := map[string]interface{}{
		"appid":        p.cfg.AppID,
		"mchid":        p.cfg.MchID,
		"description":  "PersonaAR 充值",
		"out_trade_no": order.ID,
		"time_expire":  order.ExpiresAt.In(cst).Format("2006-01-02T15:04:05+08:00"),
		"notify_url":   p.cfg.NotifyURL,
		"amount":       map[string]interface{}{"total": order.AmountFen, "currency": "CNY"},
		"scene_info": map[string]interface{}{
			"payer_client_ip": payerIP,
			"h5_info":         map[string]string{"type": "Wap"},
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	const urlPath = "/v3/pay/transactions/h5"
	timestamp := fmt.Sprintf("%d", time.Now().Unix())
	auth, err := p.authorization(http.MethodPost, urlPath, timestamp, randomNonce(), body)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(p.cfg.APIBase, "/")+urlPath, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("微信支付下单请求失败: %w", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("微信支付下单失败 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	var out struct {
		H5URL string `json:"h5_url"`
	}
	if err := json.Unmarshal(respBody, &out); err != nil || out.H5URL == "" {
		return "", fmt.Errorf("微信支付下单响应不含 h5_url")
	}
	return out.H5URL, nil
}
