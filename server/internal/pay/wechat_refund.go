package pay

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Refund 调用微信退款 API（POST /v3/refund/domestic/refunds），同步返回 SUCCESS/PROCESSING/CLOSED/ABNORMAL 时的本地结局。
func (p *WechatProvider) Refund(ctx context.Context, order *Order, rec *RefundRecord, reason string) (RefundOutcome, error) {
	if !p.Enabled() {
		return RefundOutcome{}, ErrProviderUnavailable
	}
	if strings.TrimSpace(reason) == "" {
		reason = "退款"
	}
	payload := map[string]interface{}{
		"out_trade_no":  order.ID,
		"out_refund_no": rec.RefundNo,
		"reason":        reason,
		"amount":        map[string]interface{}{"refund": rec.AmountFen, "total": order.AmountFen, "currency": "CNY"},
	}
	if p.cfg.RefundNotifyURL != "" {
		payload["notify_url"] = p.cfg.RefundNotifyURL
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return RefundOutcome{}, err
	}
	const urlPath = "/v3/refund/domestic/refunds"
	timestamp := fmt.Sprintf("%d", time.Now().Unix())
	auth, err := p.authorization(http.MethodPost, urlPath, timestamp, randomNonce(), body)
	if err != nil {
		return RefundOutcome{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(p.cfg.APIBase, "/")+urlPath, bytes.NewReader(body))
	if err != nil {
		return RefundOutcome{}, err
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return RefundOutcome{}, fmt.Errorf("微信退款请求失败: %w", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return RefundOutcome{Status: RefundFailed, Message: fmt.Sprintf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))}, nil
	}
	var out struct {
		RefundID string `json:"refund_id"`
		Status   string `json:"status"`
	}
	if err := json.Unmarshal(respBody, &out); err != nil {
		return RefundOutcome{}, fmt.Errorf("微信退款响应解析失败: %w", err)
	}
	switch out.Status {
	case "SUCCESS":
		return RefundOutcome{Status: RefundSuccess, ProviderRefundNo: out.RefundID}, nil
	case "PROCESSING":
		return RefundOutcome{Status: RefundProcessing, ProviderRefundNo: out.RefundID}, nil
	default:
		return RefundOutcome{Status: RefundFailed, ProviderRefundNo: out.RefundID, Message: "微信退款状态 " + out.Status}, nil
	}
}

// WechatRefundNotify 解密后的退款回调关键字段。
type WechatRefundNotify struct {
	MchID           string
	OutTradeNo      string
	OutRefundNo     string
	RefundID        string
	RefundStatus    string
	AmountTotalFen  int64
	AmountRefundFen int64
}

// VerifyRefundNotify 验签并解密退款回调报文。
func (p *WechatProvider) VerifyRefundNotify(headers map[string]string, body []byte) (*WechatRefundNotify, error) {
	plain, err := p.decryptNotifyResource(headers, body)
	if err != nil {
		return nil, err
	}
	var tx struct {
		MchID        string `json:"mchid"`
		OutTradeNo   string `json:"out_trade_no"`
		OutRefundNo  string `json:"out_refund_no"`
		RefundID     string `json:"refund_id"`
		RefundStatus string `json:"refund_status"`
		Amount       struct {
			Total  int64 `json:"total"`
			Refund int64 `json:"refund"`
		} `json:"amount"`
	}
	if err := json.Unmarshal(plain, &tx); err != nil {
		return nil, fmt.Errorf("%w: 退款报文解析失败", ErrNotifyValidation)
	}
	return &WechatRefundNotify{MchID: tx.MchID, OutTradeNo: tx.OutTradeNo, OutRefundNo: tx.OutRefundNo, RefundID: tx.RefundID, RefundStatus: tx.RefundStatus, AmountTotalFen: tx.Amount.Total, AmountRefundFen: tx.Amount.Refund}, nil
}
