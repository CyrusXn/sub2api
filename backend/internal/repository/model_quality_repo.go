package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

type modelQualityRepository struct{ db *sql.DB }

func NewModelQualityRepository(db *sql.DB) service.ModelQualityRepository {
	return &modelQualityRepository{db: db}
}

func (r *modelQualityRepository) Create(ctx context.Context, run *service.ModelQualityRun) error {
	if run.OfficialSlot != nil {
		err := r.db.QueryRowContext(ctx, `INSERT INTO model_quality_runs (user_id,api_key_id,author,group_name,model,theme,prompt,status,official_slot)
			VALUES ($1,$2,$3,$4,$5,'official',$6,'running',$7) ON CONFLICT DO NOTHING RETURNING id,created_at`, run.UserID, run.APIKeyID, run.Author, run.GroupName, run.Model, run.Prompt, run.OfficialSlot).Scan(&run.ID, &run.CreatedAt)
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrModelQualityAlreadyScheduled
		}
		return err
	}
	if run.Background {
		return r.db.QueryRowContext(ctx, `INSERT INTO model_quality_runs (user_id,api_key_id,author,group_name,model,theme,prompt,status,request_id,background)
			VALUES ($1,$2,$3,$4,$5,$6,$7,'running',$8,TRUE) RETURNING id,created_at`, run.UserID, run.APIKeyID, run.Author, run.GroupName, run.Model, run.Theme, run.Prompt, run.RequestID).Scan(&run.ID, &run.CreatedAt)
	}
	err := r.db.QueryRowContext(ctx, `INSERT INTO model_quality_runs (user_id, api_key_id, author, group_name, model, theme, prompt, status, content, error, account_id, created_at, request_id)
		SELECT $1,$2,$3,$4,$5,$6,$7,$8,$9,$10,COALESCE(u.account_id,e.account_id),COALESCE(u.created_at,NOW()),NULLIF($11,'')
		FROM (SELECT 1) seed LEFT JOIN LATERAL (
			SELECT account_id,created_at FROM usage_logs WHERE api_key_id=$2 AND user_id=$1 AND request_id='client:' || NULLIF($11,'') ORDER BY id DESC LIMIT 1
		) u ON TRUE
		LEFT JOIN LATERAL (
			SELECT account_id FROM ops_error_logs WHERE api_key_id=$2 AND user_id=$1 AND client_request_id=NULLIF($11,'') AND account_id IS NOT NULL ORDER BY id DESC LIMIT 1
		) e ON u.account_id IS NULL
		RETURNING id, created_at, COALESCE(account_id,0)`, run.UserID, run.APIKeyID, run.Author, run.GroupName, run.Model, run.Theme, run.Prompt, run.Status, run.Content, run.Error, run.RequestID).Scan(&run.ID, &run.CreatedAt, &run.AccountID)
	if err != nil {
		return err
	}
	return nil
}

const modelQualityStatusSQL = `CASE WHEN q.status='running' AND q.created_at < NOW() - INTERVAL '9 minutes' THEN 'failed' ELSE q.status END`

func (r *modelQualityRepository) Update(ctx context.Context, id, userID int64, status, content, requestID string) error {
	// 状态同时用于 varchar 列赋值和 CASE 比较，显式指定类型避免 PostgreSQL 推断冲突。
	result, err := r.db.ExecContext(ctx, `UPDATE model_quality_runs SET status=$3::varchar,content=$4,request_id=COALESCE(NULLIF($5,''),request_id),
		finished_at=CASE WHEN $3='running' THEN NULL ELSE NOW() END,
		error=CASE WHEN $3='failed' THEN '模型请求失败或已中断，请检查密钥、额度或上游账号状态' ELSE '' END
		WHERE id=$1 AND user_id=$2 AND status='running' AND deleted_at IS NULL AND NOT background`, id, userID, status, content, requestID)
	return modelQualityUpdateResult(result, err)
}

func (r *modelQualityRepository) UpdateBackground(ctx context.Context, id, userID int64, status, content, message string) error {
	result, err := r.db.ExecContext(ctx, `UPDATE model_quality_runs SET status=$3::varchar,content=$4,error=$5,
		finished_at=CASE WHEN $3='running' THEN NULL ELSE NOW() END
		WHERE id=$1 AND user_id=$2 AND status='running' AND deleted_at IS NULL AND background`, id, userID, status, content, message)
	return modelQualityUpdateResult(result, err)
}

func modelQualityUpdateResult(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return service.ErrModelQualityNotRunning
	}
	return nil
}

func (r *modelQualityRepository) Delete(ctx context.Context, id int64) error {
	// 清除结果正文但保留官 key 的小时占位，避免删除后定时器再次调用并计费。
	result, err := r.db.ExecContext(ctx, `UPDATE model_quality_runs SET deleted_at=NOW(),content='',prompt='',error=''
		WHERE id=$1 AND deleted_at IS NULL`, id)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return service.ErrModelQualityNotFound
	}
	return nil
}

func (r *modelQualityRepository) BatchDelete(ctx context.Context, ids []int64) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	result, err := r.db.ExecContext(ctx, `UPDATE model_quality_runs SET deleted_at=NOW(),content='',prompt='',error=''
		WHERE id=ANY($1::bigint[]) AND deleted_at IS NULL AND status <> 'running'`, pq.Array(ids))
	if err != nil {
		return 0, err
	}
	count, err := result.RowsAffected()
	return count, err
}

