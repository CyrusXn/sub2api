package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

type alertEmailOutboxRepository struct {
	db *sql.DB
}

func NewAlertEmailOutboxRepository(db *sql.DB) service.AlertEmailOutboxRepository {
	return &alertEmailOutboxRepository{db: db}
}

// EnqueueAlertEmail 保留首次写入的聚合截止时间，重复业务事件不会重开时间窗。
func (r *alertEmailOutboxRepository) EnqueueAlertEmail(ctx context.Context, input *service.AlertEmailOutboxInput) error {
	if r == nil || r.db == nil {
		return errors.New("告警邮件队列仓储未初始化")
	}
	if input == nil || input.CreatedAt.IsZero() || input.AvailableAt.IsZero() {
		return errors.New("告警邮件队列内容无效")
	}
	_, err := balanceAlertExecutor(ctx, r.db).ExecContext(ctx, `
INSERT INTO alert_email_outbox (
    source_type, source_id, source_key, alert_type, recipient_email,
    subject, body_html, aggregate_until, available_at, created_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
ON CONFLICT (source_type, source_key, recipient_email) DO NOTHING`,
		strings.TrimSpace(input.SourceType), strings.TrimSpace(input.SourceID), strings.TrimSpace(input.SourceKey),
		strings.TrimSpace(input.AlertType), strings.ToLower(strings.TrimSpace(input.Recipient)),
		strings.TrimSpace(input.Subject), strings.TrimSpace(input.BodyHTML), input.AvailableAt.UTC(),
		input.AvailableAt.UTC(), input.CreatedAt.UTC(),
	)
	if err != nil {
		return fmt.Errorf("写入告警邮件队列失败: %w", err)
	}
	return nil
}

// ClaimAlertEmailBatch 优先处理近期余额告警，避免被积压的逐封邮件阻塞。
func (r *alertEmailOutboxRepository) ClaimAlertEmailBatch(ctx context.Context, now time.Time, lease time.Duration, limit int) ([]*service.AlertEmailOutboxItem, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("告警邮件队列仓储未初始化")
	}
	if limit <= 0 {
		limit = 100
	}
	leaseSeconds := int64(lease / time.Second)
	if leaseSeconds < 1 {
		leaseSeconds = 120
	}
	rows, err := r.db.QueryContext(ctx, `
WITH anchor AS (
    SELECT id, source_type, source_id, alert_type, recipient_email, aggregate_until
    FROM alert_email_outbox
    WHERE status = 'pending'
      AND available_at <= $1
      AND (claimed_at IS NULL OR claimed_at < $1 - ($2 * INTERVAL '1 second'))
    ORDER BY CASE
        WHEN source_type = 'balance_center' AND alert_type IN ('low_balance', 'multiplier_changed')
            AND created_at > $1 - INTERVAL '15 minutes' THEN 0
        WHEN source_type = 'user_insufficient_balance' THEN 2
        ELSE 1 END, available_at ASC, id ASC
    LIMIT 1
    FOR UPDATE SKIP LOCKED
), candidates AS (
    SELECT queued.id
    FROM alert_email_outbox AS queued
    JOIN anchor ON anchor.recipient_email = queued.recipient_email
    WHERE queued.status = 'pending'
      -- 余额和倍率分别汇总；不同账号保留明细，不能跨收件人或混入交易邮件。
      AND (queued.id = anchor.id OR (
          anchor.source_type IN ('balance_center','ops_alert','account_scheduling_error')
          AND queued.source_type IN ('balance_center','ops_alert','account_scheduling_error')
          AND queued.alert_type = anchor.alert_type
          AND queued.created_at <= anchor.aggregate_until
          -- 新事件等首封的聚合窗口即可。已失败的邮件必须等自己的重试时间。
          AND (queued.available_at <= $1 OR (queued.attempt_count = 0 AND queued.available_at = queued.aggregate_until
               AND queued.aggregate_until <= queued.created_at + INTERVAL '1 minute'))
      ) OR (
          anchor.source_type = 'user_insufficient_balance' AND queued.source_type = anchor.source_type
          AND queued.source_id = anchor.source_id AND queued.available_at <= $1
      ))
      AND (queued.claimed_at IS NULL OR queued.claimed_at < $1 - ($2 * INTERVAL '1 second'))
    ORDER BY (queued.id = anchor.id) DESC, queued.created_at ASC, queued.id ASC
    LIMIT $3
    FOR UPDATE OF queued SKIP LOCKED
), claimed AS (
    UPDATE alert_email_outbox AS queued
    SET claimed_at = $1, updated_at = $1
    FROM candidates
    WHERE queued.id = candidates.id
    RETURNING queued.id, queued.source_type, queued.source_id, queued.source_key,
              queued.alert_type, queued.recipient_email, queued.subject, queued.body_html,
              queued.attempt_count, queued.created_at
)
SELECT id, source_type, source_id, source_key, alert_type, recipient_email,
       subject, body_html, attempt_count, created_at
FROM claimed
ORDER BY created_at ASC, id ASC`, now.UTC(), leaseSeconds, limit)
	if err != nil {
		return nil, fmt.Errorf("认领告警邮件队列失败: %w", err)
	}
	defer func() { _ = rows.Close() }()

	items := make([]*service.AlertEmailOutboxItem, 0, limit)
	for rows.Next() {
		var item service.AlertEmailOutboxItem
		if err := rows.Scan(
			&item.ID, &item.SourceType, &item.SourceID, &item.SourceKey, &item.AlertType,
			&item.Recipient, &item.Subject, &item.BodyHTML, &item.AttemptCount, &item.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("读取告警邮件队列失败: %w", err)
		}
		items = append(items, &item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历告警邮件队列失败: %w", err)
	}
	return items, nil
}

