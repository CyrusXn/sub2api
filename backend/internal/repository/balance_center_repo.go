package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

type balanceCenterRepository struct {
	db        *sql.DB
	listenDSN string
}

func NewBalanceCenterRepository(db *sql.DB) service.BalanceCenterRepository {
	return &balanceCenterRepository{db: db}
}

func (r *balanceCenterRepository) PersistSnapshot(ctx context.Context, snapshot *service.BalanceCenterSnapshot) (_ *service.BalanceCenterSnapshot, err error) {
	if r == nil || r.db == nil {
		return nil, errors.New("余额中心仓储未初始化")
	}
	if err := validateBalanceCenterSnapshot(snapshot); err != nil {
		return nil, err
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("开始余额快照事务失败: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	var siteID int64
	err = tx.QueryRowContext(ctx, `
INSERT INTO balance_center_sites (name, display_name, normalized_domain, base_url, source, probe_supported)
VALUES ($1, $1, $2, $3, $4, $5)
ON CONFLICT (normalized_domain) DO UPDATE SET
    name = EXCLUDED.name,
	display_name = CASE WHEN balance_center_sites.display_name = '' THEN EXCLUDED.display_name ELSE balance_center_sites.display_name END,
    base_url = CASE WHEN EXCLUDED.base_url <> '' THEN EXCLUDED.base_url ELSE balance_center_sites.base_url END,
    updated_at = NOW()
RETURNING id`, snapshot.SiteName, snapshot.NormalizedDomain, snapshot.BaseURL, snapshot.Source, snapshot.Status != "unsupported").Scan(&siteID)
	if err != nil {
		return nil, fmt.Errorf("写入余额站点失败: %w", err)
	}

	if snapshot.AccountID != nil {
		if _, err = tx.ExecContext(ctx, `
INSERT INTO balance_center_account_bindings (site_id, account_id, source)
VALUES ($1, $2, $3)
ON CONFLICT (site_id, account_id) DO UPDATE SET
    source = EXCLUDED.source,
    updated_at = NOW()`, siteID, *snapshot.AccountID, snapshot.Source); err != nil {
			return nil, fmt.Errorf("写入余额账号绑定失败: %w", err)
		}
	}

	payload := snapshot.Payload
	if len(payload) == 0 {
		payload = json.RawMessage(`{}`)
	}
	conversionScale := snapshot.ConversionScale
	if conversionScale == 0 {
		conversionScale = 1
	}
	var snapshotID int64
	err = tx.QueryRowContext(ctx, `
INSERT INTO balance_center_snapshots (
    site_id, account_id, legacy_key_id, source, source_key, status,
    balance, converted_balance, rate_multiplier, conversion_scale,
    currency, reason, probed_at, payload
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14::jsonb)
ON CONFLICT (source, source_key) DO UPDATE SET source_key = EXCLUDED.source_key
RETURNING id`,
		siteID, snapshot.AccountID, snapshot.LegacyKeyID, snapshot.Source, snapshot.SourceKey,
		snapshot.Status, snapshot.Balance, snapshot.ConvertedBalance, snapshot.RateMultiplier,
		conversionScale, snapshot.Currency, snapshot.Reason, snapshot.ProbedAt, []byte(payload),
	).Scan(&snapshotID)
	if err != nil {
		return nil, fmt.Errorf("写入永久余额快照失败: %w", err)
	}

	identityKey := balanceCenterIdentityKey(snapshot)
	// 手动和定时探测可能乱序完成。旧结果保留历史，但不能倒退当前倍率并再次触发告警。
	if _, err = tx.ExecContext(ctx, `
INSERT INTO balance_center_current_states (
    identity_key, site_id, account_id, legacy_key_id, snapshot_id, status,
    balance, converted_balance, rate_multiplier, conversion_scale,
    currency, reason, probed_at, last_used_at, source
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
ON CONFLICT (identity_key) DO UPDATE SET
    site_id = EXCLUDED.site_id,
    account_id = EXCLUDED.account_id,
    legacy_key_id = EXCLUDED.legacy_key_id,
    snapshot_id = EXCLUDED.snapshot_id,
    status = EXCLUDED.status,
    balance = EXCLUDED.balance,
    converted_balance = EXCLUDED.converted_balance,
    rate_multiplier = EXCLUDED.rate_multiplier,
    conversion_scale = EXCLUDED.conversion_scale,
    currency = EXCLUDED.currency,
    reason = EXCLUDED.reason,
    probed_at = EXCLUDED.probed_at,
    last_used_at = COALESCE(EXCLUDED.last_used_at, balance_center_current_states.last_used_at),
    source = EXCLUDED.source,
    updated_at = NOW()
WHERE (EXCLUDED.probed_at, EXCLUDED.snapshot_id) >= (balance_center_current_states.probed_at, balance_center_current_states.snapshot_id)`,
		identityKey, siteID, snapshot.AccountID, snapshot.LegacyKeyID, snapshotID,
		snapshot.Status, snapshot.Balance, snapshot.ConvertedBalance, snapshot.RateMultiplier,
		conversionScale, snapshot.Currency, snapshot.Reason, snapshot.ProbedAt,
		snapshot.LastUsedAt, snapshot.Source,
	); err != nil {
		return nil, fmt.Errorf("更新当前余额状态失败: %w", err)
	}

	if err = tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交余额快照事务失败: %w", err)
	}
	result := *snapshot
	result.ID = snapshotID
	result.SiteID = siteID
	result.ConversionScale = conversionScale
	return &result, nil
}

type balanceAlertTxKey struct{}

func balanceAlertExecutor(ctx context.Context, db *sql.DB) sqlExecutor {
	if tx, ok := ctx.Value(balanceAlertTxKey{}).(*sql.Tx); ok {
		return tx
	}
	return db
}

// 锁住已持久化的当前快照，第一次探测即使还没有告警状态行也能串行判定。
func (r *balanceCenterRepository) WithBalanceAlertTx(ctx context.Context, snapshot *service.BalanceCenterSnapshot, apply func(context.Context) error) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var current int64
	if err = tx.QueryRowContext(ctx, `SELECT snapshot_id FROM balance_center_current_states WHERE identity_key=$1 FOR UPDATE`, balanceCenterIdentityKey(snapshot)).Scan(&current); err != nil {
		return err
	}
	if current != snapshot.ID {
		return nil
	}
	if err = apply(context.WithValue(ctx, balanceAlertTxKey{}, tx)); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *balanceCenterRepository) GetAlertState(ctx context.Context, identityKey string, _ int64, _ *int64) (service.BalanceCenterAlertState, error) {
	if r == nil || r.db == nil {
		return service.BalanceCenterAlertState{}, errors.New("余额中心仓储未初始化")
	}
	var lowBalanceActive bool
	var lowBalanceThreshold, nextLowBalanceThreshold, multiplier sql.NullFloat64
	err := scanSingleRow(ctx, balanceAlertExecutor(ctx, r.db), `
SELECT low_balance_active, low_balance_threshold, next_low_balance_threshold, multiplier_baseline
FROM balance_center_alert_states
WHERE identity_key = $1 FOR UPDATE`, []any{identityKey}, &lowBalanceActive, &lowBalanceThreshold, &nextLowBalanceThreshold, &multiplier)
	if errors.Is(err, sql.ErrNoRows) {
		return service.BalanceCenterAlertState{}, nil
	}
	if err != nil {
		return service.BalanceCenterAlertState{}, fmt.Errorf("读取余额告警状态失败: %w", err)
	}
	state := service.BalanceCenterAlertState{LowBalanceActive: lowBalanceActive}
	if lowBalanceThreshold.Valid {
		value := lowBalanceThreshold.Float64
		state.LowBalanceThreshold = &value
	}
	if nextLowBalanceThreshold.Valid {
		value := nextLowBalanceThreshold.Float64
		state.NextLowBalanceThreshold = &value
	}
	if multiplier.Valid {
		value := multiplier.Float64
		state.MultiplierBaseline = &value
	}
	return state, nil
}

