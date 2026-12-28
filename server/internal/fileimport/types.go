package fileimport

import (
	"errors"
	"time"
)

// ErrTargetNotEmpty 表示目标 Postgres 已包含业务数据，拒绝合并或覆盖。
var ErrTargetNotEmpty = errors.New("目标 Postgres 已包含业务数据")

// 以下结构是文件格式的独立 DTO。导入器刻意不导入 billing/pay/persona，
// 因为这些包的 init 会初始化本地默认存储；dry-run 必须保持全程只读且无副作用。
type Account struct {
	ID                  string     `json:"id"`
	Username            string     `json:"username"`
	PasswordHash        string     `json:"password_hash"`
	BalanceFen          int64      `json:"balance_fen"`
	CreatedAt           time.Time  `json:"created_at"`
	TokenVersion        int        `json:"token_version"`
	Banned              bool       `json:"banned"`
	InviteCode          string     `json:"invite_code,omitempty"`
	InvitedBy           string     `json:"invited_by,omitempty"`
	LastCheckinDay      string     `json:"last_checkin_day,omitempty"`
	CheckinStreak       int        `json:"checkin_streak,omitempty"`
	MembershipPlan      string     `json:"membership_plan,omitempty"`
	MembershipExpiresAt *time.Time `json:"membership_expires_at,omitempty"`
}

type RedeemCode struct {
	Code      string     `json:"code"`
	AmountFen int64      `json:"amount_fen"`
	Used      bool       `json:"used"`
	UsedBy    string     `json:"used_by,omitempty"`
	UsedAt    *time.Time `json:"used_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

type RefundRecord struct {
	RefundNo         string     `json:"refund_no"`
	AmountFen        int64      `json:"amount_fen"`
	Status           string     `json:"status"`
	Reason           string     `json:"reason,omitempty"`
	FailureReason    string     `json:"failure_reason,omitempty"`
	ProviderRefundNo string     `json:"provider_refund_no,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	FinishedAt       *time.Time `json:"finished_at,omitempty"`
}

type Order struct {
	ID              string         `json:"id"`
	AccountID       string         `json:"account_id"`
	Provider        string         `json:"provider"`
	AmountFen       int64          `json:"amount_fen"`
	Status          string         `json:"status"`
	ProviderTradeNo string         `json:"provider_trade_no,omitempty"`
	PayURL          string         `json:"pay_url,omitempty"`
	CreatedAt       time.Time      `json:"created_at"`
	PaidAt          *time.Time     `json:"paid_at,omitempty"`
	ExpiresAt       time.Time      `json:"expires_at"`
	RefundedFen     int64          `json:"refunded_fen"`
	RefundStatus    string         `json:"refund_status,omitempty"`
	RefundNo        string         `json:"refund_no,omitempty"`
	RefundedAt      *time.Time     `json:"refunded_at,omitempty"`
	Refunds         []RefundRecord `json:"refunds,omitempty"`
}

type LedgerEntry struct {
	TS               time.Time `json:"ts"`
	RequestID        string    `json:"request_id,omitempty"`
	AccountID        string    `json:"account_id"`
	Username         string    `json:"username"`
	Type             string    `json:"type"`
	Model            string    `json:"model,omitempty"`
	PromptTokens     int       `json:"prompt_tokens,omitempty"`
	CompletionTokens int       `json:"completion_tokens,omitempty"`
	CostFen          int64     `json:"cost_fen,omitempty"`
	DeltaFen         int64     `json:"delta_fen"`
	BalanceAfter     int64     `json:"balance_after"`
	OverdraftFen     int64     `json:"overdraft_fen,omitempty"`
	Note             string    `json:"note,omitempty"`
	DiscountPercent  int       `json:"discount_percent,omitempty"`
}

type AdminAuditEntry struct {
	TS     time.Time `json:"ts"`
	Actor  string    `json:"actor"`
	Action string    `json:"action"`
	Target string    `json:"target,omitempty"`
	Detail string    `json:"detail,omitempty"`
}

type Announcement struct {
	ID        string     `json:"id"`
	Title     string     `json:"title"`
	Body      string     `json:"body"`
	StartsAt  *time.Time `json:"starts_at,omitempty"`
	EndsAt    *time.Time `json:"ends_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	CreatedBy string     `json:"created_by,omitempty"`
}

type MemoryItem struct {
	ID         string  `json:"id"`
	UserID     string  `json:"user_id"`
	PersonaID  string  `json:"persona_id"`
	Category   string  `json:"category"`
	Content    string  `json:"content"`
	Importance int     `json:"importance"`
	Timestamp  float64 `json:"timestamp"`
}

type UserState struct {
	UserID        string              `json:"user_id"`
	PersonaID     string              `json:"persona_id"`
	Affinity      int                 `json:"affinity"`
	Mood          string              `json:"mood"`
	DialogueCount int                 `json:"dialogue_count"`
	History       []map[string]string `json:"history"`
}

// ActivePersona 是文件版 user_active_persona map 的展开形式。
type ActivePersona struct {
	UserID    string
	PersonaID string
}

// Snapshot 是一次完整文件快照；Load 返回后已完成规范化与跨文件校验。
type Snapshot struct {
	Accounts       []Account
	RedeemCodes    []RedeemCode
	Orders         []Order
	Ledger         []LedgerEntry
	AdminAudit     []AdminAuditEntry
	Announcements  []Announcement
	Memories       []MemoryItem
	UserStates     []UserState
	ActivePersonas []ActivePersona
	LoadReport     Report
}

// Report 是可用于 dry-run 与导入后核对的数量/金额摘要，不包含账号名或凭据。
type Report struct {
	Accounts               int
	RedeemCodes            int
	Orders                 int
	Refunds                int
	LedgerEntries          int
	AdminAuditEntries      int
	Announcements          int
	Memories               int
	UserStates             int
	ActivePersonas         int
	TotalBalanceFen        int64
	LedgerDeltaFen         int64
	MergedMemoryDuplicates int
	RepairedInviteCodes    int
	RepairedTokenVersions  int
}