func (r *modelQualityRepository) matchingUsers(ctx context.Context, filter service.ModelQualityUserFilter) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT DISTINCT usr.id,COALESCE(usr.email,''),COALESCE(usr.username,'')
		FROM users usr JOIN model_quality_runs q ON q.user_id=usr.id AND q.deleted_at IS NULL
		WHERE usr.deleted_at IS NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []int64{}
	query := strings.ToLower(strings.TrimSpace(filter.Search))
	for rows.Next() {
		var id int64
		var email, username string
		if err := rows.Scan(&id, &email, &username); err != nil {
			return nil, err
		}
		// 复用页面的脱敏算法，普通用户不能通过搜索探测被隐藏的邮箱字符。
		if strings.Contains(strings.ToLower(service.MaskModelQualityAuthor(email)), query) ||
			(filter.Admin && (strings.Contains(strings.ToLower(email), query) || strings.Contains(strings.ToLower(username), query))) {
			ids = append(ids, id)
		}
	}
	return ids, rows.Err()
}

func (r *modelQualityRepository) List(ctx context.Context, page int, theme, status, group, model string, user service.ModelQualityUserFilter) ([]service.ModelQualityRun, int64, error) {
	where := ` WHERE q.deleted_at IS NULL AND ($1='' OR q.theme=$1) AND ($2='' OR (` + modelQualityStatusSQL + `)=$2) AND ($3='' OR q.group_name=$3) AND ($4='' OR q.model=$4)`
	args := []any{theme, status, group, model}
	// 在计数和分页前排除官key，防止用户端通过直连接口或总数看到管理记录。
	if !user.Admin {
		where += ` AND q.theme <> 'official'`
	}
	if strings.TrimSpace(user.Search) != "" {
		ids, err := r.matchingUsers(ctx, user)
		if err != nil {
			return nil, 0, err
		}
		where += ` AND q.user_id=ANY($5::bigint[])`
		args = append(args, pq.Array(ids))
	}
	var total int64
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM model_quality_runs q`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	offset := fmt.Sprintf("$%d", len(args)+1)
	args = append(args, (page-1)*12)
	// 用量与错误日志异步写入；读取时补查真实账号，不以创建时的查询结果作为终态。
	rows, err := r.db.QueryContext(ctx, `SELECT q.id,COALESCE(NULLIF(usr.email,''),''),q.group_name,q.model,q.theme,q.prompt,`+modelQualityStatusSQL+`,q.content,CASE WHEN q.status='running' AND q.created_at < NOW()-INTERVAL '9 minutes' THEN '检测已中断或超时，请重新发起' ELSE q.error END,COALESCE(q.account_id,u.account_id,e.account_id,0),COALESCE(a.name,''),q.created_at
		FROM (SELECT q.* FROM model_quality_runs q`+where+` ORDER BY q.created_at DESC,q.id DESC LIMIT 12 OFFSET `+offset+`) q
		LEFT JOIN users usr ON usr.id=q.user_id AND usr.deleted_at IS NULL
		LEFT JOIN LATERAL (
			SELECT u.account_id FROM usage_logs u WHERE u.api_key_id=q.api_key_id AND u.request_id='client:' || q.request_id AND u.user_id=q.user_id ORDER BY u.id DESC LIMIT 1
		) u ON q.account_id IS NULL
		LEFT JOIN LATERAL (
			SELECT e.account_id FROM ops_error_logs e WHERE e.api_key_id=q.api_key_id AND e.client_request_id=q.request_id AND e.user_id=q.user_id AND e.account_id IS NOT NULL ORDER BY e.id DESC LIMIT 1
		) e ON q.account_id IS NULL AND u.account_id IS NULL
		LEFT JOIN accounts a ON a.id=COALESCE(q.account_id,u.account_id,e.account_id)
		ORDER BY q.created_at DESC,q.id DESC`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	result := make([]service.ModelQualityRun, 0)
	for rows.Next() {
		var run service.ModelQualityRun
		if err := rows.Scan(&run.ID, &run.Author, &run.GroupName, &run.Model, &run.Theme, &run.Prompt, &run.Status, &run.Content, &run.Error, &run.AccountID, &run.AccountName, &run.CreatedAt); err != nil {
			return nil, 0, err
		}
		result = append(result, run)
	}
	return result, total, rows.Err()
}

func (r *modelQualityRepository) FilterOptions(ctx context.Context, theme string, admin bool) (service.ModelQualityFilterOptions, error) {
	options := service.ModelQualityFilterOptions{Groups: []string{}, Models: []string{}}
	// 筛选项来自整个分类，避免分页或当前筛选将可选分组、模型隐藏。
	rows, err := r.db.QueryContext(ctx, `SELECT DISTINCT group_name,model FROM model_quality_runs WHERE deleted_at IS NULL AND ($1='' OR theme=$1) AND ($2 OR theme <> 'official')`, theme, admin)
	if err != nil {
		return options, err
	}
	defer rows.Close()
	groups, models := map[string]bool{}, map[string]bool{}
	for rows.Next() {
		var group, model string
		if err := rows.Scan(&group, &model); err != nil {
			return options, err
		}
		if group != "" && !groups[group] {
			groups[group] = true
			options.Groups = append(options.Groups, group)
		}
		if model != "" && !models[model] {
			models[model] = true
			options.Models = append(options.Models, model)
		}
	}
	sort.Strings(options.Groups)
	sort.Strings(options.Models)
	return options, rows.Err()
}
