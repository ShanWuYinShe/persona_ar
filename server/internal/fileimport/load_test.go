package fileimport

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeFixtureJSON(t *testing.T, path string, value any) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatalf("编码 fixture 失败: %v", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("写入 fixture 失败: %v", err)
	}
}

func writeValidFixture(t *testing.T, root string) {
	t.Helper()
	base := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	paidAt := base.Add(time.Minute)
	finishedAt := base.Add(4 * time.Minute)
	billingDir := filepath.Join(root, "billing")

	writeFixtureJSON(t, filepath.Join(billingDir, "accounts.json"), map[string]any{
		"accounts": []Account{
			{
				ID: "acct_a", Username: "alice", PasswordHash: "hash-a", BalanceFen: 500,
				CreatedAt: base, TokenVersion: 0, InviteCode: "same",
			},
			{
				ID: "acct_b", Username: "bob", PasswordHash: "hash-b", BalanceFen: 0,
				CreatedAt: base, TokenVersion: 1, InviteCode: "same",
			},
		},
	})
	writeFixtureJSON(t, filepath.Join(billingDir, "codes.json"), map[string]any{
		"codes": []RedeemCode{
			{Code: "BILL-AAA", AmountFen: 100, CreatedAt: base},
		},
	})
	writeFixtureJSON(t, filepath.Join(billingDir, "orders.json"), map[string]any{
		"orders": []Order{
			{
				ID: "pay_a", AccountID: "acct_a", Provider: "mock", AmountFen: 300,
				Status: "paid", ProviderTradeNo: "T-1", CreatedAt: base,
				PaidAt: &paidAt, ExpiresAt: base.Add(15 * time.Minute), RefundedFen: 100,
				RefundStatus: "success", RefundNo: "rf_1",
				Refunds: []RefundRecord{
					{
						RefundNo: "rf_1", AmountFen: 100, Status: "success",
						ProviderRefundNo: "PR-1", CreatedAt: base.Add(2 * time.Minute),
						FinishedAt: &finishedAt,
					},
				},
			},
		},
	})
	writeFixtureJSON(t, filepath.Join(billingDir, "announcements.json"), map[string]any{
		"announcements": []Announcement{
			{ID: "ann_1", Title: "维护", Body: "今晚维护", CreatedAt: base, CreatedBy: "ops"},
		},
	})
	writeJSONLines(t, filepath.Join(billingDir, "ledger.jsonl"), []LedgerEntry{
		{TS: base.Add(time.Second), AccountID: "acct_a", Username: "alice", Type: "topup", DeltaFen: 600, BalanceAfter: 600},
		{TS: base.Add(2 * time.Second), AccountID: "acct_a", Username: "alice", Type: "llm_charge", DeltaFen: -100, BalanceAfter: 500},
	})
	writeJSONLines(t, filepath.Join(billingDir, "admin_audit.jsonl"), []AdminAuditEntry{
		{TS: base.Add(3 * time.Second), Actor: "ops", Action: "topup", Target: "acct_a"},
	})
	writeFixtureJSON(t, filepath.Join(root, "memories.json"), map[string][]MemoryItem{
		"acct_a": {
			{ID: "mem_1", UserID: "acct_a", PersonaID: "hoshino", Category: "USER_FACT", Content: "喜欢草莓", Importance: 2, Timestamp: 10},
			{ID: "mem_2", UserID: "acct_a", PersonaID: "hoshino", Category: "USER_FACT", Content: "喜欢草莓", Importance: 5, Timestamp: 20},
			{ID: "mem_3", UserID: "acct_a", PersonaID: "hoshino", Category: "SHARED_MOMENT", Content: "一起看晚霞", Importance: 3, Timestamp: 30},
		},
	})
	writeFixtureJSON(t, filepath.Join(root, "user_states.json"), map[string]any{
		"user_states": map[string]*UserState{
			"acct_a_hoshino": {
				UserID: "acct_a", PersonaID: "hoshino", Affinity: 30, Mood: "愉快",
				DialogueCount: 2, History: []map[string]string{{"role": "user", "content": "你好"}},
			},
		},
		"user_active_persona": map[string]string{"acct_a": "luna"},
	})
}

