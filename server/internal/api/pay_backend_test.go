package api

import (
	"testing"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
	"github.com/ShanWuYinShe/persona_ar/server/internal/pay"
)

type sharedBillingBackend interface{ billing.Backend }
type sharedPayBackend interface{ pay.Backend }

type atomicSharedBackend struct {
	sharedBillingBackend
	sharedPayBackend
}

func (*atomicSharedBackend) CompletePaidAtomic(string, string) (bool, error) {
	return false, nil
}

func (*atomicSharedBackend) CompleteRefundAtomic(string, string, string) (bool, error) {
	return false, nil
}

func TestNewPayServiceSelectsSharedAtomicBackend(t *testing.T) {
	oldBilling := billing.DefaultStore
	oldSettings := config.Settings
	t.Cleanup(func() {
		billing.DefaultStore = oldBilling
		config.Settings = oldSettings
	})
	config.Settings = &config.Config{}

	billing.DefaultStore = &atomicSharedBackend{}
	if svc := newPayService(); !svc.AtomicSettlementEnabled() {
		t.Fatal("billing 默认存储同时实现 pay 后端时应复用并启用原子结算")
	}

	billing.DefaultStore = billing.NewStore(t.TempDir(), "pay-backend-test-secret", 100)
	if svc := newPayService(); svc.AtomicSettlementEnabled() {
		t.Fatal("文件 Store 应继续使用回调路径，不得误启用原子结算")
	}
}
