package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
)

func createAndPayMockOrder(t *testing.T, r *gin.Engine, token string, amountFen int) string {
	t.Helper()
	w := doBillingRequest(t, r, http.MethodPost, "/api/v1/pay/orders", `{"provider":"mock","amount_fen":`+strconv.Itoa(amountFen)+`}`, bearerHeader(token))
	if w.Code != http.StatusCreated {
		t.Fatalf("Mock 下单失败 %d：%s", w.Code, w.Body.String())
	}
	var created struct {
		OrderID string `json:"order_id"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/pay/mock/"+created.OrderID+"/pay", "", bearerHeader(token))
	if w.Code != http.StatusOK {
		t.Fatalf("Mock 确认支付失败 %d：%s", w.Code, w.Body.String())
	}
	return created.OrderID
}

func TestAdminRefundMockFlow(t *testing.T) {
	snap := snapshotPayConfig()
	t.Cleanup(snap.restore)
	config.Settings.PayMockEnabled = true
	r, _ := setupBillingRouter(t)
	admin := map[string]string{"X-Admin-Token": "admin-test-token"}
	token := registerViaBillingHTTP(t, r, "refundapi1")
	orderID := createAndPayMockOrder(t, r, token, 1000)

	w := doBillingRequest(t, r, http.MethodPost, "/api/v1/admin/refund", `{"order_id":"`+orderID+`","reason":"用户申请"}`, admin)
	if w.Code != http.StatusOK {
		t.Fatalf("整单退款应回 200，实际 %d：%s", w.Code, w.Body.String())
	}
	var refundResp struct {
		RefundNo   string `json:"refund_no"`
		Status     string `json:"status"`
		BalanceFen int64  `json:"balance_fen"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &refundResp)
	if refundResp.Status != "success" || refundResp.BalanceFen != 100 || refundResp.RefundNo == "" {
		t.Fatalf("退款响应不符：%+v", refundResp)
	}
	w = doBillingRequest(t, r, http.MethodGet, "/api/v1/admin/orders/"+orderID, "", admin)
	var orderView struct {
		RefundedFen  int64  `json:"refunded_fen"`
		RefundStatus string `json:"refund_status"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &orderView)
	if orderView.RefundedFen != 1000 || orderView.RefundStatus != "success" {
		t.Fatalf("订单退款汇总不符：%+v", orderView)
	}
	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/admin/refund", `{"order_id":"`+orderID+`"}`, admin)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "already_refunded") {
		t.Fatalf("全额退完再退应回 409 already_refunded，实际 %d：%s", w.Code, w.Body.String())
	}
}

func TestAdminRefundInsufficientBalance(t *testing.T) {
	snap := snapshotPayConfig()
	t.Cleanup(snap.restore)
	config.Settings.PayMockEnabled = true
	r, store := setupBillingRouter(t)
	admin := map[string]string{"X-Admin-Token": "admin-test-token"}
	token := registerViaBillingHTTP(t, r, "refundlow1")
	orderID := createAndPayMockOrder(t, r, token, 1000)
	if _, err := store.SetBalance("refundlow1", 100); err != nil {
		t.Fatalf("设低余额失败：%v", err)
	}
	w := doBillingRequest(t, r, http.MethodPost, "/api/v1/admin/refund", `{"order_id":"`+orderID+`","amount_fen":500}`, admin)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "insufficient_balance_for_refund") {
		t.Fatalf("余额不足应回 409 insufficient_balance_for_refund，实际 %d：%s", w.Code, w.Body.String())
	}
	w = doBillingRequest(t, r, http.MethodGet, "/api/v1/admin/orders/"+orderID, "", admin)
	if strings.Contains(w.Body.String(), "\"refund_no\"") {
		t.Fatalf("余额不足不应落退款记录，订单：%s", w.Body.String())
	}
}

func TestAdminReconciliationAndRefundsList(t *testing.T) {
	snap := snapshotPayConfig()
	t.Cleanup(snap.restore)
	config.Settings.PayMockEnabled = true
	r, store := setupBillingRouter(t)
	admin := map[string]string{"X-Admin-Token": "admin-test-token"}
	token := registerViaBillingHTTP(t, r, "reconuser1")
	orderID := createAndPayMockOrder(t, r, token, 1000)
	w := doBillingRequest(t, r, http.MethodPost, "/api/v1/admin/refund", `{"order_id":"`+orderID+`","amount_fen":300,"reason":"部分退款"}`, admin)
	if w.Code != http.StatusOK {
		t.Fatalf("部分退款失败 %d：%s", w.Code, w.Body.String())
	}
	today := time.Now().In(time.FixedZone("Asia/Shanghai", 8*3600)).Format("2006-01-02")
	w = doBillingRequest(t, r, http.MethodGet, "/api/v1/admin/reconciliation?date="+today, "", admin)
	if w.Code != http.StatusOK {
		t.Fatalf("对账应回 200，实际 %d：%s", w.Code, w.Body.String())
	}
	var recon struct {
		PaidOrders        int      `json:"paid_orders"`
		RefundedOrders    int      `json:"refunded_orders"`
		PaidAmountFen     int64    `json:"paid_amount_fen"`
		RefundedAmountFen int64    `json:"refunded_amount_fen"`
		NetAmountFen      int64    `json:"net_amount_fen"`
		LedgerPaymentFen  int64    `json:"ledger_payment_fen"`
		LedgerRefundFen   int64    `json:"ledger_refund_fen"`
		LegacyMismatch    bool     `json:"legacy_mismatch"`
		Mismatches        []string `json:"mismatches"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &recon)
	if recon.PaidOrders != 1 || recon.RefundedOrders != 1 || recon.PaidAmountFen != 1000 || recon.RefundedAmountFen != 300 || recon.NetAmountFen != 700 || recon.LedgerPaymentFen != 1000 || recon.LedgerRefundFen != 300 || recon.LegacyMismatch {
		t.Fatalf("对账数字不符：%+v", recon)
	}
	// 伪造一条无订单的支付入账 → 应被检出 mismatch。
	acc, _ := store.AccountByUsername("reconuser1")
	if _, err := store.CreditByAccountID(acc.ID, 77, billing.LedgerPaymentRecharge, "wechat:FAKE-TX"); err != nil {
		t.Fatalf("伪造入账失败：%v", err)
	}
	w = doBillingRequest(t, r, http.MethodGet, "/api/v1/admin/reconciliation?date="+today, "", admin)
	_ = json.Unmarshal(w.Body.Bytes(), &recon)
	if !recon.LegacyMismatch || !strings.Contains(w.Body.String(), "FAKE-TX") {
		t.Fatalf("伪造入账应被检出 mismatch，实际：%s", w.Body.String())
	}

	w = doBillingRequest(t, r, http.MethodGet, "/api/v1/admin/refunds?limit=10", "", admin)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "reconuser1") || !strings.Contains(w.Body.String(), "部分退款") {
		t.Fatalf("退款列表应含本次记录，实际 %d：%s", w.Code, w.Body.String())
	}
}