// DiscardAlertEmailBatch 只移除待投递告警，保留投递审计，不能把丢弃记成成功。
func (r *alertEmailOutboxRepository) DiscardAlertEmailBatch(ctx context.Context, ids []int64) error {
	if r == nil || r.db == nil {
		return errors.New("告警邮件队列仓储未初始化")
	}
	if len(ids) == 0 {
		return nil
	}
	_, err := r.db.ExecContext(ctx, `
WITH dropped AS (
    DELETE FROM alert_email_outbox
    WHERE id = ANY($1) AND status = 'pending' AND sent_at IS NULL
      AND source_type IN ('balance_center','ops_alert','account_scheduling_error','user_insufficient_balance')
    RETURNING source_type, source_id, alert_type, recipient_email
), balance_audit AS (
    UPDATE balance_center_alert_deliveries d
    SET status = 'failed', failure_reason = $2
    FROM dropped a WHERE a.source_type = 'balance_center' AND d.snapshot_id::text = a.source_id
      AND d.alert_type = a.alert_type AND d.recipient_email = a.recipient_email
      AND d.status IN ('queued','failed') AND d.accepted_at IS NULL
)
UPDATE ops_alert_email_deliveries d
SET status = 'failed', failure_reason = $2
FROM dropped a WHERE a.source_type = 'ops_alert' AND d.alert_event_id::text = a.source_id
  AND d.recipient_email = a.recipient_email AND d.status IN ('queued','failed') AND d.sent_at IS NULL`, pq.Array(ids), "历史告警已丢弃，不再投递")
	return err
}

