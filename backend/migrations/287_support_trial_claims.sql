-- 体验额度申请永久按账号去重；客服会话可按保留策略清理，申领凭据不随之删除。
CREATE TABLE IF NOT EXISTS support_trial_claims (
    user_id BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO support_trial_claims (user_id, created_at)
SELECT user_id, MIN(updated_at)
FROM support_conversations
WHERE kind = 'trial' AND user_id IS NOT NULL
GROUP BY user_id
ON CONFLICT (user_id) DO NOTHING;
