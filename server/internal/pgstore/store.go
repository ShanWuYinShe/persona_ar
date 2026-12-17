package pgstore

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
)

// Store 是 Phase 1 的 Postgres 持久层起点（当前实现公告与审计）。
type Store struct {
	pool           *pgxpool.Pool
	now            func() time.Time
	secret         []byte
	dummyHash      string
	signupBonusFen int64
	queryTimeout   time.Duration
	dir            string
}

// SetQueryTimeout 设置单次数据库操作超时（默认 5s）；经 SSH 隧道做集成测试时可放宽。
func (s *Store) SetQueryTimeout(d time.Duration) { s.queryTimeout = d }

// SetTokenSecret 设置与文件 Store 相同的 HMAC 密钥（用于签发/校验登录 token）。
func (s *Store) SetTokenSecret(secret string) { s.secret = []byte(secret) }

// SetSignupBonusFen 设置注册赠送余额（分）；用于对齐文件 Store 的构造参数。
func (s *Store) SetSignupBonusFen(v int64) { s.signupBonusFen = v }

// Open 连接 Postgres、校验连通并执行迁移。
func Open(ctx context.Context, dsn string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("pgstore: parse dsn: %w", err)
	}
	return OpenConfig(ctx, cfg)
}

// OpenConfig 与 Open 相同，但使用调用方提供的连接池配置（测试可用它设置 search_path 等）。
func OpenConfig(ctx context.Context, cfg *pgxpool.Config) (*Store, error) {
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("pgstore: open pool: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("pgstore: ping: %w", err)
	}
	if err := Migrate(ctx, pool); err != nil {
		pool.Close()
		return nil, err
	}
	secret := ""
	bonus := int64(100)
	dir := ""
	if config.Settings != nil {
		secret = config.Settings.AuthSecret
		dir = config.Settings.BillingDir
		if config.Settings.SignupBonusFen > 0 {
			bonus = int64(config.Settings.SignupBonusFen)
		}
	}
	dummy := ""
	if h, err := bcrypt.GenerateFromPassword([]byte(randomHex(16)), bcrypt.DefaultCost); err == nil {
		dummy = string(h)
	}
	return &Store{pool: pool, now: time.Now, secret: []byte(secret), dummyHash: dummy, signupBonusFen: bonus, dir: dir}, nil
}

// Dir 返回数据目录（沿用文件 Store 的语义；PG 完全切换前，pay 等文件存储仍可据此定位）。
func (s *Store) Dir() string { return s.dir }

// 编译期确认 pgstore.Store 已实现 billing.Backend 的全部方法。
var _ billing.Backend = (*Store)(nil)

// Close 释放连接池。
func (s *Store) Close() {
	if s != nil && s.pool != nil {
		s.pool.Close()
	}
}

// Pool 返回底层连接池（供后续切片/测试使用）。
func (s *Store) Pool() *pgxpool.Pool { return s.pool }

func (s *Store) queryContext() (context.Context, context.CancelFunc) {
	d := s.queryTimeout
	if d <= 0 {
		d = 5 * time.Second
	}
	return context.WithTimeout(context.Background(), d)
}
