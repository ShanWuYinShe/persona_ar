package api

import (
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
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
)

type payConfigSnapshot struct {
	wechatAppID, wechatMchID, wechatSerialNo, wechatPrivPath, wechatV3Key, wechatPubPath, wechatPubPEM, wechatNotifyURL, wechatAPIBase string
	alipayAppID, alipayPrivPath, alipayPubPath, alipayNotifyURL, alipayGateway, alipayReturnURL                                        string
	mockEnabled                                                                                                                        bool
	ttlSeconds                                                                                                                         int
}

func snapshotPayConfig() payConfigSnapshot {
	c := config.Settings
	return payConfigSnapshot{
		wechatAppID: c.WechatPayAppID, wechatMchID: c.WechatPayMchID, wechatSerialNo: c.WechatPaySerialNo,
		wechatPrivPath: c.WechatPayPrivateKeyPath, wechatV3Key: c.WechatPayAPIv3Key,
		wechatPubPath: c.WechatPayPlatformPublicKeyPath, wechatPubPEM: c.WechatPayPlatformPublicKey,
		wechatNotifyURL: c.WechatPayNotifyURL, wechatAPIBase: c.WechatPayAPIBase,
		alipayAppID: c.AlipayAppID, alipayPrivPath: c.AlipayPrivateKeyPath, alipayPubPath: c.AlipayPublicKeyPath,
		alipayNotifyURL: c.AlipayNotifyURL, alipayGateway: c.AlipayGateway, alipayReturnURL: c.AlipayReturnURL,
		mockEnabled: c.PayMockEnabled, ttlSeconds: c.PayOrderTTLSeconds,
	}
}

func (s payConfigSnapshot) restore() {
	c := config.Settings
	c.WechatPayAppID, c.WechatPayMchID, c.WechatPaySerialNo = s.wechatAppID, s.wechatMchID, s.wechatSerialNo
	c.WechatPayPrivateKeyPath, c.WechatPayAPIv3Key = s.wechatPrivPath, s.wechatV3Key
	c.WechatPayPlatformPublicKeyPath, c.WechatPayPlatformPublicKey = s.wechatPubPath, s.wechatPubPEM
	c.WechatPayNotifyURL, c.WechatPayAPIBase = s.wechatNotifyURL, s.wechatAPIBase
	c.AlipayAppID, c.AlipayPrivateKeyPath, c.AlipayPublicKeyPath = s.alipayAppID, s.alipayPrivPath, s.alipayPubPath
	c.AlipayNotifyURL, c.AlipayGateway, c.AlipayReturnURL = s.alipayNotifyURL, s.alipayGateway, s.alipayReturnURL
	c.PayMockEnabled, c.PayOrderTTLSeconds = s.mockEnabled, s.ttlSeconds
}

func zeroPayConfigForTest(t *testing.T) {
	t.Helper()
	snap := snapshotPayConfig()
	t.Cleanup(snap.restore)
	c := config.Settings
	c.WechatPayAppID, c.WechatPayMchID, c.WechatPaySerialNo = "", "", ""
	c.WechatPayPrivateKeyPath, c.WechatPayAPIv3Key, c.WechatPayPlatformPublicKeyPath, c.WechatPayPlatformPublicKey = "", "", "", ""
	c.WechatPayNotifyURL, c.WechatPayAPIBase = "", ""
	c.AlipayAppID, c.AlipayPrivateKeyPath, c.AlipayPublicKeyPath, c.AlipayNotifyURL, c.AlipayGateway, c.AlipayReturnURL = "", "", "", "", "", ""
	c.PayMockEnabled = false
}