func TestPayWechatRefundNotifyHTTP(t *testing.T) {
	snap := snapshotPayConfig()
	t.Cleanup(snap.restore)
	_, merchantPrivPath, _ := genPayRSAKeyPair(t)
	platformKey, _, platformPubPath := genPayRSAKeyPair(t)
	refundStatus := "SUCCESS"
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "refunds") {
			_, _ = w.Write([]byte("{\"refund_id\":\"WXREF9\",\"status\":\"" + refundStatus + "\"}"))
			return
		}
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
	config.Settings.WechatPayRefundNotifyURL = "https://example.com/notify/wechat/refund"
	config.Settings.WechatPayAPIBase = gw.URL
	r, _ := setupBillingRouter(t)
	admin := map[string]string{"X-Admin-Token": "admin-test-token"}
	token := registerViaBillingHTTP(t, r, "wxrefund1")

	w := doBillingRequest(t, r, http.MethodPost, "/api/v1/pay/orders", `{"provider":"wechat","amount_fen":500}`, bearerHeader(token))
	if w.Code != http.StatusCreated {
		t.Fatalf("微信下单失败 %d：%s", w.Code, w.Body.String())
	}
	var created struct {
		OrderID string `json:"order_id"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	txPay := `{"appid":"wxappid","mchid":"1900000001","out_trade_no":"` + created.OrderID + `","transaction_id":"4200009001","trade_state":"SUCCESS","amount":{"total":500,"currency":"CNY"}}`
	headers, notifyBody := buildWechatNotifyForTest(t, platformKey, apiV3Key, txPay)
	postNotify := func(path string, hdrs map[string]string, body []byte) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(body)))
		req.Header.Set("Content-Type", "application/json")
		for k, v := range hdrs {
			req.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	w = postNotify("/api/v1/pay/notify/wechat", headers, notifyBody)
	if w.Code != http.StatusOK {
		t.Fatalf("支付回调应回 200，实际 %d：%s", w.Code, w.Body.String())
	}
	if got := meBalanceFen(t, r, token); got != 600 {
		t.Fatalf("支付入账后余额应为 600，实际 %d", got)
	}

	refundStatus = "PROCESSING"
	w = doBillingRequest(t, r, http.MethodPost, "/api/v1/admin/refund", `{"order_id":"`+created.OrderID+`","amount_fen":200,"reason":"退款测试"}`, admin)
	if w.Code != http.StatusOK {
		t.Fatalf("发起退款应回 200，实际 %d：%s", w.Code, w.Body.String())
	}
	var refundResp struct {
		RefundNo string `json:"refund_no"`
		Status   string `json:"status"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &refundResp)
	if refundResp.Status != "processing" || refundResp.RefundNo == "" {
		t.Fatalf("微信 PROCESSING 应保持处理中，实际 %+v", refundResp)
	}
	if got := meBalanceFen(t, r, token); got != 600 {
		t.Fatalf("处理中不应扣款，余额 %d", got)
	}

	txRefund := `{"mchid":"1900000001","out_trade_no":"` + created.OrderID + `","out_refund_no":"` + refundResp.RefundNo + `","refund_id":"WXREF9","refund_status":"SUCCESS","amount":{"total":500,"refund":200,"currency":"CNY"}}`
	rHeaders, rBody := buildWechatNotifyForTest(t, platformKey, apiV3Key, txRefund)
	w = postNotify("/api/v1/pay/notify/wechat/refund", rHeaders, rBody)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "SUCCESS") {
		t.Fatalf("退款回调应回 SUCCESS，实际 %d：%s", w.Code, w.Body.String())
	}
	if got := meBalanceFen(t, r, token); got != 400 {
		t.Fatalf("退款结算后余额应为 400，实际 %d", got)
	}
	w = postNotify("/api/v1/pay/notify/wechat/refund", rHeaders, rBody)
	if w.Code != http.StatusOK {
		t.Fatalf("退款回调重放应幂等回 200，实际 %d", w.Code)
	}
	if got := meBalanceFen(t, r, token); got != 400 {
		t.Fatalf("重放不应重复扣款，余额 %d", got)
	}
}
