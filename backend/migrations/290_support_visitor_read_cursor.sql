-- 只记录访客实际确认过的人工消息；历史会话没有已读证据。
ALTER TABLE support_conversations
    ADD COLUMN IF NOT EXISTS visitor_read_staff_id BIGINT NOT NULL DEFAULT 0;