func genPayRSAKeyPair(t *testing.T) (*rsa.PrivateKey, string, string) {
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

func meBalanceFen(t *testing.T, r *gin.Engine, token string) int64 {
	t.Helper()
	w := doBillingRequest(t, r, http.MethodGet, "/api/v1/auth/me", "", bearerHeader(token))
	if w.Code != http.StatusOK {
		t.Fatalf("查余额失败 %d：%s", w.Code, w.Body.String())
	}
	var me struct {
		Account struct {
			BalanceFen int64 `json:"balance_fen"`
		} `json:"account"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &me)
	return me.Account.BalanceFen
}

func TestPayProvidersDisabledByDefault(t *testing.T) {
	zeroPayConfigForTest(t)
	r, _ := setupBillingRouter(t)
	token := registerViaBillingHTTP(t, r, "paydisabled1")

	w := doBillingRequest(t, r, http.MethodGet, "/api/v1/pay/providers", "", bearerHeader(token))
	if w.Code != http.StatusOK {
		t.Fatalf("查渠道应回 200，实际 %d：%s", w.Code, w.Body.String())
	}
	var resp struct {
		Providers []struct {
			ID      string `json:"id"`
			Enabled bool   `json:"enabled"`
		} `json:"providers"`
		Presets []int64 `json:"presets"`
		MinFen  int64   `json:"min_fen"`
		MaxFen  int64   `json:"max_fen"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if len(resp.Providers) != 3 || len(resp.Presets) != 4 || resp.MinFen != 100 || resp.MaxFen != 100000 {
		t.Fatalf("providers 响应不符：%+v", resp)
	}
	for _, p := range resp.Providers {
		if p.Enabled {
			t.Errorf("未配置时渠道 %s 不应 enabled", p.ID)
		}
	}

	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/pay/orders", `{"provider":"wechat","amount_fen":500}`, bearerHeader(token))
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "provider_unavailable") {
		t.Fatalf("未配置微信渠道下单应回 503 provider_unavailable，实际 %d：%s", w.Code, w.Body.String())
	}
	w = doBillingRequest(t, r, http.MethodGet, "/api/v1/pay/providers", "", nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("未登录查渠道应回 401，实际 %d", w.Code)
	}
}

func TestPayMockFlowHTTP(t *testing.T) {
	snap := snapshotPayConfig()
	t.Cleanup(snap.restore)
	config.Settings.PayMockEnabled = true
	r, _ := setupBillingRouter(t)
	token := registerViaBillingHTTP(t, r, "paymockuser1")

	w := doBillingRequest(t, r, http.MethodPost, "/api/v1/pay/orders", `{"provider":"mock","amount_fen":50}`, bearerHeader(token))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("低于最低金额应回 400，实际 %d：%s", w.Code, w.Body.String())
	}

	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/pay/orders", `{"provider":"mock","amount_fen":500}`, bearerHeader(token))
	if w.Code != http.StatusCreated {
		t.Fatalf("Mock 下单应回 201，实际 %d：%s", w.Code, w.Body.String())
	}
	var created struct {
		OrderID   string `json:"order_id"`
		Status    string `json:"status"`
		PayURL    string `json:"pay_url"`
		AmountFen int64  `json:"amount_fen"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	if created.OrderID == "" || created.Status != "pending" || !strings.Contains(created.PayURL, "/pay/mock/") {
		t.Fatalf("Mock 订单响应不符：%+v", created)
	}

	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/pay/mock/"+created.OrderID+"/pay", "", bearerHeader(token))
	if w.Code != http.StatusOK {
		t.Fatalf("Mock 确认支付应回 200，实际 %d：%s", w.Code, w.Body.String())
	}
	if got := meBalanceFen(t, r, token); got != 600 {
		t.Fatalf("支付后余额应为 600，实际 %d", got)
	}

	// 重复确认幂等：余额不变。
	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/pay/mock/"+created.OrderID+"/pay", "", bearerHeader(token))
	if w.Code != http.StatusOK {
		t.Fatalf("重复 Mock 确认应回 200，实际 %d", w.Code)
	}
	if got := meBalanceFen(t, r, token); got != 600 {
		t.Fatalf("重复确认不应重复加钱，余额 %d", got)
	}

	w = doBillingRequest(t, r, http.MethodGet, "/api/v1/pay/orders/"+created.OrderID, "", bearerHeader(token))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "\"status\":\"paid\"") {
		t.Fatalf("查单应为 paid，实际 %d：%s", w.Code, w.Body.String())
	}
}

func TestPayOrderRateLimit(t *testing.T) {
	snap := snapshotPayConfig()
	t.Cleanup(snap.restore)
	config.Settings.PayMockEnabled = true
	r, _ := setupBillingRouter(t)
	token := registerViaBillingHTTP(t, r, "payrateuser1")
	for i := 0; i < 5; i++ {
		w := doBillingRequest(t, r, http.MethodPost, "/api/v1/pay/orders", `{"provider":"mock","amount_fen":100}`, bearerHeader(token))
		if w.Code != http.StatusCreated {
			t.Fatalf("第 %d 单应回 201，实际 %d：%s", i+1, w.Code, w.Body.String())
		}
	}
	w := doBillingRequest(t, r, http.MethodPost, "/api/v1/pay/orders", `{"provider":"mock","amount_fen":100}`, bearerHeader(token))
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("每账号 5 单/分钟上限后应回 429，实际 %d：%s", w.Code, w.Body.String())
	}
}

// signContentForTest 按支付宝通知规则拼串（排除 sign 与 sign_type、空值不参与、ASCII 升序），与实现独立复刻一份用于交叉验证。
func signContentForTest(params url.Values) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		if k == "sign" || k == "sign_type" || params.Get(k) == "" {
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

func signAlipayNotifyForTest(t *testing.T, priv *rsa.PrivateKey, form url.Values) {
	t.Helper()
	hashed := sha256.Sum256([]byte(signContentForTest(form)))
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, hashed[:])
	if err != nil {
		t.Fatalf("通知签名失败：%v", err)
	}
	form.Set("sign", base64.StdEncoding.EncodeToString(sig))
}

func TestPayAlipayNotifyHTTP(t *testing.T) {
	snap := snapshotPayConfig()
	t.Cleanup(snap.restore)
	_ = snap
	_, merchantPrivPath, _ := genPayRSAKeyPair(t)
	alipayKey, _, alipayPubPath := genPayRSAKeyPair(t)
	config.Settings.AlipayAppID = "testapp"
	config.Settings.AlipayPrivateKeyPath = merchantPrivPath
	config.Settings.AlipayPublicKeyPath = alipayPubPath
	config.Settings.AlipayNotifyURL = "https://example.com/notify/alipay"
	config.Settings.AlipayGateway = "https://openapi.alipay.com/gateway.do"
	r, _ := setupBillingRouter(t)
	token := registerViaBillingHTTP(t, r, "payaliuser1")

	w := doBillingRequest(t, r, http.MethodPost, "/api/v1/pay/orders", `{"provider":"alipay","amount_fen":1000}`, bearerHeader(token))
	if w.Code != http.StatusCreated {
		t.Fatalf("支付宝下单应回 201，实际 %d：%s", w.Code, w.Body.String())
	}
	var created struct {
		OrderID string `json:"order_id"`
		PayURL  string `json:"pay_url"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	if !strings.HasPrefix(created.PayURL, "https://openapi.alipay.com/gateway.do?") || !strings.Contains(created.PayURL, "sign=") {
		t.Fatalf("收银台 URL 不符：%s", created.PayURL)
	}

	buildNotify := func(orderID, totalYuan string) url.Values {
		form := url.Values{}
		form.Set("app_id", "testapp")
		form.Set("out_trade_no", orderID)
		form.Set("trade_no", "ALI-TRADE-1")
		form.Set("total_amount", totalYuan)
		form.Set("trade_status", "TRADE_SUCCESS")
		form.Set("sign_type", "RSA2")
		signAlipayNotifyForTest(t, alipayKey, form)
		return form
	}
	postNotify := func(form url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/pay/notify/alipay", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	w = postNotify(buildNotify(created.OrderID, "10.00"))
	if w.Code != http.StatusOK || w.Body.String() != "success" {
		t.Fatalf("合法通知应回纯文本 success，实际 %d：%s", w.Code, w.Body.String())
	}
	if got := meBalanceFen(t, r, token); got != 1100 {
		t.Fatalf("入账后余额应为 1100，实际 %d", got)
	}
	// 回调重放：仍回 success 但不重复加钱。
	w = postNotify(buildNotify(created.OrderID, "10.00"))
	if w.Code != http.StatusOK || w.Body.String() != "success" {
		t.Fatalf("重放通知应回 success，实际 %d：%s", w.Code, w.Body.String())
	}
	if got := meBalanceFen(t, r, token); got != 1100 {
		t.Fatalf("重放不应重复加钱，余额 %d", got)
	}

	// 金额不符：新订单 500 分，通知 4.99 元应被拒且不入账。
	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/pay/orders", `{"provider":"alipay","amount_fen":500}`, bearerHeader(token))
	var created2 struct {
		OrderID string `json:"order_id"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created2)
	w = postNotify(buildNotify(created2.OrderID, "4.99"))
	if w.Code != http.StatusBadRequest || w.Body.String() != "failure" {
		t.Fatalf("金额不符应回 400 failure，实际 %d：%s", w.Code, w.Body.String())
	}
	if got := meBalanceFen(t, r, token); got != 1100 {
		t.Fatalf("金额不符不应入账，余额 %d", got)
	}
}

func buildWechatNotifyForTest(t *testing.T, platformKey *rsa.PrivateKey, apiV3Key, txJSON string) (map[string]string, []byte) {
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
		"id": "notify-1", "event_type": "TRANSACTION.SUCCESS", "resource_type": "encrypt-resource",
		"resource": map[string]string{
			"algorithm": "AEAD_AES_256_GCM", "ciphertext": base64.StdEncoding.EncodeToString(ciphertext),
			"nonce": nonce, "associated_data": associated, "original_type": "transaction",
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
		"Wechatpay-Timestamp": timestamp, "Wechatpay-Nonce": nonceHdr,
		"Wechatpay-Signature": base64.StdEncoding.EncodeToString(sig), "Wechatpay-Serial": "PUB_KEY_ID_123",
	}
	return headers, body
}

func TestPayWechatNotifyHTTP(t *testing.T) {
	snap := snapshotPayConfig()
	t.Cleanup(snap.restore)
	_, merchantPrivPath, _ := genPayRSAKeyPair(t)
	platformKey, _, platformPubPath := genPayRSAKeyPair(t)
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{\"h5_url\":\"https://wx.example/h5\"}"))
	}))
	defer gw.Close()
	apiV3Key := strings.Repeat("k", 32)
	config.Settings.WechatPayAppID = "wxappid"
	config.Settings.WechatPayMchID = "1900000001"
	config.Settings.WechatPaySerialNo = "SER123"
	config.Settings.WechatPayPrivateKeyPath = merchantPrivPath
	config.Settings.WechatPayAPIv3Key = apiV3Key
	config.Settings.WechatPayPlatformPublicKeyPath = platformPubPath
	config.Settings.WechatPayNotifyURL = "https://example.com/notify/wechat"
	config.Settings.WechatPayAPIBase = gw.URL
	r, _ := setupBillingRouter(t)
	token := registerViaBillingHTTP(t, r, "paywxuser1")

	w := doBillingRequest(t, r, http.MethodPost, "/api/v1/pay/orders", `{"provider":"wechat","amount_fen":500}`, bearerHeader(token))
	if w.Code != http.StatusCreated {
		t.Fatalf("微信下单应回 201，实际 %d：%s", w.Code, w.Body.String())
	}
	var created struct {
		OrderID string `json:"order_id"`
		PayURL  string `json:"pay_url"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	if created.PayURL != "https://wx.example/h5" {
		t.Fatalf("应透传假网关 h5_url，实际 %s", created.PayURL)
	}

	txc := `{"appid":"wxappid","mchid":"1900000001","out_trade_no":"` + created.OrderID + `","transaction_id":"4200009001","trade_state":"SUCCESS","amount":{"total":500,"currency":"CNY"}}`
	headers, notifyBody := buildWechatNotifyForTest(t, platformKey, apiV3Key, txc)
	postWx := func(hdrs map[string]string, body []byte) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/pay/notify/wechat", strings.NewReader(string(body)))
		req.Header.Set("Content-Type", "application/json")
		for k, v := range hdrs {
			req.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	w = postWx(headers, notifyBody)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "SUCCESS") {
		t.Fatalf("合法微信回调应回 SUCCESS，实际 %d：%s", w.Code, w.Body.String())
	}
	if got := meBalanceFen(t, r, token); got != 600 {
		t.Fatalf("入账后余额应为 600，实际 %d", got)
	}
	w = postWx(headers, notifyBody)
	if w.Code != http.StatusOK {
		t.Fatalf("重放回调应回 200，实际 %d：%s", w.Code, w.Body.String())
	}
	if got := meBalanceFen(t, r, token); got != 600 {
		t.Fatalf("重放不应重复加钱，余额 %d", got)
	}
	badHeaders := map[string]string{}
	for k, v := range headers {
		badHeaders[k] = v
	}
	badHeaders["Wechatpay-Signature"] = base64.StdEncoding.EncodeToString([]byte("bad-signature-value-0123456789"))
	w = postWx(badHeaders, notifyBody)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "FAIL") {
		t.Fatalf("错误签名应回 400 FAIL，实际 %d：%s", w.Code, w.Body.String())
	}
}
