package pay

import (
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
)

// WechatNotify 解密后的交易回调关键字段。
type WechatNotify struct {
	AppID         string
	MchID         string
	OutTradeNo    string
	TransactionID string
	TradeState    string
	AmountFen     int64
}

// decryptNotifyResource 验签后解密 resource 明文（交易/退款回调共用）。
func (p *WechatProvider) decryptNotifyResource(headers map[string]string, body []byte) ([]byte, error) {
	if p.pub == nil {
		return nil, fmt.Errorf("%w: 平台公钥未配置", ErrNotifyValidation)
	}
	timestamp := headers["Wechatpay-Timestamp"]
	nonce := headers["Wechatpay-Nonce"]
	signature := headers["Wechatpay-Signature"]
	if timestamp == "" || nonce == "" || signature == "" {
		return nil, fmt.Errorf("%w: 回调签名头不完整", ErrNotifyValidation)
	}
	signStr := timestamp + "\n" + nonce + "\n" + string(body) + "\n"
	hashed := sha256.Sum256([]byte(signStr))
	sig, err := base64.StdEncoding.DecodeString(signature)
	if err != nil {
		return nil, fmt.Errorf("%w: 签名编码不合法", ErrNotifyValidation)
	}
	if err := rsa.VerifyPKCS1v15(p.pub, crypto.SHA256, hashed[:], sig); err != nil {
		return nil, fmt.Errorf("%w: 回调验签失败", ErrNotifyValidation)
	}
	var envelope struct {
		Resource struct {
			Algorithm      string `json:"algorithm"`
			Ciphertext     string `json:"ciphertext"`
			Nonce          string `json:"nonce"`
			AssociatedData string `json:"associated_data"`
		} `json:"resource"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, fmt.Errorf("%w: 回调报文解析失败", ErrNotifyValidation)
	}
	if envelope.Resource.Algorithm != "AEAD_AES_256_GCM" {
		return nil, fmt.Errorf("%w: 不支持的加密算法", ErrNotifyValidation)
	}
	key := []byte(p.cfg.APIV3Key)
	if len(key) != 32 {
		return nil, fmt.Errorf("%w: APIv3 密钥长度不合法", ErrNotifyValidation)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("%w: 初始化 AES 失败", ErrNotifyValidation)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("%w: 初始化 GCM 失败", ErrNotifyValidation)
	}
	ciphertext, err := base64.StdEncoding.DecodeString(envelope.Resource.Ciphertext)
	if err != nil {
		return nil, fmt.Errorf("%w: 密文编码不合法", ErrNotifyValidation)
	}
	plain, err := gcm.Open(nil, []byte(envelope.Resource.Nonce), ciphertext, []byte(envelope.Resource.AssociatedData))
	if err != nil {
		return nil, fmt.Errorf("%w: 回调解密失败", ErrNotifyValidation)
	}
	return plain, nil
}

// VerifyNotify 验签（平台公钥）并 AES-256-GCM 解密 resource，返回交易字段。失败统一包装 ErrNotifyValidation。
func (p *WechatProvider) VerifyNotify(headers map[string]string, body []byte) (*WechatNotify, error) {
	plain, err := p.decryptNotifyResource(headers, body)
	if err != nil {
		return nil, err
	}
	var tx struct {
		AppID         string `json:"appid"`
		MchID         string `json:"mchid"`
		OutTradeNo    string `json:"out_trade_no"`
		TransactionID string `json:"transaction_id"`
		TradeState    string `json:"trade_state"`
		Amount        struct {
			Total int64 `json:"total"`
		} `json:"amount"`
	}
	if err := json.Unmarshal(plain, &tx); err != nil {
		return nil, fmt.Errorf("%w: 交易报文解析失败", ErrNotifyValidation)
	}
	return &WechatNotify{AppID: tx.AppID, MchID: tx.MchID, OutTradeNo: tx.OutTradeNo, TransactionID: tx.TransactionID, TradeState: tx.TradeState, AmountFen: tx.Amount.Total}, nil
}
