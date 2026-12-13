package pay

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

func fenToYuan(fen int64) string {
	return fmt.Sprintf("%d.%02d", fen/100, fen%100)
}

// parseYuanToFen 把元字符串精确解析为分（字符串运算，避免浮点误差）。
func parseYuanToFen(s string) (int64, error) {
	s = strings.TrimSpace(s)
	parts := strings.SplitN(s, ".", 2)
	yuan, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return 0, err
	}
	frac := int64(0)
	if len(parts) == 2 {
		f := parts[1]
		if len(f) == 1 {
			f += "0"
		}
		if len(f) != 2 {
			return 0, fmt.Errorf("金额小数位不合法: %s", s)
		}
		frac, err = strconv.ParseInt(f, 10, 64)
		if err != nil {
			return 0, err
		}
	}
	if yuan < 0 {
		return 0, fmt.Errorf("金额为负: %s", s)
	}
	return yuan*100 + frac, nil
}

// signContent 按支付宝规范拼待签名字符串：参数名 ASCII 升序，k=v 用 & 连接；空值参数不参与。
// excludeSignType=false 为请求加签（只排除 sign 本身，sign_type 参与）；通知验签为 true（sign 与 sign_type 都排除）。
func signContent(params url.Values, excludeSignType bool) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		if k == "sign" || (excludeSignType && k == "sign_type") {
			continue
		}
		if params.Get(k) == "" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+params.Get(k))
	}
	return strings.Join(parts, "&")
}

// AlipayNotify 异步通知关键字段（均为表单原始字符串值）。
type AlipayNotify struct {
	AppID       string
	OutTradeNo  string
	TradeNo     string
	TotalAmount string
	TradeStatus string
}

// VerifyNotify 用支付宝公钥验签（排除 sign 与 sign_type、空值不参与），字段一致性由调用方校验。
func (p *AlipayProvider) VerifyNotify(form url.Values) (*AlipayNotify, error) {
	if p.pub == nil {
		return nil, fmt.Errorf("%w: 支付宝公钥未配置", ErrNotifyValidation)
	}
	sigB64 := form.Get("sign")
	if sigB64 == "" {
		return nil, fmt.Errorf("%w: 回调缺少 sign", ErrNotifyValidation)
	}
	sig, err := base64.StdEncoding.DecodeString(sigB64)
	if err != nil {
		return nil, fmt.Errorf("%w: sign 编码不合法", ErrNotifyValidation)
	}
	content := signContent(form, true)
	hashed := sha256.Sum256([]byte(content))
	if err := rsa.VerifyPKCS1v15(p.pub, crypto.SHA256, hashed[:], sig); err != nil {
		return nil, fmt.Errorf("%w: 回调验签失败", ErrNotifyValidation)
	}
	return &AlipayNotify{AppID: form.Get("app_id"), OutTradeNo: form.Get("out_trade_no"), TradeNo: form.Get("trade_no"), TotalAmount: form.Get("total_amount"), TradeStatus: form.Get("trade_status")}, nil
}
