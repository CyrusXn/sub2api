-- 从最近的历史分钟向前按小时修复 Luna 过滤口径；迁移本身不扫描请求日志。
ALTER TABLE public_group_monitor_collection ADD COLUMN luna_repair tstzrange;
UPDATE public_group_monitor_collection
SET luna_repair = tstzrange(
    greatest(collected_through - interval '8 days', date_trunc('minute', started_at) - interval '1 hour'),
    collected_through,
    '(]'
)
WHERE singleton AND collected_through IS NOT NULL;
