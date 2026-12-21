-- 只保存有界、脱敏的排查摘要，不恢复已移除的请求回放数据。旧记录保持 NULL。
ALTER TABLE ops_error_logs ADD COLUMN IF NOT EXISTS failover_diagnostics TEXT;
