-- 新版本不再计算鱼鱼订阅资产。保留旧配置列和原始快照，以便蓝绿并行和应用回滚。
CREATE OR REPLACE VIEW balance_center_asset_values AS
WITH account_values AS (
    SELECT
        LOWER(REGEXP_REPLACE(SPLIT_PART(REGEXP_REPLACE(TRIM(credentials ->> 'base_url'), '^https?://', '', 'i'), '/', 1), ':[0-9]+$', '')) AS normalized_domain,
        CASE WHEN extra #>> '{upstream_billing_probe,balance,status}' = 'ok'
            AND extra #>> '{upstream_billing_probe,balance,amount}' ~ '^-?[0-9]{1,20}(\.[0-9]{1,15})?$'
            AND balance_center_asset_timestamp(extra #>> '{upstream_billing_probe,balance,received_at}') BETWEEN NOW() - INTERVAL '24 hours' AND NOW()
            THEN (extra #>> '{upstream_billing_probe,balance,amount}')::numeric
        END AS balance
    FROM accounts WHERE deleted_at IS NULL
), site_values AS (
    SELECT s.id AS site_id,
        COALESCE(a.manual_balance, (SELECT MIN(v.balance) FROM account_values v WHERE v.normalized_domain = s.normalized_domain), 0::numeric) AS cash_balance
    FROM balance_center_sites s
    LEFT JOIN balance_center_asset_settings a ON a.site_id = s.id
)
SELECT site_id, cash_balance, 0::numeric AS subscription_balance,
    cash_balance AS total_balance, cash_balance IS NOT NULL AS balance_known
FROM site_values;
