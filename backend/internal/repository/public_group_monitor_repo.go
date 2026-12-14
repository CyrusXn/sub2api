package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

func (r *channelMonitorV2Repository) ListPublicGroupMonitorConfig(ctx context.Context) (map[int64]service.PublicGroupMonitorConfig, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT c.group_id,c.enabled,c.model,c.platform,c.idle_minutes,c.quiz_minutes,c.quiz_model,c.quiz_platform
 FROM public_group_monitor_config c JOIN groups g ON g.id=c.group_id
 WHERE g.deleted_at IS NULL AND NOT g.is_exclusive AND g.status='active'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64]service.PublicGroupMonitorConfig)
	for rows.Next() {
		var c service.PublicGroupMonitorConfig
		if err := rows.Scan(&c.GroupID, &c.Enabled, &c.Model, &c.Platform, &c.IdleMinutes, &c.QuizMinutes, &c.QuizModel, &c.QuizPlatform); err != nil {
			return nil, err
		}
		out[c.GroupID] = c
	}
	return out, rows.Err()
}

func (r *channelMonitorV2Repository) SavePublicGroupMonitorConfigs(ctx context.Context, configs []service.PublicGroupMonitorConfig) error {
	data, err := json.Marshal(configs)
	if err != nil {
		return err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `INSERT INTO public_group_monitor_config (group_id,enabled,model,platform,idle_minutes,quiz_minutes,quiz_model,quiz_platform)
 SELECT g.id,i.enabled,i.model,i.platform,i.idle_minutes,i.quiz_minutes,i.quiz_model,i.quiz_platform
 FROM jsonb_to_recordset($1::jsonb) AS i(group_id bigint,enabled boolean,model text,platform text,idle_minutes int,quiz_minutes int,quiz_model text,quiz_platform text)
 JOIN groups g ON g.id=i.group_id AND NOT g.is_exclusive AND g.deleted_at IS NULL AND g.status='active'
 ORDER BY g.id
 ON CONFLICT(group_id) DO UPDATE SET enabled=EXCLUDED.enabled, model=EXCLUDED.model, platform=EXCLUDED.platform,
 idle_minutes=EXCLUDED.idle_minutes, quiz_minutes=EXCLUDED.quiz_minutes,
 quiz_model=EXCLUDED.quiz_model, quiz_platform=EXCLUDED.quiz_platform`, string(data))
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != int64(len(configs)) {
		return service.ErrPublicGroupMonitorConfig
	}
	return tx.Commit()
}

// 仅按终态真实请求归并；恢复的上游尝试（下游状态 <400）不算失败。
// 只使用服务端实际 Flush 的首字（含空格），旧记录不以不同口径的上游首字冒充。
const publicGroupMonitorTrafficCTEs = `
WITH targets AS MATERIALIZED (
 SELECT DISTINCT i.group_id, i.model, g.name ~* '` + service.PublicMonitorLunaGroupPattern + `' AS luna_group
 FROM unnest($3::bigint[], $4::text[]) i(group_id,model)
 JOIN groups g ON g.id=i.group_id AND NOT g.is_exclusive AND g.deleted_at IS NULL AND g.status='active'
 LEFT JOIN public_group_monitor_config c ON c.group_id=g.id WHERE coalesce(c.enabled,true)
), errors AS MATERIALIZED (
 SELECT DISTINCT ON (e.group_id,coalesce(e.user_id,0),coalesce(nullif(e.request_id,''),'error:'||e.id))
 e.id,e.group_id,e.user_id,e.request_id,e.created_at,t.model,e.account_id,e.status_code
 FROM ops_error_logs e JOIN targets t ON t.group_id=e.group_id AND t.model=coalesce(nullif(e.requested_model,''),e.model)
 WHERE e.created_at >= $1 AND e.created_at < $2 AND NOT e.is_count_tokens AND coalesce(e.request_type,0) IN (0,1,2,3)
 AND (t.luna_group OR NOT (concat_ws(' ',e.requested_model,e.model,e.upstream_model) ~* '` + service.PublicMonitorLunaModelPattern + `'))
 AND e.error_phase IN ('upstream','routing','scheduler','account_auth','network','internal')
 AND (e.status_code >= 500 OR e.status_code=429 OR e.error_phase='account_auth' AND e.status_code IN (401,403))
 ORDER BY e.group_id,coalesce(e.user_id,0),coalesce(nullif(e.request_id,''),'error:'||e.id),e.created_at DESC,e.id DESC
), successes AS (
 SELECT u.group_id,u.user_id,u.api_key_id,u.request_id,u.created_at,u.first_packet_ms AS first_ms,t.model,u.account_id,u.first_token_ms,u.client_first_packet_ms
 FROM usage_logs u JOIN targets t ON t.group_id=u.group_id AND t.model=coalesce(nullif(u.requested_model,''),u.model)
 WHERE u.created_at >= $1 AND u.created_at < $2 AND coalesce(u.request_type,0) IN (0,1,2,3)
 AND (t.luna_group OR NOT (concat_ws(' ',u.requested_model,u.model,u.upstream_model,u.upstream_response_model,u.model_mapping_chain) ~* '` + service.PublicMonitorLunaModelPattern + `'))
 AND u.image_count=0 AND u.video_count=0
 AND NOT EXISTS (SELECT 1 FROM errors e WHERE e.group_id=u.group_id AND e.user_id=u.user_id AND e.request_id=nullif(u.request_id,''))
)`

