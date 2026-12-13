package pay

import (
	"context"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
)

func TestServiceConcurrentSettleRefundOnce(t *testing.T) {
	svc, bstore, accountID := newRefundTestService(t, []Provider{&MockProvider{EnabledFlag: true}})
	order := paidOrderForRefundTest(t, svc, accountID, 1000)
	rec := RefundRecord{RefundNo: "rf_conc1", AmountFen: 300, Status: RefundProcessing, Reason: "并发测试", CreatedAt: time.Now()}
	if err := svc.store.AppendRefund(order.ID, rec); err != nil {
		t.Fatalf("落退款记录失败：%v", err)
	}
	const workers = 10
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := svc.SettleRefund(order.ID, "rf_conc1", "TXR-CONC")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("并发结算不应出错：%v", err)
		}
	}
	balance, _ := bstore.Balance(accountID)
	if balance != 800 {
		t.Fatalf("并发结算只应扣一次到 800，实际 %d", balance)
	}
	count := 0
	for _, e := range bstore.LedgerByUsername("refunduser", 100) {
		if e.Type == billing.LedgerPaymentRefund {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("payment_refund 流水应恰有一条，实际 %d", count)
	}
}

// buildWechatRefundNotifyForTest 构造微信退款回调（解密字段含 refund_status/金额）。
func buildWechatRefundNotifyForTest(t *testing.T, platformKey *rsa.PrivateKey, apiV3Key, txJSON string) (map[string]string, []byte) {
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
		"id": "notify-r1", "event_type": "REFUND.SUCCESS", "resource_type": "encrypt-resource",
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

func TestWechatRefundRequestAndNotifySettle(t *testing.T) {
	merchantKey, merchantPrivPath, _ := genRSAKeyPair(t)
	platformKey, _, platformPubPath := genRSAKeyPair(t)
	apiV3Key := strings.Repeat("k", 32)
	var refundStatus string
	var capturedAuth, capturedBody string
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		capturedBody = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{\"refund_id\":\"WXREF1\",\"status\":\"" + refundStatus + "\"}"))
	}))
	defer gw.Close()
	wechat := NewWechatProvider(WechatConfig{
		AppID: "wxappid", MchID: "1900000001", SerialNo: "SER123",
		PrivateKeyPath: merchantPrivPath, APIV3Key: apiV3Key,
		PlatformPublicKeyPath: platformPubPath, NotifyURL: "https://example.com/notify/wechat",
		RefundNotifyURL: "https://example.com/notify/wechat/refund", APIBase: gw.URL,
	})
	svc, bstore, accountID := newRefundTestService(t, []Provider{wechat, &MockProvider{EnabledFlag: true}})
	order := svc.store.Create(accountID, ProviderWechat, 1000, 15*time.Minute)
	if _, err := svc.HandlePaid(order.ID, "WX-TX-1"); err != nil {
		t.Fatalf("确认微信支付失败：%v", err)
	}
	refundStatus = "PROCESSING"
	res, err := svc.CreateRefund(context.Background(), order.ID, 400, true, "不满意")
	if err != nil || res.Status != RefundProcessing {
		t.Fatalf("PROCESSING 退款应保持处理中，实际 res=%+v err=%v", res, err)
	}
	fields := parseAuthorizationForTest(capturedAuth)
	signStr := "POST\n/v3/refund/domestic/refunds\n" + fields["timestamp"] + "\n" + fields["nonce_str"] + "\n" + capturedBody + "\n"
	hashed := sha256.Sum256([]byte(signStr))
	sig, _ := base64.StdEncoding.DecodeString(fields["signature"])
	if err := rsa.VerifyPKCS1v15(&merchantKey.PublicKey, crypto.SHA256, hashed[:], sig); err != nil {
		t.Fatalf("退款请求签名验不过：%v", err)
	}
	var reqBody map[string]interface{}
	_ = json.Unmarshal([]byte(capturedBody), &reqBody)
	amt, _ := reqBody["amount"].(map[string]interface{})
	if reqBody["out_trade_no"] != order.ID || amt["refund"] != float64(400) || amt["total"] != float64(1000) || reqBody["notify_url"] != "https://example.com/notify/wechat/refund" {
		t.Fatalf("退款请求体不符：%v", reqBody)
	}
	balance, _ := bstore.Balance(accountID)
	if balance != 1100 {
		t.Fatalf("PROCESSING 阶段不应扣款，余额 %d", balance)
	}
	tx := `{"mchid":"1900000001","out_trade_no":"` + order.ID + `","out_refund_no":"` + res.RefundNo + `","refund_id":"WXREF1","refund_status":"SUCCESS","amount":{"total":1000,"refund":400,"currency":"CNY"}}`
	headers, notifyBody := buildWechatRefundNotifyForTest(t, platformKey, apiV3Key, tx)
	if err := svc.HandleWechatRefundNotify(headers, notifyBody); err != nil {
		t.Fatalf("退款回调结算失败：%v", err)
	}
	balance, _ = bstore.Balance(accountID)
	if balance != 700 {
		t.Fatalf("回调结算后余额应为 700，实际 %d", balance)
	}
	if err := svc.HandleWechatRefundNotify(headers, notifyBody); err != nil {
		t.Fatalf("退款回调重放应幂等成功：%v", err)
	}
	balance, _ = bstore.Balance(accountID)
	if balance != 700 {
		t.Fatalf("重放不应重复扣款，余额 %d", balance)
	}
}

