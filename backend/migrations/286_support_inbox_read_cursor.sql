ALTER TABLE support_conversations
    ADD COLUMN IF NOT EXISTS user_id BIGINT REFERENCES users(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS staff_read_visitor_id BIGINT NOT NULL DEFAULT 0;

-- 已回复的历史会话不重新计为未读；保留尚待人工处理的对话。
UPDATE support_conversations
SET staff_read_visitor_id = latest_visitor_id
WHERE mode = 'human' AND NOT needs_reply;

CREATE INDEX IF NOT EXISTS support_conversations_user_idx ON support_conversations (user_id) WHERE user_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS support_conversations_unread_idx ON support_conversations (updated_at DESC, id DESC)
    WHERE mode = 'human' AND latest_visitor_id > staff_read_visitor_id;