const publicGroupMonitorTrafficSQL = publicGroupMonitorTrafficCTEs + `,
events(group_id,created_at,first_ms,succeeded) AS (
 SELECT group_id,created_at,first_ms,true FROM successes UNION ALL SELECT group_id,created_at,NULL,false FROM errors
), minutes AS (
 SELECT group_id,date_trunc('minute',created_at) AS bucket,bool_or(succeeded) AS succeeded,
 min(first_ms) FILTER(WHERE first_ms>=0) AS latency_ms FROM events GROUP BY 1,2
)
INSERT INTO public_group_monitor_points(group_id,source,checked_at,status,latency_ms)
SELECT group_id,'traffic',bucket+interval '1 minute',CASE WHEN NOT succeeded THEN 'error' WHEN latency_ms<10000 THEN 'operational'
 ELSE 'degraded' END,latency_ms FROM minutes`

// 留两分钟给异步记账。仅在新故障开始时通知，历史回填与连续失败不重复通知。
const publicGroupMonitorNotifySQL = `
INSERT INTO announcements(title,content,status,notify_mode,targeting,ends_at)
SELECT left('` + service.MonitorAlertAnnouncementTitlePrefix + `'||g.name,200),
 '公开文字分组「'||g.name||'」在北京时间 '||to_char((p.checked_at-interval '1 minute') AT TIME ZONE 'Asia/Shanghai','YYYY-MM-DD HH24:MI')||
 ' 的请求全部失败，请检查该分组下的账号与上游状态。',
 'active','silent','{"admin_only":true,"any_of":[{}]}'::jsonb,now()+interval '7 days'
FROM public_group_monitor_points p JOIN groups g ON g.id=p.group_id
WHERE p.source='traffic' AND p.status='error' AND p.checked_at>$1 AND p.checked_at<=$2
AND g.deleted_at IS NULL AND NOT g.is_exclusive AND g.status='active'
AND (SELECT prev.status FROM public_group_monitor_points prev
 WHERE prev.group_id=p.group_id AND prev.source='traffic' AND prev.checked_at<p.checked_at
 AND prev.checked_at>=p.checked_at-interval '1 hour' ORDER BY prev.checked_at DESC LIMIT 1) IS DISTINCT FROM 'error'`

