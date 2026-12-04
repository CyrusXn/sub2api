-- 只标记系统自动关闭且允许重试的故障；历史错误及手动关停不做回填。
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS error_recovery_after TIMESTAMPTZ;
