package pay

import (
	"fmt"
	"log"
	"net/url"
)

func (svc *Service) wechatProvider() *WechatProvider {
	if p, ok := svc.providers[ProviderWechat].(*WechatProvider); ok {
		return p
	}
	return nil
}

func (svc *Service) alipayProvider() *AlipayProvider {
	if p, ok := svc.providers[ProviderAlipay].(*AlipayProvider); ok {
		return p
	}
	return nil
}

// HandleWechatNotify 验签+解密后校验商户号/AppID/金额与本地订单一致，再幂等确认入账。账实不符只拒绝不入账并 warn。
func (svc *Service) HandleWechatNotify(headers map[string]string, body []byte) error {
	p := svc.wechatProvider()
	if p == nil || !p.Enabled() {
		return ErrProviderUnavailable
	}
	n, err := p.VerifyNotify(headers, body)
	if err != nil {
		return err
	}
	if n.TradeState != "SUCCESS" {
		return fmt.Errorf("%w: trade_state=%s", ErrNotifyValidation, n.TradeState)
	}
	if n.AppID != p.cfg.AppID || n.MchID != p.cfg.MchID {
		log.Printf("[pay][warn] 微信回调商户信息不一致 order=%s", n.OutTradeNo)
		return ErrMerchantMismatch
	}
	order, ok := svc.store.Get(n.OutTradeNo)
	if !ok {
		return ErrOrderNotFound
	}
	if n.AmountFen != order.AmountFen {
		log.Printf("[pay][warn] 微信回调金额不一致 order=%s notify_fen=%d order_fen=%d", n.OutTradeNo, n.AmountFen, order.AmountFen)
		return ErrAmountMismatch
	}
	_, err = svc.HandlePaid(n.OutTradeNo, n.TransactionID)
	return err
}

// HandleAlipayNotify RSA2 验签后校验 app_id/状态/金额与本地订单一致，再幂等确认入账。
func (svc *Service) HandleAlipayNotify(form url.Values) error {
	p := svc.alipayProvider()
	if p == nil || !p.Enabled() {
		return ErrProviderUnavailable
	}
	n, err := p.VerifyNotify(form)
	if err != nil {
		return err
	}
	if n.AppID != p.cfg.AppID {
		log.Printf("[pay][warn] 支付宝回调 app_id 不一致 order=%s", n.OutTradeNo)
		return ErrMerchantMismatch
	}
	// 退款异步通知复用同一回调端点：含 refund_fee/out_biz_no 时走退款结算分支（先于支付状态校验）。
	if form.Get("refund_fee") != "" || form.Get("out_biz_no") != "" {
		return svc.handleAlipayRefundNotify(form, n)
	}
	if n.TradeStatus != "TRADE_SUCCESS" && n.TradeStatus != "TRADE_FINISHED" {
		return fmt.Errorf("%w: trade_status=%s", ErrNotifyValidation, n.TradeStatus)
	}
	order, ok := svc.store.Get(n.OutTradeNo)
	if !ok {
		return ErrOrderNotFound
	}
	fen, perr := parseYuanToFen(n.TotalAmount)
	if perr != nil || fen != order.AmountFen {
		log.Printf("[pay][warn] 支付宝回调金额不一致 order=%s notify_amount=%s order_fen=%d", n.OutTradeNo, n.TotalAmount, order.AmountFen)
		return ErrAmountMismatch
	}
	_, err = svc.HandlePaid(n.OutTradeNo, n.TradeNo)
	return err
}

// handleAlipayRefundNotify 处理支付宝退款异步通知：按 out_biz_no（退款请求号）定位退款记录，金额核对后幂等结算。
func (svc *Service) handleAlipayRefundNotify(form url.Values, n *AlipayNotify) error {
	refundNo := form.Get("out_biz_no")
	if refundNo == "" {
		refundNo = form.Get("out_request_no")
	}
	if refundNo == "" {
		return fmt.Errorf("%w: 退款通知缺少 out_biz_no", ErrNotifyValidation)
	}
	order, rec, ok := svc.store.FindRefundByNo(refundNo)
	if !ok {
		return ErrRefundNotFound
	}
	if n.OutTradeNo != "" && n.OutTradeNo != order.ID {
		log.Printf("[pay][warn] 支付宝退款回调订单不一致 refund_no=%s", refundNo)
		return ErrMerchantMismatch
	}
	fen, perr := parseYuanToFen(form.Get("refund_fee"))
	if perr != nil || fen != rec.AmountFen {
		log.Printf("[pay][warn] 支付宝退款回调金额不一致 refund_no=%s notify_amount=%s record_fen=%d", refundNo, form.Get("refund_fee"), rec.AmountFen)
		return ErrAmountMismatch
	}
	_, err := svc.SettleRefund(order.ID, refundNo, n.TradeNo)
	return err
}

// HandleWechatRefundNotify 验签+解密退款回调：SUCCESS 幂等结算，CLOSED/ABNORMAL 标记失败，PROCESSING 直接应答成功等后续通知。
func (svc *Service) HandleWechatRefundNotify(headers map[string]string, body []byte) error {
	p := svc.wechatProvider()
	if p == nil || !p.Enabled() {
		return ErrProviderUnavailable
	}
	n, err := p.VerifyRefundNotify(headers, body)
	if err != nil {
		return err
	}
	if n.MchID != p.cfg.MchID {
		log.Printf("[pay][warn] 微信退款回调商户号不一致 order=%s", n.OutTradeNo)
		return ErrMerchantMismatch
	}
	order, rec, ok := svc.store.FindRefund(n.OutTradeNo, n.OutRefundNo)
	if !ok {
		return ErrRefundNotFound
	}
	if n.AmountTotalFen != order.AmountFen || n.AmountRefundFen != rec.AmountFen {
		log.Printf("[pay][warn] 微信退款回调金额不一致 order=%s rec=%s", n.OutTradeNo, n.OutRefundNo)
		return ErrAmountMismatch
	}
	switch n.RefundStatus {
	case "SUCCESS":
		_, err := svc.SettleRefund(order.ID, n.OutRefundNo, n.RefundID)
		return err
	case "CLOSED", "ABNORMAL":
		svc.store.MarkRefundFailed(order.ID, n.OutRefundNo, "渠道退款状态 "+n.RefundStatus)
		return nil
	default:
		return nil
	}
}