func (r *balanceCenterRepository) SaveAlertState(
	ctx context.Context,
	identityKey string,
	siteID int64,
	accountID *int64,
	snapshotID int64,
	state service.BalanceCenterAlertState,
	decision *service.BalanceCenterAlertDecision,
	now time.Time,
) error {
	if r == nil || r.db == nil {
		return errors.New("余额中心仓储未初始化")
	}
	var alertType any
	var alertThreshold any
	if decision != nil && strings.TrimSpace(decision.Type) != "" {
		alertType = decision.Type
		alertThreshold = decision.Threshold
	}
	// CASE 的时间参数必须显式声明类型，避免 PostgreSQL 按文本推断而阻断后续邮件入队。
	_, err := balanceAlertExecutor(ctx, r.db).ExecContext(ctx, `
INSERT INTO balance_center_alert_states (
    identity_key, site_id, account_id, low_balance_active, low_balance_threshold,
    next_low_balance_threshold, multiplier_baseline,
    last_success_snapshot_id, low_balance_notified_at, multiplier_notified_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8,
    CASE WHEN $9::text = 'low_balance' THEN $10::timestamptz ELSE NULL END,
    CASE WHEN $9::text = 'multiplier_changed' THEN $10::timestamptz ELSE NULL END
)
ON CONFLICT (identity_key) DO UPDATE SET
    site_id = EXCLUDED.site_id,
    account_id = EXCLUDED.account_id,
    low_balance_active = EXCLUDED.low_balance_active,
    low_balance_threshold = EXCLUDED.low_balance_threshold,
    next_low_balance_threshold = CASE
        WHEN $9::text = 'low_balance'
         AND balance_center_alert_states.next_low_balance_threshold = $11
        THEN NULL
        WHEN EXCLUDED.low_balance_active = FALSE THEN NULL
        ELSE balance_center_alert_states.next_low_balance_threshold
    END,
    multiplier_baseline = EXCLUDED.multiplier_baseline,
    last_success_snapshot_id = EXCLUDED.last_success_snapshot_id,
    low_balance_notified_at = CASE WHEN $9::text = 'low_balance' THEN $10::timestamptz ELSE balance_center_alert_states.low_balance_notified_at END,
    multiplier_notified_at = CASE WHEN $9::text = 'multiplier_changed' THEN $10::timestamptz ELSE balance_center_alert_states.multiplier_notified_at END,
    updated_at = NOW()`,
		identityKey, siteID, accountID, state.LowBalanceActive, state.LowBalanceThreshold,
		state.NextLowBalanceThreshold, state.MultiplierBaseline, snapshotID, alertType, now, alertThreshold,
	)
	if err != nil {
		return fmt.Errorf("保存余额告警状态失败: %w", err)
	}
	return nil
}

