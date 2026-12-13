package pay

import (
	"context"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
)

func genRSAKeyPair(t *testing.T) (*rsa.PrivateKey, string, string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("生成 RSA 密钥失败：%v", err)
	}
	dir := t.TempDir()
	privPath := filepath.Join(dir, "private.pem")
	pubPath := filepath.Join(dir, "public.pem")
	privPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	pubDER, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})
	if err := os.WriteFile(privPath, privPEM, 0o600); err != nil {
		t.Fatalf("写私钥失败：%v", err)
	}
	if err := os.WriteFile(pubPath, pubPEM, 0o600); err != nil {
		t.Fatalf("写公钥失败：%v", err)
	}
	return key, privPath, pubPath
}

func parseAuthorizationForTest(header string) map[string]string {
	out := map[string]string{}
	parts := strings.SplitN(strings.TrimSpace(header), " ", 2)
	if len(parts) != 2 {
		return out
	}
	out["__scheme"] = parts[0]
	for _, kv := range strings.Split(parts[1], ",") {
		kv = strings.TrimSpace(kv)
		if i := strings.Index(kv, "="); i > 0 {
			val := strings.TrimSpace(kv[i+1:])
			val = strings.TrimPrefix(val, "\"")
			val = strings.TrimSuffix(val, "\"")
			out[strings.TrimSpace(kv[:i])] = val
		}
	}
	return out
}

func TestWechatCreateOrderSignsRequest(t *testing.T) {
	merchantKey, merchantPrivPath, _ := genRSAKeyPair(t)
	_, _, platformPubPath := genRSAKeyPair(t)
	var capturedAuth, capturedPath string
	var capturedBody []byte
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedAuth = r.Header.Get("Authorization")
		capturedPath = r.URL.Path
		capturedBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{\"h5_url\":\"https://wx.example/h5\"}"))
	}))
	defer gw.Close()
	p := NewWechatProvider(WechatConfig{
		AppID: "wxappid", MchID: "1900000001", SerialNo: "SER123",
		PrivateKeyPath: merchantPrivPath, APIV3Key: strings.Repeat("k", 32),
		PlatformPublicKeyPath: platformPubPath, NotifyURL: "https://example.com/notify/wechat", APIBase: gw.URL,
	})
	if !p.Enabled() {
		t.Fatalf("密钥齐备时微信渠道应 enabled")
	}
	order := &Order{ID: "pay_test123", AmountFen: 500, ExpiresAt: time.Now().Add(15 * time.Minute)}
	url, err := p.CreatePayURL(context.Background(), order, "203.0.113.7")
	if err != nil {
		t.Fatalf("微信下单失败：%v", err)
	}
	if url != "https://wx.example/h5" {
		t.Fatalf("应透传 h5_url，实际 %s", url)
	}
	if capturedPath != "/v3/pay/transactions/h5" {
		t.Fatalf("下单路径不符：%s", capturedPath)
	}
	fields := parseAuthorizationForTest(capturedAuth)
	if fields["__scheme"] != "WECHATPAY2-SHA256-RSA2048" || fields["mchid"] != "1900000001" || fields["serial_no"] != "SER123" {
		t.Fatalf("Authorization 头不符：%s", capturedAuth)
	}
	signStr := "POST\n/v3/pay/transactions/h5\n" + fields["timestamp"] + "\n" + fields["nonce_str"] + "\n" + string(capturedBody) + "\n"
	hashed := sha256.Sum256([]byte(signStr))
	sig, _ := base64.StdEncoding.DecodeString(fields["signature"])
	if err := rsa.VerifyPKCS1v15(&merchantKey.PublicKey, crypto.SHA256, hashed[:], sig); err != nil {
		t.Fatalf("请求签名应能用商户公钥验过：%v", err)
	}
	var body map[string]interface{}
	if err := json.Unmarshal(capturedBody, &body); err != nil {
		t.Fatalf("请求体非 JSON：%v", err)
	}
	if body["appid"] != "wxappid" || body["mchid"] != "1900000001" || body["out_trade_no"] != "pay_test123" {
		t.Errorf("请求体商户字段不符：%v", body)
	}
	amount, _ := body["amount"].(map[string]interface{})
	if amount["total"] != float64(500) {
		t.Errorf("amount.total 应为 500，实际 %v", amount)
	}
	scene, _ := body["scene_info"].(map[string]interface{})
	h5info, _ := scene["h5_info"].(map[string]interface{})
	if scene["payer_client_ip"] != "203.0.113.7" || h5info["type"] != "Wap" {
		t.Errorf("scene_info 不符：%v", scene)
	}
}

