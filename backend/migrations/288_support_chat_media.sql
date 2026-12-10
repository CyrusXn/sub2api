-- 历史转接会话保留数据，但人工端只读取转接开始后的消息。
ALTER TABLE support_conversations ADD COLUMN IF NOT EXISTS human_start_id BIGINT NOT NULL DEFAULT 0;
UPDATE support_conversations c SET human_start_id=COALESCE((SELECT MIN(id) FROM support_messages
    WHERE conversation_id=c.id AND role='system'), 0)
WHERE c.mode='human' AND c.kind='general';

CREATE TABLE IF NOT EXISTS support_message_images (
    message_id BIGINT PRIMARY KEY REFERENCES support_messages(id) ON DELETE CASCADE,
    content BYTEA NOT NULL CHECK (octet_length(content) BETWEEN 1 AND 1048576)
);
