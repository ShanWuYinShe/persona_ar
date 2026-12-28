package pay

import "time"

// Backend 是充值订单与退款记录的持久层契约。
// 当前生产实现是本地文件 Store（orders.json）；Phase 1 的 Postgres 实现见 internal/pgstore。
// 两个回调（credit/debit）用于把订单/退款状态迁移与账务入账/扣款编排在一起：
// 实现必须持有该订单的写锁并在回调失败时回滚状态。
// 当订单与账务共享同一数据库时，可额外实现 AtomicSettlementBackend 并由 Service 显式启用同事务结算。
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

// AtomicSettlementBackend 是“订单存储与账务存储共享同一数据库事务”时的可选能力。
// 普通 Backend 仍通过 credit/debit 回调编排；只有在部署明确开启后，Service 才使用这里的
// 原子方法，避免订单状态与余额/流水由两个连接分别提交。
type AtomicSettlementBackend interface {
	CompletePaidAtomic(id, tradeNo string) (alreadyPaid bool, err error)
	CompleteRefundAtomic(orderID, refundNo, providerRefundNo string) (alreadySettled bool, err error)
}