func TestAlipayRefundRequestAndNotifySettle(t *testing.T) {
	merchantKey, merchantPrivPath, _ := genRSAKeyPair(t)
	alipayKey, _, alipayPubPath := genRSAKeyPair(t)
	var capturedForm url.Values
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		capturedForm = r.PostForm
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"alipay_trade_refund_response":{"code":"10000","msg":"Success","fund_change":"Y","trade_no":"ALIREF1","out_request_no":"x"}}`))
	}))
	defer gw.Close()
	alipay := NewAlipayProvider(AlipayConfig{
		AppID: "testapp", PrivateKeyPath: merchantPrivPath, PublicKeyPath: alipayPubPath,
		NotifyURL: "https://example.com/notify/alipay", Gateway: gw.URL,
	})
	svc, bstore, accountID := newRefundTestService(t, []Provider{alipay, &MockProvider{EnabledFlag: true}})
	order := svc.store.Create(accountID, ProviderAlipay, 1000, 15*time.Minute)
	if _, err := svc.HandlePaid(order.ID, "ALI-TX-1"); err != nil {
		t.Fatalf("确认支付宝支付失败：%v", err)
	}
	res, err := svc.CreateRefund(context.Background(), order.ID, 400, true, "不满意")
	if err != nil || res.Status != RefundSuccess {
		t.Fatalf("支付宝同步退款应成功，实际 res=%+v err=%v", res, err)
	}
	if capturedForm.Get("method") != "alipay.trade.refund" {
		t.Fatalf("退款方法不符：%v", capturedForm)
	}
	content := signContent(capturedForm, false)
	hashed := sha256.Sum256([]byte(content))
	sig, _ := base64.StdEncoding.DecodeString(capturedForm.Get("sign"))
	if err := rsa.VerifyPKCS1v15(&merchantKey.PublicKey, crypto.SHA256, hashed[:], sig); err != nil {
		t.Fatalf("支付宝退款请求签名验不过（内容=%s）：%v", content, err)
	}
	var biz map[string]interface{}
	_ = json.Unmarshal([]byte(capturedForm.Get("biz_content")), &biz)
	if biz["out_trade_no"] != order.ID || biz["refund_amount"] != "4.00" || biz["out_request_no"] != res.RefundNo {
		t.Fatalf("退款 biz_content 不符：%v", biz)
	}
	balance, _ := bstore.Balance(accountID)
	if balance != 700 {
		t.Fatalf("同步退款结算后余额应为 700，实际 %d", balance)
	}

	// 异步退款通知分支：另建一笔 processing 退款后用通知结算。
	rec2 := RefundRecord{RefundNo: "rf_ali2", AmountFen: 300, Status: RefundProcessing, Reason: "异步", CreatedAt: time.Now()}
	if err := svc.store.AppendRefund(order.ID, rec2); err != nil {
		t.Fatalf("落第二笔退款失败：%v", err)
	}
	form := url.Values{}
	form.Set("app_id", "testapp")
	form.Set("out_trade_no", order.ID)
	form.Set("trade_no", "ALIREF2")
	form.Set("out_biz_no", "rf_ali2")
	form.Set("refund_fee", "3.00")
	form.Set("trade_status", "TRADE_SUCCESS")
	form.Set("sign_type", "RSA2")
	nHashed := sha256.Sum256([]byte(signContent(form, true)))
	nSig, _ := rsa.SignPKCS1v15(rand.Reader, alipayKey, crypto.SHA256, nHashed[:])
	form.Set("sign", base64.StdEncoding.EncodeToString(nSig))
	if err := svc.HandleAlipayNotify(form); err != nil {
		t.Fatalf("支付宝退款通知结算失败：%v", err)
	}
	balance, _ = bstore.Balance(accountID)
	if balance != 400 {
		t.Fatalf("异步退款结算后余额应为 400，实际 %d", balance)
	}
	if err := svc.HandleAlipayNotify(form); err != nil {
		t.Fatalf("退款通知重放应幂等成功：%v", err)
	}
	balance, _ = bstore.Balance(accountID)
	if balance != 400 {
		t.Fatalf("重放不应重复扣款，余额 %d", balance)
	}
}
