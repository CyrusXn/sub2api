ALTER TABLE public_group_monitor_points
    ADD COLUMN account_id bigint,
    ADD COLUMN account_name text NOT NULL DEFAULT '',
    ADD COLUMN result_text text NOT NULL DEFAULT '';
