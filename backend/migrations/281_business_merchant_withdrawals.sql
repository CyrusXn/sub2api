-- 已打款提现是独立的经营入账凭证，不触发用户钱包充值。
CREATE TABLE business_merchant_withdrawals (
    withdrawal_id BIGINT PRIMARY KEY CHECK (withdrawal_id > 0),
    user_id BIGINT NOT NULL,
    occurred_at TIMESTAMPTZ NOT NULL,
    amount NUMERIC(20,6) NOT NULL CHECK (amount > 0)
);

-- 只标记人工核对过的两张授信凭证，原流水和钱包保持不变。
CREATE VIEW dashboard_business_credit_grants AS
SELECT rc.id AS entry_id, rc.used_by AS user_id, rc.value AS amount
FROM redeem_codes rc JOIN users u ON u.id = rc.used_by
WHERE LOWER(TRIM(u.email)) = '1002137535@qq.com'
  AND rc.type = 'admin_balance' AND rc.status = 'used'
  AND (rc.id, rc.value, rc.used_at) IN (
    (2072, 4500, TIMESTAMPTZ '2026-11-08 17:38:54.092677+08'),
    (2074, 500, TIMESTAMPTZ '2026-11-09 09:36:34.205794+08')
  );

-- 余额不足授信额时不产生负的实收余额；超出额度的余额仍进报表。
CREATE VIEW dashboard_business_user_balances AS
SELECT u.id, u.email, u.username,
       CASE WHEN c.amount IS NULL THEN u.balance ELSE GREATEST(u.balance - c.amount, 0) END AS balance
FROM users u
LEFT JOIN (SELECT user_id, SUM(amount) AS amount FROM dashboard_business_credit_grants GROUP BY user_id) c ON c.user_id = u.id
WHERE u.deleted_at IS NULL AND (u.total_recharged > 1 OR c.amount IS NOT NULL)
  AND LOWER(TRIM(COALESCE(u.email, ''))) NOT IN ('admin@example.com', 'cyrusxn@163.com');

-- 从原始充值凭证重建报表口径，历史日汇总即使引用了已清理的请求也不再混入消费或授信。
CREATE VIEW dashboard_business_user_recharges AS
SELECT 'recharge'::text AS source, rc.id AS entry_id, rc.used_by AS user_id,
       rc.used_at AS occurred_at, rc.value AS amount
FROM redeem_codes rc
LEFT JOIN users u ON u.id = rc.used_by
WHERE rc.status = 'used' AND rc.used_at IS NOT NULL
  AND rc.type IN ('balance', 'admin_balance')
  AND (rc.value > 1 OR (rc.value > 0 AND LOWER(TRIM(u.email)) = '1002137535@qq.com'))
  AND LOWER(TRIM(COALESCE(u.email, ''))) NOT IN ('admin@example.com', 'cyrusxn@163.com')
  AND NOT EXISTS (SELECT 1 FROM dashboard_business_credit_grants c WHERE c.entry_id = rc.id)
UNION ALL
SELECT 'merchant_withdrawal', withdrawal_id, user_id, occurred_at, amount
FROM business_merchant_withdrawals;
