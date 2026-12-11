ALTER TABLE support_messages ADD COLUMN IF NOT EXISTS recalled boolean NOT NULL DEFAULT false;
