-- 支付中心退款事件幂等：同一退款事件 request_id 在 payment_refund 流水中只能出现一次。
-- 旧路径 DebitByAccountID 不写 request_id（空串被排除），不受该索引影响。
CREATE UNIQUE INDEX IF NOT EXISTS ledger_payment_refund_request_uidx
ON ledger (type, request_id)
WHERE type = 'payment_refund' AND request_id <> '';
