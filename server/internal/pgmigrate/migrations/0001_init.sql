-- Phase 1 初始 schema：与 docs/architecture/multi-instance.md 第 3.1 节对应。
-- 文件后端 Store 仍是当前生产实现；此 schema 供 Postgres 实现（后续逐切片接入）使用。

CREATE TABLE IF NOT EXISTS accounts (
    id text PRIMARY KEY,
    username text NOT NULL UNIQUE,
    password_hash text NOT NULL,
    balance_fen bigint NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL,
    token_version integer NOT NULL DEFAULT 1,
    banned boolean NOT NULL DEFAULT false,
    invite_code text UNIQUE,
    invited_by text,
    last_checkin_day text NOT NULL DEFAULT '',
    checkin_streak integer NOT NULL DEFAULT 0,
    membership_plan text NOT NULL DEFAULT '',
    membership_expires_at timestamptz
);

CREATE TABLE IF NOT EXISTS redeem_codes (
    code text PRIMARY KEY,
    amount_fen bigint NOT NULL,
    used boolean NOT NULL DEFAULT false,
    used_by text,
    used_at timestamptz,
    created_at timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS orders (
    id text PRIMARY KEY,
    account_id text NOT NULL,
    provider text NOT NULL,
    amount_fen bigint NOT NULL,
    status text NOT NULL,
    provider_trade_no text NOT NULL DEFAULT '',
    pay_url text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    paid_at timestamptz,
    expires_at timestamptz NOT NULL,
    refunded_fen bigint NOT NULL DEFAULT 0,
    refund_status text NOT NULL DEFAULT '',
    refund_no text NOT NULL DEFAULT '',
    refunded_at timestamptz
);
CREATE INDEX IF NOT EXISTS orders_account_idx ON orders(account_id, created_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS orders_provider_trade_no_uidx ON orders(provider, provider_trade_no) WHERE provider_trade_no <> '';

CREATE TABLE IF NOT EXISTS order_refunds (
    refund_no text PRIMARY KEY,
    order_id text NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
    amount_fen bigint NOT NULL,
    status text NOT NULL,
    reason text NOT NULL DEFAULT '',
    failure_reason text NOT NULL DEFAULT '',
    provider_refund_no text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    finished_at timestamptz
);
CREATE INDEX IF NOT EXISTS order_refunds_order_idx ON order_refunds(order_id);

CREATE TABLE IF NOT EXISTS ledger (
    id bigserial PRIMARY KEY,
    ts timestamptz NOT NULL,
    request_id text NOT NULL DEFAULT '',
    account_id text NOT NULL,
    username text NOT NULL DEFAULT '',
    type text NOT NULL,
    model text NOT NULL DEFAULT '',
    prompt_tokens integer NOT NULL DEFAULT 0,
    completion_tokens integer NOT NULL DEFAULT 0,
    cost_fen bigint NOT NULL DEFAULT 0,
    delta_fen bigint NOT NULL DEFAULT 0,
    balance_after bigint NOT NULL DEFAULT 0,
    overdraft_fen bigint NOT NULL DEFAULT 0,
    note text NOT NULL DEFAULT '',
    discount_percent integer NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS ledger_account_idx ON ledger(account_id, ts DESC, id DESC);
CREATE INDEX IF NOT EXISTS ledger_ts_idx ON ledger(ts);

CREATE TABLE IF NOT EXISTS admin_audit (
    id bigserial PRIMARY KEY,
    ts timestamptz NOT NULL,
    actor text NOT NULL,
    action text NOT NULL,
    target text NOT NULL DEFAULT '',
    detail text NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS admin_audit_ts_idx ON admin_audit(ts DESC, id DESC);

CREATE TABLE IF NOT EXISTS announcements (
    id text PRIMARY KEY,
    title text NOT NULL,
    body text NOT NULL,
    starts_at timestamptz,
    ends_at timestamptz,
    created_at timestamptz NOT NULL,
    created_by text NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS announcements_created_idx ON announcements(created_at DESC);

CREATE TABLE IF NOT EXISTS memories (
    id text PRIMARY KEY,
    user_id text NOT NULL,
    persona_id text NOT NULL,
    category text NOT NULL,
    content text NOT NULL,
    importance integer NOT NULL DEFAULT 3,
    ts double precision NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS memories_user_persona_idx ON memories(user_id, persona_id);

CREATE TABLE IF NOT EXISTS user_states (
    user_id text NOT NULL,
    persona_id text NOT NULL,
    affinity integer NOT NULL DEFAULT 15,
    mood text NOT NULL DEFAULT '',
    dialogue_count integer NOT NULL DEFAULT 0,
    history jsonb NOT NULL DEFAULT '[]'::jsonb,
    PRIMARY KEY (user_id, persona_id)
);

CREATE TABLE IF NOT EXISTS user_active_persona (
    user_id text PRIMARY KEY,
    persona_id text NOT NULL
);
