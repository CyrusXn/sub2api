-- NULL 保留旧密钥的单组调度方式，已有密钥不自动扩大可用范围。
ALTER TABLE api_keys ADD COLUMN IF NOT EXISTS routing JSONB;
