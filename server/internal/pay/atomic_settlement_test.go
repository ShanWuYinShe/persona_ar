package pay

import (
	"testing"
	"time"
)

func TestFileStoreDoesNotEnableAtomicSettlement(t *testing.T) {
	svc := NewService(NewStore(t.TempDir()), nil, nil, time.Minute)
	if svc.EnableAtomicSettlement() {
		t.Fatal("文件 Store 不应被误判为订单与账务同库的原子结算后端")
	}
	if svc.atomic != nil {
		t.Fatal("不支持原子结算时 Service 必须保持回退到 credit/debit 回调")
	}
}
