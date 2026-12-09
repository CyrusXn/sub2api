-- 游客访问凭证只存摘要；人工申领的联系方式与聊天消息分开保存。
CREATE TABLE IF NOT EXISTS support_conversations (
    id BIGSERIAL PRIMARY KEY,
    credential_hash TEXT NOT NULL UNIQUE,
    mode TEXT NOT NULL DEFAULT 'assistant' CHECK (mode IN ('assistant', 'human')),
    kind TEXT NOT NULL DEFAULT 'general' CHECK (kind IN ('general', 'trial')),
    contact TEXT NOT NULL DEFAULT '',
    needs_reply BOOLEAN NOT NULL DEFAULT FALSE,
    latest_visitor_id BIGINT NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS support_messages (
    id BIGSERIAL PRIMARY KEY,
    conversation_id BIGINT NOT NULL REFERENCES support_conversations(id) ON DELETE CASCADE,
    role TEXT NOT NULL CHECK (role IN ('visitor', 'assistant', 'staff', 'system')),
    body TEXT NOT NULL CHECK (char_length(body) BETWEEN 1 AND 1600),
    ai_allowed BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS support_messages_conversation_idx ON support_messages (conversation_id, id);
CREATE INDEX IF NOT EXISTS support_conversations_updated_idx ON support_conversations (updated_at);
CREATE INDEX IF NOT EXISTS support_conversations_inbox_idx ON support_conversations (needs_reply DESC, updated_at DESC, id DESC) WHERE mode = 'human';
