package billing

import "time"

// Backend 是账号/计费/公告/管理审计领域的持久层契约。
// 当前生产实现是本地文件 Store；按 docs/architecture/multi-instance.md 的 Phase 1，
// 后续会接入 Postgres 实现并在验证通过后替换 billing.DefaultStore。
type Backend interface {
	// 运营公告
	CreateAnnouncement(actor, title, body string, startsAt, endsAt *time.Time) (*Announcement, error)
	ListAnnouncements() []Announcement
	ActiveAnnouncements(now time.Time) []Announcement
	DeleteAnnouncement(id string) bool

	// 管理审计
	AppendAdminAudit(actor, action, target, detail string)
	AdminAuditLog(limit int) []AdminAuditEntry

	// 账号与令牌
	Dir() string
	Register(username, password string) (*Account, string, error)
	RegisterWithInvite(username, password, inviteCode string) (*Account, string, error)
	Authenticate(username, password string) (*Account, string, error)
	AccountByID(id string) (*Account, bool)
	AccountByUsername(username string) (*Account, bool)
	ListUsers(limit int) []PublicAccount
	ChangePassword(accountID, oldPassword, newPassword string) (string, error)
	BumpTokenVersion(accountID string) error
	SetBanned(username string, banned bool) (*Account, error)
	DeleteAccount(accountID, password string) error
	DeleteAccountWithForfeit(accountID, password string, confirmForfeit bool) error
	IssueToken(acc *Account) string
	VerifyToken(token string) (*Account, error)

	// 余额与流水
	Balance(accountID string) (int64, bool)
	CheckAfford(accountID string, estCostFen int64) (balance int64, ok bool)
	TopUp(username string, amountFen int64, note string) (*Account, error)
	SetBalance(username string, balanceFen int64) (*Account, error)
	CreateCodes(amountFen int64, count int) ([]string, error)
	Redeem(accountID, code string) (int64, error)
	CreditByAccountID(accountID string, amountFen int64, ledgerType, note string) (int64, error)
	// CreditPaymentRecharge 以 requestID 幂等入账一笔支付充值（跨项目支付中心回调/事件消费用）。
	CreditPaymentRecharge(requestID, accountID string, amountFen int64, note string) (balanceAfter int64, credited bool, err error)
	// DebitPaymentRefund 以 requestID 幂等扣减一笔退款（支付中心退款事件消费用）。
	DebitPaymentRefund(requestID, accountID string, amountFen int64, note string) (balanceAfter int64, debited bool, err error)
	DebitByAccountID(accountID string, amountFen int64, ledgerType, note string) (int64, error)
	SettleLLMCharge(accountID, requestID, model string, promptTokens, completionTokens int) (chargedFen, balanceAfter, overdraftFen int64, err error)
	LedgerByUsername(username string, limit int) []LedgerEntry
	UsageToday(accountID string) (calls int, costFen int64)
	LedgerForAccount(accountID, typeFilter string, before *time.Time, limit int) ([]LedgerEntry, bool)
	SummaryStats() (users int, totalBalanceFen, revenueFen int64)
	LedgerDaySums(day string) (paymentFen, refundFen int64)
	LedgerNotesOnDay(ledgerType, day string) []string

	// 会员与签到
	PurchaseMembership(accountID, planID string) (*Account, error)
	GrantMembership(username string, days int, note string) (*Account, error)
	ActiveMembers() int
	CheckinStreak(accountID string) (checkedToday bool, streak int, todayAmountFen int64)
	Checkin(accountID string) (*CheckinResult, error)
}

var _ Backend = (*Store)(nil)
