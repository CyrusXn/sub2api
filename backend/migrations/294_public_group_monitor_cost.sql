ALTER TABLE public_group_monitor_points
    ADD COLUMN attempted_at timestamptz,
    ADD COLUMN estimated_cost double precision;

CREATE INDEX public_group_monitor_points_cost_idx
    ON public_group_monitor_points (attempted_at, source)
    WHERE source IN ('probe', 'quiz') AND attempted_at IS NOT NULL;
