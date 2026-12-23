package repository

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAlertEmailOutboxRepositoryEnqueueKeepsOriginalAggregationDeadline(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	repo := NewAlertEmailOutboxRepository(db)
	createdAt := time.Date(2026, 8, 14, 10, 0, 0, 0, time.UTC)
	availableAt := createdAt.Add(time.Minute)

	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO alert_email_outbox")).
		WithArgs("balance_center", "15", "snapshot:15:low_balance", "low_balance", "ops@example.com", "余额不足", "<p>余额不足</p>", availableAt, availableAt, createdAt).
		WillReturnResult(sqlmock.NewResult(1, 1))

	err = repo.EnqueueAlertEmail(context.Background(), &service.AlertEmailOutboxInput{
		SourceType: "balance_center", SourceID: "15", SourceKey: "snapshot:15:low_balance",
		AlertType: "low_balance", Recipient: "ops@example.com", Subject: "余额不足",
		BodyHTML: "<p>余额不足</p>", CreatedAt: createdAt, AvailableAt: availableAt,
	})

	require.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestAlertEmailOutboxRepositoryClaimsOneRecipientWindowWithSkipLocked(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	repo := NewAlertEmailOutboxRepository(db)
	now := time.Date(2026, 8, 14, 10, 1, 0, 0, time.UTC)
	createdAt := now.Add(-time.Minute)
	rows := sqlmock.NewRows([]string{
		"id", "source_type", "source_id", "source_key", "alert_type",
		"recipient_email", "subject", "body_html", "attempt_count", "created_at",
	}).AddRow(1, "balance_center", "15", "snapshot:15:low_balance", "low_balance", "ops@example.com", "余额不足", "<p>余额不足</p>", 0, createdAt).
		AddRow(2, "balance_center", "27", "snapshot:27:low_balance", "low_balance", "ops@example.com", "另一账号低余额", "<p>上游异常</p>", 0, createdAt.Add(30*time.Second))
	mock.ExpectQuery(`(?s)WITH anchor AS .*source_id, alert_type.*ORDER BY CASE WHEN source_type = 'balance_center'.*'low_balance', 'multiplier_changed'.*INTERVAL '15 minutes' THEN 0.*FOR UPDATE SKIP LOCKED.*anchor\.recipient_email = queued\.recipient_email.*queued.alert_type = anchor.alert_type.*queued.created_at <= anchor.aggregate_until.*queued.available_at <= \$1 OR .*queued.attempt_count = 0.*queued.source_id = anchor.source_id.*ORDER BY \(queued.id = anchor.id\) DESC.*UPDATE alert_email_outbox.*RETURNING`).
		WithArgs(now, int64(120), 100).
		WillReturnRows(rows)

	items, err := repo.ClaimAlertEmailBatch(context.Background(), now, 2*time.Minute, 100)

	require.NoError(t, err)
	require.Len(t, items, 2)
	require.Equal(t, "balance_center", items[0].SourceType)
	require.Equal(t, "ops@example.com", items[1].Recipient)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestAlertEmailOutboxRepositoryMarksSentAndRetriesClaimedBatch(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	repo := NewAlertEmailOutboxRepository(db)
	now := time.Date(2026, 8, 14, 10, 1, 0, 0, time.UTC)

	mock.ExpectExec("(?s)WITH sent AS .*UPDATE balance_center_alert_deliveries.*UPDATE ops_alert_email_deliveries.*UPDATE ops_alert_events.*email_mirror").
		WithArgs(sqlmock.AnyArg(), now, "余额不足", "<p>余额不足</p>", true).
		WillReturnResult(sqlmock.NewResult(0, 2))
	require.NoError(t, repo.MarkAlertEmailBatchSent(context.Background(), []int64{1, 2}, now, "余额不足", "<p>余额不足</p>", true))

	nextRetry := now.Add(2 * time.Minute)
	mock.ExpectExec(`(?s)WITH retried AS .*attempt_count = attempt_count \+ 1.*UPDATE balance_center_alert_deliveries.*UPDATE ops_alert_email_deliveries`).
		WithArgs(sqlmock.AnyArg(), "smtp timeout", nextRetry).
		WillReturnResult(sqlmock.NewResult(0, 2))
	require.NoError(t, repo.RetryAlertEmailBatch(context.Background(), []int64{3, 4}, "smtp timeout", nextRetry))
	mock.ExpectExec(`(?s)WITH dropped AS .*DELETE FROM alert_email_outbox.*status = 'pending' AND sent_at IS NULL.*UPDATE balance_center_alert_deliveries.*accepted_at IS NULL.*UPDATE ops_alert_email_deliveries.*sent_at IS NULL`).WithArgs(sqlmock.AnyArg(), "历史告警已丢弃，不再投递").WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, repo.DiscardAlertEmailBatch(context.Background(), []int64{3}))
	require.NoError(t, mock.ExpectationsWereMet())
}