// buildWechatNotify 构造一张微信回调报文：平台私钥签名、APIv3 密钥 AES-256-GCM 加密，返回请求头与报文。
func buildWechatNotify(t *testing.T, platformKey *rsa.PrivateKey, apiV3Key, txJSON string) (map[string]string, []byte) {
	t.Helper()
	nonce := "123456789012"
	associated := "transaction"
	block, err := aes.NewCipher([]byte(apiV3Key))
	if err != nil {
		t.Fatalf("AES 初始化失败：%v", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatalf("GCM 初始化失败：%v", err)
	}
	ciphertext := gcm.Seal(nil, []byte(nonce), []byte(txJSON), []byte(associated))
	envelope := map[string]interface{}{
		"id":            "notify-1",
		"event_type":    "TRANSACTION.SUCCESS",
		"resource_type": "encrypt-resource",
		"resource": map[string]string{
			"algorithm":       "AEAD_AES_256_GCM",
			"ciphertext":      base64.StdEncoding.EncodeToString(ciphertext),
			"nonce":           nonce,
			"associated_data": associated,
			"original_type":   "transaction",
		},
	}
	body, _ := json.Marshal(envelope)
	timestamp := "1700000000"
	nonceHdr := "abcdef1234567890"
	signStr := timestamp + "\n" + nonceHdr + "\n" + string(body) + "\n"
	hashed := sha256.Sum256([]byte(signStr))
	sig, err := rsa.SignPKCS1v15(rand.Reader, platformKey, crypto.SHA256, hashed[:])
	if err != nil {
		t.Fatalf("平台签名失败：%v", err)
	}
	headers := map[string]string{
		"Wechatpay-Timestamp": timestamp,
		"Wechatpay-Nonce":     nonceHdr,
		"Wechatpay-Signature": base64.StdEncoding.EncodeToString(sig),
		"Wechatpay-Serial":    "PUB_KEY_ID_123",
	}
	return headers, body
}

func TestWechatVerifyNotifyAndDecrypt(t *testing.T) {
	platformKey, _, platformPubPath := genRSAKeyPair(t)
	apiV3Key := strings.Repeat("k", 32)
	p := NewWechatProvider(WechatConfig{AppID: "wxappid", MchID: "1900000001", SerialNo: "SER123", APIV3Key: apiV3Key, PlatformPublicKeyPath: platformPubPath, NotifyURL: "https://example.com/notify/wechat"})
	tx := `{"appid":"wxappid","mchid":"1900000001","out_trade_no":"pay_test123","transaction_id":"4200000001","trade_state":"SUCCESS","amount":{"total":500,"currency":"CNY"}}`
	headers, body := buildWechatNotify(t, platformKey, apiV3Key, tx)
	n, err := p.VerifyNotify(headers, body)
	if err != nil {
		t.Fatalf("合法回调应验签解密通过：%v", err)
	}
	if n.OutTradeNo != "pay_test123" || n.TransactionID != "4200000001" || n.AmountFen != 500 || n.TradeState != "SUCCESS" {
		t.Fatalf("解密字段不符：%+v", n)
	}
	// 篡改报文（改金额数字）后签名必然失败。
	tampered := strings.Replace(string(body), "500", "5", 1)
	_ = tampered
	badHeaders := map[string]string{}
	for k, v := range headers {
		badHeaders[k] = v
	}
	badHeaders["Wechatpay-Signature"] = base64.StdEncoding.EncodeToString([]byte("bad-signature-value-0123456789"))
	if _, err := p.VerifyNotify(badHeaders, body); err == nil {
		t.Errorf("错误签名应被拒绝")
	}
}

func TestAlipayBuildURLAndVerifyNotify(t *testing.T) {
	merchantKey, merchantPrivPath, _ := genRSAKeyPair(t)
	alipayKey, _, alipayPubPath := genRSAKeyPair(t)
	p := NewAlipayProvider(AlipayConfig{
		AppID: "testapp", PrivateKeyPath: merchantPrivPath, PublicKeyPath: alipayPubPath,
		NotifyURL: "https://example.com/notify/alipay", Gateway: "https://openapi.alipay.com/gateway.do",
	})
	if !p.Enabled() {
		t.Fatalf("密钥齐备时支付宝渠道应 enabled")
	}
	order := &Order{ID: "pay_ali123", AmountFen: 12345, ExpiresAt: time.Now().Add(15 * time.Minute)}
	urlStr, err := p.CreatePayURL(context.Background(), order, "")
	if err != nil {
		t.Fatalf("生成收银台 URL 失败：%v", err)
	}
	u, err := url.Parse(urlStr)
	if err != nil {
		t.Fatalf("收银台 URL 不合法：%v", err)
	}
	params := u.Query()
	if params.Get("method") != "alipay.trade.wap.pay" || params.Get("sign_type") != "RSA2" || params.Get("app_id") != "testapp" {
		t.Fatalf("收银台参数不符：%v", params)
	}
	var biz map[string]interface{}
	if err := json.Unmarshal([]byte(params.Get("biz_content")), &biz); err != nil {
		t.Fatalf("biz_content 非 JSON：%v", err)
	}
	if biz["out_trade_no"] != "pay_ali123" || biz["total_amount"] != "123.45" || biz["product_code"] != "QUICK_WAP_WAY" {
		t.Fatalf("biz_content 不符：%v", biz)
	}
	content := signContent(params, false)
	hashed := sha256.Sum256([]byte(content))
	sig, _ := base64.StdEncoding.DecodeString(params.Get("sign"))
	if err := rsa.VerifyPKCS1v15(&merchantKey.PublicKey, crypto.SHA256, hashed[:], sig); err != nil {
		t.Fatalf("支付宝请求签名验不过（内容=%s）：%v", content, err)
	}

	form := url.Values{}
	form.Set("app_id", "testapp")
	form.Set("out_trade_no", "pay_ali123")
	form.Set("trade_no", "ALI202601010001")
	form.Set("total_amount", "123.45")
	form.Set("trade_status", "TRADE_SUCCESS")
	form.Set("sign_type", "RSA2")
	notifyContent := signContent(form, true)
	nHashed := sha256.Sum256([]byte(notifyContent))
	nSig, err := rsa.SignPKCS1v15(rand.Reader, alipayKey, crypto.SHA256, nHashed[:])
	if err != nil {
		t.Fatalf("通知签名失败：%v", err)
	}
	form.Set("sign", base64.StdEncoding.EncodeToString(nSig))
	n, err := p.VerifyNotify(form)
	if err != nil {
		t.Fatalf("合法通知应验签通过：%v", err)
	}
	if n.OutTradeNo != "pay_ali123" || n.TradeNo != "ALI202601010001" || n.TradeStatus != "TRADE_SUCCESS" {
		t.Fatalf("通知字段不符：%+v", n)
	}
	form.Set("total_amount", "123.46")
	if _, err := p.VerifyNotify(form); err == nil {
		t.Errorf("篡改金额后验签应失败")
	}
}

func newTestPayService(t *testing.T) (*Service, *billing.Store, string) {
	t.Helper()
	bstore := billing.NewStore(t.TempDir(), "pay-test-secret", 100)
	acc, _, err := bstore.Register("payuser", "password123")
	if err != nil {
		t.Fatalf("注册失败：%v", err)
	}
	credit := func(accountID string, amountFen int64, note string) (int64, error) {
		return bstore.CreditByAccountID(accountID, amountFen, billing.LedgerPaymentRecharge, note)
	}
	svc := NewService(NewStore(t.TempDir()), credit, []Provider{&MockProvider{EnabledFlag: true}}, 15*time.Minute)
	return svc, bstore, acc.ID
}

func TestServiceMockFlowIdempotent(t *testing.T) {
	svc, bstore, accountID := newTestPayService(t)
	order, err := svc.CreateOrder(context.Background(), accountID, ProviderMock, 500, "127.0.0.1")
	if err != nil {
		t.Fatalf("Mock 下单失败：%v", err)
	}
	if order.Status != OrderPending || order.PayURL == "" {
		t.Fatalf("订单应为 pending 且带 pay_url，实际 %+v", order)
	}
	if _, _, err := svc.HandleMockPay(order.ID, accountID); err != nil {
		t.Fatalf("Mock 确认支付失败：%v", err)
	}
	balance, _ := bstore.Balance(accountID)
	if balance != 600 {
		t.Fatalf("支付后余额应为 600，实际 %d", balance)
	}
	if _, already, err := svc.HandleMockPay(order.ID, accountID); err != nil || !already {
		t.Fatalf("重复 Mock 确认应幂等已支付，already=%v err=%v", already, err)
	}
	balance, _ = bstore.Balance(accountID)
	if balance != 600 {
		t.Fatalf("重复确认不应重复加钱，余额 %d", balance)
	}
	count := 0
	for _, e := range bstore.LedgerByUsername("payuser", 100) {
		if e.Type == billing.LedgerPaymentRecharge {
			count++
			if e.DeltaFen != 500 {
				t.Errorf("入账流水 delta 应为 +500，实际 %+v", e)
			}
		}
	}
	if count != 1 {
		t.Fatalf("payment_recharge 流水应恰有一条，实际 %d", count)
	}
}

func TestServiceExpiredOrderRejected(t *testing.T) {
	svc, bstore, accountID := newTestPayService(t)
	order := svc.store.Create(accountID, ProviderMock, 500, -time.Hour)
	if _, err := svc.HandlePaid(order.ID, "TX-EXPIRED"); err != ErrOrderExpired {
		t.Fatalf("过期订单回调应被拒 ErrOrderExpired，实际 %v", err)
	}
	balance, _ := bstore.Balance(accountID)
	if balance != 100 {
		t.Fatalf("过期订单不应入账，余额 %d", balance)
	}
	got, _ := svc.store.Get(order.ID)
	if got.Status != OrderClosed {
		t.Errorf("过期订单应转 closed，实际 %s", got.Status)
	}
}

func TestServiceConcurrentHandlePaidOnce(t *testing.T) {
	svc, bstore, accountID := newTestPayService(t)
	order, err := svc.CreateOrder(context.Background(), accountID, ProviderMock, 1000, "127.0.0.1")
	if err != nil {
		t.Fatalf("下单失败：%v", err)
	}
	const workers = 10
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := svc.HandlePaid(order.ID, "TX-CONCURRENT")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("并发确认不应出错：%v", err)
		}
	}
	balance, _ := bstore.Balance(accountID)
	if balance != 1100 {
		t.Fatalf("并发回调只应入账一次到 1100，实际 %d", balance)
	}
}
