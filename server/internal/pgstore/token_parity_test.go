package pgstore

import (
	"context"
	"testing"
	"time"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
)

// 同一 HMAC 密钥下，文件 Store 与 Postgres Store 签发的 token 必须可互换验证。
func TestPostgresTokenFormatParityWithFileStore(t *testing.T) {
	const secret = "pgstore-accounts-test-secret"
	st := setupAccountsStore(t)
	fileStore := billing.NewStore(t.TempDir(), secret, 100)
	acc, fileToken, err := fileStore.Register("parityuser", "password123")
	if err != nil {
		t.Fatalf("文件 Store 注册失败: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, err = st.Pool().Exec(ctx, `INSERT INTO accounts (id, username, password_hash, balance_fen, created_at, token_version, banned, invite_code)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		acc.ID, acc.Username, acc.PasswordHash, acc.BalanceFen, acc.CreatedAt, acc.TokenVersion, acc.Banned, acc.InviteCode)
	if err != nil {
		t.Fatalf("写入 PG 对照账号失败: %v", err)
	}
	if got, err := st.VerifyToken(fileToken); err != nil || got.ID != acc.ID {
		t.Fatalf("Postgres 应能校验文件 Store 签发的 token: %v", err)
	}
	pgToken := st.IssueToken(acc)
	if got, err := fileStore.VerifyToken(pgToken); err != nil || got.ID != acc.ID {
		t.Fatalf("文件 Store 应能校验 Postgres 签发的 token: %v", err)
	}
}
