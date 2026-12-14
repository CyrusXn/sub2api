-- 区分后端任务与仍可能由旧页面写入的历史记录，禁止旧接口覆盖后台生成状态。
ALTER TABLE model_quality_runs ADD COLUMN IF NOT EXISTS background BOOLEAN NOT NULL DEFAULT FALSE;
