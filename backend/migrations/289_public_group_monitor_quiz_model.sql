-- 不从旧探针配置推断智力检测模型，避免升级后未经选择发起付费请求。
ALTER TABLE public_group_monitor_config
    ADD COLUMN quiz_model text NOT NULL DEFAULT '',
    ADD COLUMN quiz_platform text NOT NULL DEFAULT '';
