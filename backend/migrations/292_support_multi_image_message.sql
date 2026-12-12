-- 一条客服消息允许按顺序关联多张图片，旧消息统一为第 0 张。
ALTER TABLE support_message_images DROP CONSTRAINT IF EXISTS support_message_images_pkey;
ALTER TABLE support_message_images ADD COLUMN IF NOT EXISTS image_index INTEGER NOT NULL DEFAULT 0;
ALTER TABLE support_message_images ADD PRIMARY KEY (message_id, image_index);
