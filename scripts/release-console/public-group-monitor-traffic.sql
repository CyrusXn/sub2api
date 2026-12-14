-- 预览只读导出；聚合口径与 publicGroupMonitorTrafficSQL 一致。
WITH targets AS MATERIALIZED (
 SELECT DISTINCT i.group_id, i.model, g.name ~* '(^|[^a-z0-9])luna[[:space:]_-]*(专用|only([^a-z0-9]|$))' AS luna_group FROM unnest($3::bigint[], $4::text[]) i(group_id,model)
 JOIN groups g ON g.id=i.group_id AND NOT g.is_exclusive AND g.deleted_at IS NULL AND g.status='active'
), errors AS MATERIALIZED (
 SELECT DISTINCT ON (e.group_id,coalesce(e.user_id,0),coalesce(nullif(e.request_id,''),'error:'||e.id))
 e.group_id, e.user_id, e.request_id, e.created_at
 FROM ops_error_logs e JOIN targets t ON t.group_id=e.group_id AND t.model=coalesce(nullif(e.requested_model,''),e.model)
 WHERE e.created_at >= $1 AND e.created_at < $2 AND NOT e.is_count_tokens AND coalesce(e.request_type,0) IN (0,1,2,3)
 AND (t.luna_group OR NOT (concat_ws(' ',e.requested_model,e.model,e.upstream_model) ~* '(^|[^a-z0-9])luna([^a-z0-9]|$)'))
 AND e.error_phase IN ('upstream','routing','scheduler','account_auth','network','internal')
 AND (e.status_code >= 500 OR e.status_code=429 OR e.error_phase='account_auth' AND e.status_code IN (401,403))
 ORDER BY e.group_id,coalesce(e.user_id,0),coalesce(nullif(e.request_id,''),'error:'||e.id),e.created_at DESC
), successes AS (
 SELECT u.group_id,u.created_at,u.first_packet_ms AS first_ms,true AS succeeded
 FROM usage_logs u JOIN targets t ON t.group_id=u.group_id AND t.model=coalesce(nullif(u.requested_model,''),u.model)
 WHERE u.created_at >= $1 AND u.created_at < $2 AND coalesce(u.request_type,0) IN (0,1,2,3)
 AND (t.luna_group OR NOT (concat_ws(' ',u.requested_model,u.model,u.upstream_model,u.upstream_response_model,u.model_mapping_chain) ~* '(^|[^a-z0-9])luna([^a-z0-9]|$)'))
 AND u.image_count=0 AND u.video_count=0
 AND NOT EXISTS (SELECT 1 FROM errors e WHERE e.group_id=u.group_id AND e.user_id=u.user_id AND e.request_id=nullif(u.request_id,''))
), events AS (
 SELECT * FROM successes UNION ALL SELECT group_id,created_at,NULL,false FROM errors
), minutes AS (
 SELECT group_id,date_trunc('minute',created_at) AS bucket,bool_or(succeeded) AS succeeded,
 min(first_ms) FILTER(WHERE first_ms>=0) AS latency_ms FROM events GROUP BY 1,2
)
SELECT coalesce(jsonb_agg(to_jsonb(p)),'[]'::jsonb) FROM (
SELECT group_id,bucket+interval '1 minute' AS checked_at,
 CASE WHEN NOT succeeded THEN 'error' WHEN latency_ms<10000 THEN 'operational'
 ELSE 'degraded' END AS status,latency_ms FROM minutes) p