func writeJSONLines[T any](t *testing.T, path string, values []T) {
	t.Helper()
	var b strings.Builder
	for _, value := range values {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatalf("编码 JSONL fixture 失败: %v", err)
		}
		b.Write(data)
		b.WriteByte('\n')
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatalf("写入 JSONL fixture 失败: %v", err)
	}
}

func TestLoadValidFixtureAndNormalize(t *testing.T) {
	root := t.TempDir()
	writeValidFixture(t, root)

	snapshot, err := Load(root)
	if err != nil {
		t.Fatalf("加载合法 fixture 失败: %v", err)
	}
	report := snapshot.LoadReport
	if report.Accounts != 2 || report.RedeemCodes != 1 || report.Orders != 1 || report.Refunds != 1 ||
		report.LedgerEntries != 2 || report.AdminAuditEntries != 1 || report.Announcements != 1 ||
		report.Memories != 2 || report.UserStates != 1 || report.ActivePersonas != 1 {
		t.Fatalf("快照计数不符: %+v", report)
	}
	if report.TotalBalanceFen != 500 || report.LedgerDeltaFen != 500 ||
		report.MergedMemoryDuplicates != 1 || report.RepairedInviteCodes != 1 ||
		report.RepairedTokenVersions != 1 {
		t.Fatalf("快照摘要不符: %+v", report)
	}
	if snapshot.Accounts[0].TokenVersion != 1 || snapshot.Accounts[0].InviteCode != "SAME" {
		t.Fatalf("账号旧字段未规范化: %+v", snapshot.Accounts[0])
	}
	if snapshot.Accounts[1].InviteCode == "" || snapshot.Accounts[1].InviteCode == "SAME" {
		t.Fatalf("重复邀请码应生成新的唯一值: %+v", snapshot.Accounts[1])
	}
	merged := snapshot.Memories[0]
	if merged.ID != "mem_1" || merged.Importance != 5 || merged.Timestamp != 20 {
		t.Fatalf("重复记忆合并规则不符: %+v", merged)
	}
	if again := buildReport(snapshot); again != snapshot.LoadReport {
		t.Fatalf("重复汇总不得累加已有金额: first=%+v again=%+v", snapshot.LoadReport, again)
	}
}

func TestLoadRejectsLedgerBalanceMismatch(t *testing.T) {
	root := t.TempDir()
	writeValidFixture(t, root)
	accountsPath := filepath.Join(root, "billing", "accounts.json")
	var payload struct {
		Accounts []Account `json:"accounts"`
	}
	data, _ := os.ReadFile(accountsPath)
	if err := json.Unmarshal(data, &payload); err != nil {
		t.Fatal(err)
	}
	payload.Accounts[0].BalanceFen = 501
	writeFixtureJSON(t, accountsPath, payload)

	if _, err := Load(root); err == nil || !strings.Contains(err.Error(), "balance_fen") {
		t.Fatalf("账号余额与流水不一致应拒绝导入: %v", err)
	}
}

func TestLoadRejectsRefundSummaryMismatch(t *testing.T) {
	root := t.TempDir()
	writeValidFixture(t, root)
	ordersPath := filepath.Join(root, "billing", "orders.json")
	var payload struct {
		Orders []Order `json:"orders"`
	}
	data, _ := os.ReadFile(ordersPath)
	if err := json.Unmarshal(data, &payload); err != nil {
		t.Fatal(err)
	}
	payload.Orders[0].RefundedFen = 50
	writeFixtureJSON(t, ordersPath, payload)

	if _, err := Load(root); err == nil || !strings.Contains(err.Error(), "refunded_fen") {
		t.Fatalf("订单已退金额与成功退款不一致应拒绝导入: %v", err)
	}
}

func TestLoadRejectsMalformedJSONLWithLineNumber(t *testing.T) {
	root := t.TempDir()
	writeValidFixture(t, root)
	ledgerPath := filepath.Join(root, "billing", "ledger.jsonl")
	if err := os.WriteFile(ledgerPath, []byte("{not-json}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := Load(root); err == nil || !strings.Contains(err.Error(), "第 1 行") {
		t.Fatalf("损坏 JSONL 应报告行号: %v", err)
	}
}
