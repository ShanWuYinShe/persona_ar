-- 支付中心/回调幂等：同一支付事件 request_id 在 payment_recharge 流水中只能出现一次。
-- 旧路径 CreditByAccountID 不写 request_id（空串被排除），不受该索引影响。
CREATE UNIQUE INDEX IF NOT EXISTS ledger_payment_request_uidx
ON ledger (type, request_id)
WHERE type = 'payment_recharge' AND request_id <> '';