func (r *alertEmailOutboxRepository) MarkAlertEmailBatchSent(ctx context.Context, ids []int64, sentAt time.Time, subject, body string, mirror bool) error {
	if r == nil || r.db == nil {
		return errors.New("告警邮件队列仓储未初始化")
	}
	if len(ids) == 0 {
		return nil
	}
	_, err := r.db.ExecContext(ctx, `
WITH sent AS (
    UPDATE alert_email_outbox
    SET status = 'sent', sent_at = $2, claimed_at = NULL, last_error = '', updated_at = $2
    WHERE id = ANY($1) AND status = 'pending'
    RETURNING source_type, source_id, alert_type, recipient_email
), balance_audit AS (
    UPDATE balance_center_alert_deliveries AS delivery
    SET status = 'accepted', failure_reason = '', attempted_at = $2, accepted_at = $2
    FROM sent
    WHERE sent.source_type = 'balance_center'
      AND sent.source_id ~ '^[0-9]+$'
      AND delivery.snapshot_id = sent.source_id::BIGINT
      AND delivery.alert_type = sent.alert_type
      AND delivery.recipient_email = sent.recipient_email
    RETURNING delivery.id
), ops_audit AS (
    UPDATE ops_alert_email_deliveries AS delivery
    SET status = 'sent', failure_reason = '', sent_at = $2
    FROM sent
    WHERE sent.source_type = 'ops_alert'
      AND sent.source_id ~ '^[0-9]+$'
      AND delivery.alert_event_id = sent.source_id::BIGINT
      AND delivery.recipient_email = sent.recipient_email
      AND delivery.status IN ('queued', 'failed')
    RETURNING delivery.id
), ops_events AS (
    UPDATE ops_alert_events AS event
    SET email_sent = TRUE
    WHERE event.id IN (
        SELECT source_id::BIGINT
        FROM sent
        WHERE source_type = 'ops_alert' AND source_id ~ '^[0-9]+$'
    )
    RETURNING event.id
), mirror_gate AS (
    SELECT COALESCE(BOOL_OR(alert_type IN ('low_balance', 'multiplier_changed')), FALSE) AS eligible
    FROM sent
), mirror_lock AS (
    SELECT pg_advisory_xact_lock(20914, 276) AS locked
    FROM mirror_gate WHERE $5 AND eligible
), email_mirror AS (
    INSERT INTO mobile_alerts (kind, title, body, email_batch_key)
    SELECT 'email_mirror', $3, $4, array_to_string($1::BIGINT[], ',')
    FROM mirror_gate CROSS JOIN mirror_lock
    WHERE eligible
    ON CONFLICT (email_batch_key) WHERE email_batch_key IS NOT NULL DO NOTHING
    RETURNING id
)
SELECT
    (SELECT COUNT(*) FROM sent),
    (SELECT COUNT(*) FROM balance_audit),
    (SELECT COUNT(*) FROM ops_audit),
    (SELECT COUNT(*) FROM ops_events),
    (SELECT COUNT(*) FROM email_mirror)`, pq.Array(ids), sentAt.UTC(), subject, body, mirror)
	if err != nil {
		return fmt.Errorf("确认告警邮件发送成功失败: %w", err)
	}
	return nil
}

func (r *alertEmailOutboxRepository) RetryAlertEmailBatch(ctx context.Context, ids []int64, reason string, nextRetry time.Time) error {
	if r == nil || r.db == nil {
		return errors.New("告警邮件队列仓储未初始化")
	}
	if len(ids) == 0 {
		return nil
	}
	_, err := r.db.ExecContext(ctx, `
WITH retried AS (
    UPDATE alert_email_outbox
    SET attempt_count = attempt_count + 1, available_at = $3, claimed_at = NULL,
        last_error = $2, updated_at = NOW()
    WHERE id = ANY($1) AND status = 'pending'
    RETURNING source_type, source_id, alert_type, recipient_email
), balance_audit AS (
    UPDATE balance_center_alert_deliveries AS delivery
    SET status = 'failed', failure_reason = $2, attempted_at = NOW(), accepted_at = NULL
    FROM retried
    WHERE retried.source_type = 'balance_center'
      AND retried.source_id ~ '^[0-9]+$'
      AND delivery.snapshot_id = retried.source_id::BIGINT
      AND delivery.alert_type = retried.alert_type
      AND delivery.recipient_email = retried.recipient_email
    RETURNING delivery.id
), ops_audit AS (
    UPDATE ops_alert_email_deliveries AS delivery
    SET status = 'failed', failure_reason = $2, sent_at = NULL
    FROM retried
    WHERE retried.source_type = 'ops_alert'
      AND retried.source_id ~ '^[0-9]+$'
      AND delivery.alert_event_id = retried.source_id::BIGINT
      AND delivery.recipient_email = retried.recipient_email
      AND delivery.status IN ('queued', 'failed')
    RETURNING delivery.id
)
SELECT
    (SELECT COUNT(*) FROM retried),
    (SELECT COUNT(*) FROM balance_audit),
    (SELECT COUNT(*) FROM ops_audit)`, pq.Array(ids), strings.TrimSpace(reason), nextRetry.UTC())
	if err != nil {
		return fmt.Errorf("释放失败告警邮件批次失败: %w", err)
	}
	return nil
}
