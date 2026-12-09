CREATE TABLE public_group_monitor_config (
    group_id bigint PRIMARY KEY REFERENCES groups(id) ON DELETE CASCADE,
    enabled boolean NOT NULL DEFAULT true,
    model text NOT NULL DEFAULT '',
    platform text NOT NULL DEFAULT '',
    idle_minutes integer NOT NULL DEFAULT 60 CHECK (idle_minutes BETWEEN 10 AND 1440),
    quiz_minutes integer NOT NULL DEFAULT 0 CHECK (quiz_minutes = 0 OR quiz_minutes BETWEEN 5 AND 10080)
);

CREATE TABLE public_group_monitor_points (
    group_id bigint NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
    checked_at timestamptz NOT NULL,
    source text NOT NULL CHECK (source IN ('traffic', 'probe', 'quiz')),
    status text CHECK (status IN ('operational', 'degraded', 'error', 'unknown')),
    latency_ms integer,
    model text NOT NULL DEFAULT '',
    platform text NOT NULL DEFAULT '',
    PRIMARY KEY (group_id, source, checked_at)
);

CREATE INDEX public_group_monitor_points_checked_at_idx ON public_group_monitor_points (checked_at);

CREATE TABLE public_group_monitor_collection (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    started_at timestamptz NOT NULL DEFAULT now(),
    collected_through timestamptz
);
INSERT INTO public_group_monitor_collection DEFAULT VALUES;