func (r *channelMonitorV2Repository) CollectPublicGroupMonitor(ctx context.Context, groups []service.PublicGroupMonitorGroup, end time.Time) error {
	ids, models := []int64{}, []string{}
	for _, g := range groups {
		if !g.Enabled {
			continue
		}
		for _, m := range g.Models {
			ids = append(ids, g.GroupID)
			models = append(models, m.Model)
		}
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var locked bool
	if err := tx.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock(28520261209)`).Scan(&locked); err != nil || !locked {
		return err
	}
	var through sql.NullTime
	if err := tx.QueryRowContext(ctx, `SELECT collected_through FROM public_group_monitor_collection WHERE singleton`).Scan(&through); err != nil {
		return err
	}
	if through.Valid && !through.Time.Before(end) {
		return nil
	}
	// 重采最近的已完成分钟容纳异步用量写入。部署后初次采集最近一小时。
	start := end.Add(-time.Hour)
	if through.Valid && through.Time.Add(-5*time.Minute).After(start) {
		start = through.Time.Add(-5 * time.Minute)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM public_group_monitor_points WHERE source='traffic' AND checked_at>$1 AND checked_at<=$2`, start, end); err != nil {
		return err
	}
	if len(ids) > 0 {
		if _, err := tx.ExecContext(ctx, publicGroupMonitorTrafficSQL, start, end, pq.Array(ids), pq.Array(models)); err != nil {
			return err
		}
		if through.Valid {
			// 不因停机恢复补发历史告警，只通知近期已完成的分钟。
			notifyFrom := through.Time.Add(-2 * time.Minute)
			if floor := end.Add(-5 * time.Minute); notifyFrom.Before(floor) {
				notifyFrom = floor
			}
			if _, err := tx.ExecContext(ctx, publicGroupMonitorNotifySQL, notifyFrom, end.Add(-2*time.Minute)); err != nil {
				return err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE public_group_monitor_collection SET collected_through=$1 WHERE singleton`, end); err != nil {
		return err
	}
	// 每轮只重算一小时历史，不集中扫描使用记录，也不补发历史告警。
	if err := repairPublicGroupMonitorTraffic(ctx, tx, ids, models, start, end); err != nil {
		return err
	}
	if end.Minute() == 0 {
		// 只保留一个过期的状态锚点；无流量也不把最近实测改为等待检测。
		if _, err := tx.ExecContext(ctx, `DELETE FROM public_group_monitor_points p WHERE p.checked_at<$1
 AND (p.source='quiz' OR p.status IS NULL OR p.status='unknown' OR EXISTS (
   SELECT 1 FROM public_group_monitor_points newer WHERE newer.group_id=p.group_id AND newer.source IN ('traffic','probe')
   AND newer.status IN ('operational','degraded','error') AND (newer.checked_at>p.checked_at OR (newer.checked_at=p.checked_at AND newer.source<p.source))
 ))`, end.AddDate(0, 0, -8)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func repairPublicGroupMonitorTraffic(ctx context.Context, tx *sql.Tx, ids []int64, models []string, start, now time.Time) error {
	var lower, upper sql.NullTime
	if err := tx.QueryRowContext(ctx, `SELECT lower(luna_repair), upper(luna_repair) FROM public_group_monitor_collection WHERE singleton`).Scan(&lower, &upper); err != nil {
		return err
	}
	if !lower.Valid || !upper.Valid {
		return nil
	}
	floor := now.AddDate(0, 0, -8)
	if !upper.Time.After(floor) {
		_, err := tx.ExecContext(ctx, `UPDATE public_group_monitor_collection SET luna_repair=NULL WHERE singleton`)
		return err
	}
	// 优先修复较近的历史。不覆盖本轮已采过的分钟，也不重建已过保留期的数据。
	from := upper.Time.Add(-time.Hour)
	if lower.Time.After(from) {
		from = lower.Time
	}
	if floor.After(from) {
		from = floor
	}
	to := upper.Time
	if start.Before(to) {
		to = start
	}
	if from.Before(to) {
		if _, err := tx.ExecContext(ctx, `DELETE FROM public_group_monitor_points WHERE source='traffic' AND checked_at>$1 AND checked_at<=$2 AND group_id=ANY($3)`, from, to, pq.Array(ids)); err != nil {
			return err
		}
		if len(ids) > 0 {
			if _, err := tx.ExecContext(ctx, publicGroupMonitorTrafficSQL, from, to, pq.Array(ids), pq.Array(models)); err != nil {
				return err
			}
		}
	}
	_, err := tx.ExecContext(ctx, `UPDATE public_group_monitor_collection
	 SET luna_repair = CASE WHEN lower(luna_repair) < $1 THEN tstzrange(lower(luna_repair),$1,'(]') END WHERE singleton`, from)
	return err
}

func (r *channelMonitorV2Repository) ReadPublicGroupMonitor(ctx context.Context, groups []service.PublicGroupMonitorGroup, now time.Time, hours int) (map[int64][]service.PublicGroupMonitorPoint, error) {
	ids := []int64{}
	for _, g := range groups {
		if g.Enabled {
			ids = append(ids, g.GroupID)
		}
	}
	out := make(map[int64][]service.PublicGroupMonitorPoint, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := r.db.QueryContext(ctx, `SELECT p.group_id,p.source,p.status,p.latency_ms,p.checked_at,p.model,p.platform,
 CASE WHEN p.source='quiz' AND p.status='operational' THEN p.result_text ELSE '' END AS result_text
 FROM public_group_monitor_points p JOIN groups g ON g.id=p.group_id AND NOT g.is_exclusive AND g.status='active' AND g.deleted_at IS NULL
 LEFT JOIN public_group_monitor_config c ON c.group_id=g.id
 WHERE p.group_id=ANY($1) AND p.status IS NOT NULL AND coalesce(c.enabled,true)
 AND (p.checked_at >= $2 OR p.source='quiz')
 UNION ALL
 SELECT * FROM (
   SELECT DISTINCT ON (p.group_id,p.source,p.model,p.platform)
     p.group_id,p.source,p.status,p.latency_ms,p.checked_at,p.model,p.platform,''::text AS result_text
   FROM public_group_monitor_points p JOIN groups g ON g.id=p.group_id AND NOT g.is_exclusive AND g.status='active' AND g.deleted_at IS NULL
   LEFT JOIN public_group_monitor_config c ON c.group_id=g.id
   WHERE p.group_id=ANY($1) AND p.source IN ('traffic','probe') AND p.status IN ('operational','degraded','error')
   AND coalesce(c.enabled,true) AND p.checked_at < $2
   ORDER BY p.group_id,p.source,p.model,p.platform,p.checked_at DESC
 ) anchor
 ORDER BY checked_at DESC,source`, pq.Array(ids), now.Add(-time.Duration(max(24, hours))*time.Hour))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p service.PublicGroupMonitorPoint
		if err := rows.Scan(&p.GroupID, &p.Source, &p.Status, &p.LatencyMs, &p.CheckedAt, &p.Model, &p.Platform, &p.ResultText); err != nil {
			return nil, err
		}
		out[p.GroupID] = append(out[p.GroupID], p)
	}
	return out, rows.Err()
}

func (r *channelMonitorV2Repository) ClaimPublicGroupMonitor(ctx context.Context, g service.PublicGroupMonitorGroup, end time.Time, source string) (bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	// 占位先落库。蓝绿多实例、崩溃和重试均不能在同一个间隔重复发请求。
	var locked bool
	if err := tx.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock(28520261210)`).Scan(&locked); err != nil || !locked {
		return false, err
	}
	model := g.SelectedMonitorModel(source)
	result, err := tx.ExecContext(ctx, `INSERT INTO public_group_monitor_points(group_id,source,checked_at,model,platform)
 SELECT g.id,$2,$3,$4,$5 FROM groups g CROSS JOIN public_group_monitor_collection w
 LEFT JOIN public_group_monitor_config c ON c.group_id=g.id
 WHERE g.id=$1 AND g.deleted_at IS NULL AND NOT g.is_exclusive AND g.status='active' AND coalesce(c.enabled,true)
 AND coalesce(c.model,'')=$6 AND coalesce(c.platform,'')=$7 AND coalesce(c.idle_minutes,60)=$8 AND coalesce(c.quiz_minutes,0)=$9
 AND coalesce(c.quiz_model,'')=$10 AND coalesce(c.quiz_platform,'')=$11
 AND w.collected_through >= $3
 AND ($2='quiz' AND $9>0 AND $10<>'' OR $2='probe' AND w.started_at<=$3::timestamptz-make_interval(mins=>$8))
 AND (SELECT count(*) FROM public_group_monitor_points p WHERE p.source<>'traffic' AND p.checked_at=$3) < 4
 AND NOT EXISTS (SELECT 1 FROM public_group_monitor_points p WHERE p.group_id=g.id
   AND ((p.source=$2 AND p.model=$4 AND p.platform=$5) OR ($2='probe' AND p.source='traffic'))
   AND p.checked_at > $3::timestamptz-make_interval(mins=>CASE WHEN $2='quiz' THEN $9 ELSE $8 END))
 ON CONFLICT DO NOTHING`, g.GroupID, source, end, model.Model, model.Platform, g.Model, g.Platform, g.IdleMinutes, g.QuizMinutes, g.QuizModel, g.QuizPlatform)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, tx.Commit()
}

func (r *channelMonitorV2Repository) FinishPublicGroupMonitor(ctx context.Context, p service.PublicGroupMonitorPoint) error {
	attempts := "[]"
	if len(p.Attempts) > 0 {
		data, err := json.Marshal(p.Attempts)
		if err != nil {
			return err
		}
		attempts = string(data)
		// 兼容老点位和单账号智力检测，不重复计入探针最后一次的成本。
		p.AttemptedAt, p.EstimatedCost = nil, nil
	}
	_, err := r.db.ExecContext(ctx, `WITH finished AS (
UPDATE public_group_monitor_points SET status=$4, latency_ms=$5, account_id=$6, account_name=$7, result_text=$8, attempted_at=$9, estimated_cost=$10, probe_message=$11
WHERE group_id=$1 AND source=$2 AND checked_at=$3 AND status IS NULL RETURNING group_id,source,checked_at
)
INSERT INTO public_group_monitor_probe_attempts(group_id,source,checked_at,ordinal,attempted_at,estimated_cost,detail)
SELECT f.group_id,f.source,f.checked_at,a.ordinal,(a.detail->>'attempted_at')::timestamptz,(a.detail->>'estimated_cost')::double precision,
 a.detail-'attempted_at'-'estimated_cost'
FROM finished f CROSS JOIN jsonb_array_elements($12::jsonb) WITH ORDINALITY AS a(detail,ordinal)`, p.GroupID, p.Source, p.CheckedAt, p.Status, p.LatencyMs, nullableMonitorAccountID(p.AccountID), p.AccountName, p.ResultText, p.AttemptedAt, p.EstimatedCost, p.Message, attempts)
	return err
}

func (r *channelMonitorV2Repository) ReadPublicGroupMonitorCost(ctx context.Context, start, end time.Time, sources []string) ([]service.PublicGroupMonitorCostSource, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT source, count(*), count(estimated_cost), sum(estimated_cost) FROM (
 SELECT source,estimated_cost FROM public_group_monitor_points
 WHERE source IN ('probe','quiz') AND source=ANY($3::text[]) AND attempted_at >= $1 AND attempted_at < $2
 UNION ALL
 SELECT source,estimated_cost FROM public_group_monitor_probe_attempts
 WHERE 'probe'=ANY($3::text[]) AND attempted_at >= $1 AND attempted_at < $2
) attempts
GROUP BY source`, start, end, pq.Array(sources))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []service.PublicGroupMonitorCostSource
	for rows.Next() {
		var row service.PublicGroupMonitorCostSource
		if err := rows.Scan(&row.Source, &row.Attempts, &row.PricedAttempts, &row.EstimatedCost); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func nullableMonitorAccountID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

func (r *channelMonitorV2Repository) ReadPublicGroupMonitorDetail(ctx context.Context, groupID int64, source string, checkedAt time.Time, models []string) (*service.PublicGroupMonitorDetail, error) {
	detail := &service.PublicGroupMonitorDetail{Records: []service.PublicGroupMonitorRequestDetail{}}
	var point service.PublicGroupMonitorPoint
	var pointAccountID sql.NullInt64
	var probeAttempts []byte
	err := r.db.QueryRowContext(ctx, `SELECT p.group_id,p.source,p.status,p.latency_ms,p.checked_at,p.model,p.platform,p.account_id,p.account_name,p.result_text,p.probe_message,
 coalesce((SELECT jsonb_agg(a.detail ORDER BY a.ordinal) FROM public_group_monitor_probe_attempts a
   WHERE a.group_id=p.group_id AND a.source=p.source AND a.checked_at=p.checked_at),'[]'::jsonb)
FROM public_group_monitor_points p JOIN groups g ON g.id=p.group_id
LEFT JOIN public_group_monitor_config c ON c.group_id=g.id
WHERE p.group_id=$1 AND p.source=$2 AND p.checked_at=$3 AND (p.status IN ('operational','degraded','error') OR p.source='probe' AND p.status='unknown')
AND coalesce(c.enabled,true) AND NOT g.is_exclusive AND g.status='active' AND g.deleted_at IS NULL`, groupID, source, checkedAt).Scan(
		&point.GroupID, &point.Source, &point.Status, &point.LatencyMs, &point.CheckedAt, &point.Model, &point.Platform, &pointAccountID, &point.AccountName, &point.ResultText, &point.Message, &probeAttempts)
	if err != nil {
		return nil, err
	}
	if pointAccountID.Valid {
		point.AccountID = pointAccountID.Int64
	}
	detail.Point = service.PublicGroupMonitorRequestDetail{Source: source, CreatedAt: point.CheckedAt, Status: point.Status, Model: point.Model, AccountName: point.AccountName, AccountID: point.AccountID, ResultText: point.ResultText, FirstPacketMs: point.LatencyMs, Message: point.Message}
	detail.CorrectAnswer = source == "quiz" && point.Status == "operational" && strings.TrimSpace(point.ResultText) == "21"
	if source == "probe" {
		if err := json.Unmarshal(probeAttempts, &detail.Records); err != nil {
			return nil, err
		}
		return detail, nil
	}
	if source != "traffic" || len(models) == 0 {
		return detail, nil
	}
	ids := make([]int64, len(models))
	for i := range ids {
		ids[i] = groupID
	}
	rows, err := r.db.QueryContext(ctx, publicGroupMonitorTrafficCTEs+`, selected AS MATERIALIZED (
 SELECT u.created_at,'operational' AS status,u.model,u.account_id,u.first_ms,u.first_token_ms,u.client_first_packet_ms,
   NULL::bigint AS error_id,u.group_id,u.user_id,u.api_key_id,u.request_id FROM successes u
 UNION ALL
 SELECT e.created_at,'error',e.model,e.account_id,NULL,NULL,NULL,e.id,e.group_id,e.user_id,NULL,e.request_id FROM errors e
 ORDER BY 1 DESC LIMIT 201
)
SELECT s.created_at,s.status,s.model,coalesce(a.name,''),s.account_id,s.first_ms,s.first_token_ms,s.client_first_packet_ms,
 coalesce(e.status_code,0),coalesce(e.upstream_status_code,0),coalesce(e.error_phase,''),coalesce(e.error_message,''),
 coalesce(e.upstream_error_message,''),coalesce(e.upstream_errors,recovered.attempts,'[]'::jsonb)
FROM selected s LEFT JOIN accounts a ON a.id=s.account_id LEFT JOIN ops_error_logs e ON e.id=s.error_id
LEFT JOIN LATERAL (
 SELECT coalesce(nullif(nullif(log.upstream_errors,'null'::jsonb),'[]'::jsonb),
   CASE WHEN log.account_id IS NOT NULL AND log.account_id<>s.account_id THEN jsonb_build_array(jsonb_build_object(
    'account_id',log.account_id,'account_name',coalesce(ra.name,''),'stage',log.error_phase,
    'upstream_status_code',coalesce(log.upstream_status_code,0),'message',coalesce(log.upstream_error_message,log.error_message,''))) END) AS attempts
 FROM ops_error_logs log LEFT JOIN accounts ra ON ra.id=log.account_id
 WHERE s.error_id IS NULL AND log.group_id=s.group_id AND log.user_id=s.user_id AND log.api_key_id=s.api_key_id
   AND (log.request_id=nullif(s.request_id,'') OR
     left(s.request_id,6)='local:' AND log.request_id=nullif(substr(s.request_id,7),'') OR
     left(s.request_id,7)='client:' AND log.client_request_id=nullif(substr(s.request_id,8),''))
   AND log.status_code BETWEEN 200 AND 299
   AND NOT log.is_count_tokens AND coalesce(log.request_type,0) IN (0,1,2,3)
   AND coalesce(nullif(log.requested_model,''),log.model)=s.model
   AND log.created_at >= $1::timestamptz-interval '2 minutes' AND log.created_at < $2::timestamptz+interval '2 minutes'
 ORDER BY log.created_at DESC,log.id DESC LIMIT 1
) recovered ON true ORDER BY s.created_at DESC`, checkedAt.Add(-time.Minute), checkedAt, pq.Array(ids), pq.Array(models))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(detail.Records) == 200 {
			detail.Truncated = true
			break
		}
		var row service.PublicGroupMonitorRequestDetail
		var accountID sql.NullInt64
		var firstPacket, firstToken, clientFirst sql.NullInt64
		var statusCode, upstreamStatusCode int
		var message, upstreamMessage string
		var attempts []byte
		if err := rows.Scan(&row.CreatedAt, &row.Status, &row.Model, &row.AccountName, &accountID, &firstPacket, &firstToken, &clientFirst,
			&statusCode, &upstreamStatusCode, &row.Phase, &message, &upstreamMessage, &attempts); err != nil {
			return nil, err
		}
		row.Source = source
		if accountID.Valid {
			row.AccountID = accountID.Int64
		}
		if firstPacket.Valid {
			v := firstPacket.Int64
			row.FirstPacketMs = &v
		}
		if firstToken.Valid {
			v := firstToken.Int64
			row.FirstTokenMs = &v
		}
		if clientFirst.Valid {
			v := clientFirst.Int64
			row.ClientFirstPacketMs = &v
		}
		addPublicMonitorTrafficDiagnostics(&row, statusCode, upstreamStatusCode, message, upstreamMessage, attempts)
		detail.Records = append(detail.Records, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return detail, nil
}

func addPublicMonitorTrafficDiagnostics(row *service.PublicGroupMonitorRequestDetail, code, upstreamCode int, message, upstreamMessage string, raw []byte) {
	if row.Status == service.MonitorStatusError {
		if upstreamCode > 0 && upstreamCode != code {
			message = formatPublicMonitorHTTP(upstreamCode, upstreamMessage) + " · " + message
		} else if upstreamMessage != "" && upstreamMessage != message {
			message = strings.Trim(strings.Join([]string{upstreamMessage, message}, " · "), " ·")
		}
		row.Message = formatPublicMonitorHTTP(code, message)
	}
	var events []*service.OpsUpstreamErrorEvent
	if json.Unmarshal(raw, &events) != nil {
		return // 历史损坏的尝试数组不影响监控请求本身的详情。
	}
	for _, event := range events {
		if event == nil || event.AccountID <= 0 {
			continue
		}
		createdAt := row.CreatedAt
		if event.AtUnixMs > 0 {
			createdAt = time.UnixMilli(event.AtUnixMs)
		}
		message := event.Message
		if message == "" {
			message = event.Reason
		}
		row.Attempts = append(row.Attempts, service.PublicGroupMonitorRequestDetail{
			Source: "traffic", CreatedAt: createdAt, Status: service.MonitorStatusError, Model: row.Model,
			AccountID: event.AccountID, AccountName: event.AccountName, Phase: event.Stage,
			Message: formatPublicMonitorHTTP(event.UpstreamStatusCode, message),
		})
	}
}

func formatPublicMonitorHTTP(code int, message string) string {
	message = service.RedactPublicGroupMonitorMessage(message)
	if code <= 0 {
		return message
	}
	status := fmt.Sprintf("HTTP %d", code)
	if message == "" || message == status {
		return status
	}
	return status + " · " + message
}

func (r *channelMonitorV2Repository) ReadPublicGroupMonitorProbePriority(ctx context.Context) (service.PublicGroupMonitorProbePriority, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT platform,models FROM public_group_monitor_probe_priority`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(service.PublicGroupMonitorProbePriority)
	for rows.Next() {
		var platform string
		var models []string
		if err := rows.Scan(&platform, pq.Array(&models)); err != nil {
			return nil, err
		}
		result[platform] = models
	}
	return result, rows.Err()
}

func (r *channelMonitorV2Repository) SavePublicGroupMonitorProbePriority(ctx context.Context, platform string, models []string) error {
	if len(models) == 0 {
		_, err := r.db.ExecContext(ctx, `DELETE FROM public_group_monitor_probe_priority WHERE platform=$1`, platform)
		return err
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO public_group_monitor_probe_priority(platform,models) VALUES($1,$2)
ON CONFLICT(platform) DO UPDATE SET models=EXCLUDED.models`, platform, pq.Array(models))
	return err
}
