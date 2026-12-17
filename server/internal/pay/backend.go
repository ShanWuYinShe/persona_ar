package pay

import "time"

// Backend 是充值订单与退款记录的持久层契约。
// 当前生产实现是本地文件 Store（orders.json）；Phase 1 的 Postgres 实现见 internal/pgstore。
// 两个回调（credit/debit）用于把订单/退款状态迁移与账务入账/扣款编排在一起：
// 实现必须持有该订单的写锁并在回调失败时回滚状态。
type Backend interface {
	// 订单
	Create(accountID, provider string, amountFen int64, ttl time.Duration) *Order
	Get(id string) (*Order, bool)
	SetPayURL(id, payURL string)
	MarkFailed(id string)
	CompletePaid(id, tradeNo string, credit func(*Order) error) (alreadyPaid bool, err error)
	PaidCount() int
	AllOrders() []Order

	// 退款
	AppendRefund(orderID string, rec RefundRecord) error
	FindRefund(orderID, refundNo string) (*Order, *RefundRecord, bool)
	FindRefundByNo(refundNo string) (*Order, *RefundRecord, bool)
	CompleteRefund(orderID, refundNo, providerRefundNo string, debit func(*Order, *RefundRecord) error) (alreadySettled bool, err error)
	MarkRefundFailed(orderID, refundNo, reason string) bool
	ListRefunds(limit int) []RefundListItem
}

var _ Backend = (*Store)(nil)
