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
