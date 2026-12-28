package fileimport

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
	"github.com/ShanWuYinShe/persona_ar/server/internal/pay"
	"github.com/ShanWuYinShe/persona_ar/server/internal/persona"
)

// TestLoadRealFileStoreOutput 用业务包真实写出的文件验证独立 DTO 与原文件格式没有漂移。
func TestLoadRealFileStoreOutput(t *testing.T) {
	root := t.TempDir()
	billingDir := filepath.Join(root, "billing")
	bstore := billing.NewStore(billingDir, "contract-test-secret", 100)
	acc, _, err := bstore.Register("contract_user", "password123")
	if err != nil {
		t.Fatalf("注册失败: %v", err)
	}
	if _, err := bstore.TopUp("contract_user", 500, "test topup"); err != nil {
		t.Fatalf("充值失败: %v", err)
	}
	bstore.AppendAdminAudit("ops", "topup", acc.ID, "test")
	if _, err := bstore.CreateAnnouncement("ops", "维护", "今晚维护", nil, nil); err != nil {
		t.Fatalf("创建公告失败: %v", err)
	}

	payStore := pay.NewStore(billingDir)
	svc := pay.NewService(payStore, func(accountID string, amountFen int64, note string) (int64, error) {
		return bstore.CreditByAccountID(accountID, amountFen, billing.LedgerPaymentRecharge, note)
	}, []pay.Provider{&pay.MockProvider{EnabledFlag: true}}, 15*time.Minute)
	svc.SetDebitFunc(func(accountID string, amountFen int64, note string) (int64, error) {
		return bstore.DebitByAccountID(accountID, amountFen, billing.LedgerPaymentRefund, note)
	})
	svc.SetBalanceFunc(bstore.Balance)
	order, err := svc.CreateOrder(context.Background(), acc.ID, pay.ProviderMock, 1000, "127.0.0.1")
	if err != nil {
		t.Fatalf("创建支付订单失败: %v", err)
	}
	if _, _, err := svc.HandleMockPay(order.ID, acc.ID); err != nil {
		t.Fatalf("支付确认失败: %v", err)
	}
	if _, err := svc.CreateRefund(context.Background(), order.ID, 200, true, "part refund"); err != nil {
		t.Fatalf("退款失败: %v", err)
	}

	memoryPath := filepath.Join(root, "memories.json")
	if err := os.WriteFile(memoryPath, []byte("{}"), 0o600); err != nil {
		t.Fatalf("初始化 memories.json 失败: %v", err)
	}
	persona.NewMemoryManager(memoryPath).AddMemory(
		acc.ID, "hoshino", "真实文件格式契约", persona.MemoryCategoryUserFact, 4,
	)
	state := persona.NewUserState(acc.ID, "hoshino")
	state.Affinity = 30
	state.DialogueCount = 2
	state.History = []map[string]string{{"role": "user", "content": "你好"}}
	statePayload, err := json.MarshalIndent(map[string]any{
		"user_states": map[string]*persona.UserState{
			acc.ID + "_hoshino": state,
		},
		"user_active_persona": map[string]string{acc.ID: "hoshino"},
	}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "user_states.json"), statePayload, 0o600); err != nil {
		t.Fatalf("写入 user_states.json 失败: %v", err)
	}

	snapshot, err := Load(root)
	if err != nil {
		t.Fatalf("加载真实文件格式失败: %v", err)
	}
	report := snapshot.LoadReport
	if report.Accounts != 1 || report.Orders != 1 || report.Refunds != 1 ||
		report.LedgerEntries != 4 || report.AdminAuditEntries != 1 ||
		report.Announcements != 1 || report.Memories != 1 ||
		report.UserStates != 1 || report.ActivePersonas != 1 {
		t.Fatalf("真实文件格式计数不符: %+v", report)
	}
	if report.TotalBalanceFen != 1400 || report.LedgerDeltaFen != 1400 {
		t.Fatalf("真实文件格式余额/流水不符: %+v", report)
	}
}
