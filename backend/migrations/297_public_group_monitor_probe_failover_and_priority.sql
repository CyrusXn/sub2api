-- 每个分组仍只有一个监控结果；独立保存有序切号明细及每笔出站成本。
ALTER TABLE public_group_monitor_points
    ADD COLUMN probe_message text NOT NULL DEFAULT '';

CREATE TABLE public_group_monitor_probe_attempts (
    group_id bigint NOT NULL,
    source text NOT NULL DEFAULT 'probe' CHECK (source = 'probe'),
    checked_at timestamptz NOT NULL,
    ordinal bigint NOT NULL,
    attempted_at timestamptz,
    estimated_cost double precision,
    detail jsonb NOT NULL,
    PRIMARY KEY (group_id, source, checked_at, ordinal),
    FOREIGN KEY (group_id, source, checked_at) REFERENCES public_group_monitor_points(group_id, source, checked_at) ON DELETE CASCADE
);

CREATE INDEX public_group_monitor_probe_attempts_cost_idx ON public_group_monitor_probe_attempts (attempted_at)
    WHERE attempted_at IS NOT NULL;

CREATE TABLE public_group_monitor_probe_priority (
    platform text PRIMARY KEY,
    models text[] NOT NULL CHECK (cardinality(models) BETWEEN 1 AND 100)
);