func (r *balanceCenterRepository) SetNextLowBalanceThreshold(ctx context.Context, identityKey string, accountID int64, threshold float64) error {
	if r == nil || r.db == nil {
		return errors.New("余额中心仓储未初始化")
	}
	result, err := r.db.ExecContext(ctx, `
UPDATE balance_center_alert_states AS alert
SET next_low_balance_threshold = $3, updated_at = NOW()
FROM balance_center_current_states AS balance_snapshot
WHERE alert.identity_key = $1
  AND alert.account_id = $2
  AND alert.low_balance_active = TRUE
  AND balance_snapshot.identity_key = alert.identity_key
  AND balance_snapshot.converted_balance > $3
  AND alert.low_balance_threshold > $3`, identityKey, accountID, threshold)
	if err != nil {
		return fmt.Errorf("保存下一低余额提醒阈值失败: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("确认下一低余额提醒阈值失败: %w", err)
	}
	if rows != 1 {
		return errors.New("当前账号没有有效的低余额告警，或阈值未低于当前余额及本轮阈值")
	}
	return nil
}

func (r *balanceCenterRepository) RecordAlertDelivery(ctx context.Context, input *service.BalanceCenterAlertDeliveryInput) error {
	if r == nil || r.db == nil {
		return errors.New("余额中心仓储未初始化")
	}
	if input == nil || strings.TrimSpace(input.IdentityKey) == "" || strings.TrimSpace(input.AlertType) == "" {
		return errors.New("余额告警投递记录不能为空")
	}
	_, err := balanceAlertExecutor(ctx, r.db).ExecContext(ctx, `
INSERT INTO balance_center_alert_deliveries (
    identity_key, site_id, account_id, snapshot_id, alert_type,
    recipient_email, subject, old_value, new_value, threshold,
    status, failure_reason, attempted_at, accepted_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
ON CONFLICT (snapshot_id, alert_type, recipient_email) DO UPDATE SET
    status = EXCLUDED.status,
    failure_reason = EXCLUDED.failure_reason,
    attempted_at = EXCLUDED.attempted_at,
    accepted_at = EXCLUDED.accepted_at`,
		input.IdentityKey, input.SiteID, input.AccountID, input.SnapshotID, input.AlertType,
		strings.TrimSpace(input.Recipient), strings.TrimSpace(input.Subject), input.OldValue,
		input.NewValue, input.Threshold, input.Status, input.FailureReason,
		input.AttemptedAt, input.AcceptedAt,
	)
	if err != nil {
		return fmt.Errorf("记录余额告警投递失败: %w", err)
	}
	return nil
}

func validateBalanceCenterSnapshot(snapshot *service.BalanceCenterSnapshot) error {
	if snapshot == nil {
		return errors.New("余额快照不能为空")
	}
	if strings.TrimSpace(snapshot.NormalizedDomain) == "" {
		return errors.New("余额快照站点域名不能为空")
	}
	if strings.TrimSpace(snapshot.Source) == "" || strings.TrimSpace(snapshot.SourceKey) == "" {
		return errors.New("余额快照幂等来源不能为空")
	}
	if snapshot.ProbedAt.IsZero() {
		return errors.New("余额快照时间不能为空")
	}
	return nil
}

func balanceCenterIdentityKey(snapshot *service.BalanceCenterSnapshot) string {
	if snapshot.AccountID != nil {
		return fmt.Sprintf("account:%d", *snapshot.AccountID)
	}
	if snapshot.LegacyKeyID != nil {
		return fmt.Sprintf("legacy:%d", *snapshot.LegacyKeyID)
	}
	return "source:" + snapshot.Source + ":" + snapshot.SourceKey
}
