package service

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type alertEmailOutboxRepositoryStub struct {
	claimed       []*AlertEmailOutboxItem
	enqueued      []*AlertEmailOutboxInput
	sentIDs       []int64
	mirrorSubject string
	mirrorBody    string
	mirror        bool
	failedIDs     []int64
	discardedIDs  []int64
	nextRetry     time.Time
	claims        atomic.Int32
}

func (r *alertEmailOutboxRepositoryStub) DiscardAlertEmailBatch(_ context.Context, ids []int64) error {
	r.discardedIDs = append(r.discardedIDs, ids...)
	return nil
}

func (r *alertEmailOutboxRepositoryStub) EnqueueAlertEmail(_ context.Context, input *AlertEmailOutboxInput) error {
	clone := *input
	r.enqueued = append(r.enqueued, &clone)
	return nil
}

func (r *alertEmailOutboxRepositoryStub) ClaimAlertEmailBatch(context.Context, time.Time, time.Duration, int) ([]*AlertEmailOutboxItem, error) {
	r.claims.Add(1)
	items := r.claimed
	r.claimed = nil
	return items, nil
}

func TestProvideAlertEmailOutboxServiceStartsOnlyOnPrimary(t *testing.T) {
	apiRepo := &alertEmailOutboxRepositoryStub{}
	apiOnly := ProvideAlertEmailOutboxService(apiRepo, &EmailService{}, &config.Config{DeploymentRole: config.DeploymentRoleAPIOnly})
	t.Cleanup(apiOnly.Stop)
	time.Sleep(20 * time.Millisecond)
	require.Zero(t, apiRepo.claims.Load())

	primaryRepo := &alertEmailOutboxRepositoryStub{}
	primary := ProvideAlertEmailOutboxService(primaryRepo, &EmailService{}, &config.Config{DeploymentRole: config.DeploymentRolePrimary})
	t.Cleanup(primary.Stop)
	require.Eventually(t, func() bool { return primaryRepo.claims.Load() > 0 }, time.Second, 10*time.Millisecond)
}

func (r *alertEmailOutboxRepositoryStub) MarkAlertEmailBatchSent(_ context.Context, ids []int64, _ time.Time, subject, body string, mirror bool) error {
	r.sentIDs = append(r.sentIDs, ids...)
	r.mirrorSubject, r.mirrorBody, r.mirror = subject, body, mirror
	return nil
}

func (r *alertEmailOutboxRepositoryStub) RetryAlertEmailBatch(_ context.Context, ids []int64, _ string, nextRetry time.Time) error {
	r.failedIDs = append(r.failedIDs, ids...)
	r.nextRetry = nextRetry
	return nil
}

type alertEmailSenderStub struct {
	to      string
	subject string
	body    string
	err     error
}

func (s *alertEmailSenderStub) SendEmail(_ context.Context, to, subject, body string) error {
	s.to, s.subject, s.body = to, subject, body
	return s.err
}

func TestAlertEmailOutboxAggregatesSameRecipientIntoOneEmail(t *testing.T) {
	now := time.Date(2026, 8, 14, 10, 0, 0, 0, time.UTC)
	repo := &alertEmailOutboxRepositoryStub{claimed: []*AlertEmailOutboxItem{
		{ID: 1, Recipient: "ops@example.com", SourceType: AlertEmailSourceBalanceCenter, AlertType: "low_balance", Subject: "HBY 余额不足", BodyHTML: "<p>HBY</p>", CreatedAt: now.Add(-time.Minute)},
		{ID: 2, Recipient: "ops@example.com", SourceType: AlertEmailSourceBalanceCenter, AlertType: "low_balance", Subject: "VoVo 余额不足", BodyHTML: "<p>VoVo</p>", CreatedAt: now.Add(-30 * time.Second)},
	}}
	sender := &alertEmailSenderStub{}
	svc := NewAlertEmailOutboxService(repo, sender, AlertEmailOutboxOptions{BatchWindow: time.Minute})

	processed, err := svc.RunOnce(context.Background(), now)

	require.NoError(t, err)
	require.Equal(t, 2, processed)
	require.Equal(t, "ops@example.com", sender.to)
	require.Contains(t, sender.subject, "2 条")
	require.Contains(t, sender.body, "HBY 余额不足")
	require.Contains(t, sender.body, "VoVo 余额不足")
	require.Equal(t, []int64{1, 2}, repo.sentIDs)
	require.True(t, repo.mirror)
	require.Equal(t, sender.subject, repo.mirrorSubject)
	require.Equal(t, sender.body, repo.mirrorBody)
	require.Empty(t, repo.failedIDs)
}

func TestAlertEmailOutboxSkipsExpiredChangesInFreshBatch(t *testing.T) {
	now := time.Now().UTC()
	repo := &alertEmailOutboxRepositoryStub{claimed: []*AlertEmailOutboxItem{
		{ID: 5, Recipient: "ops@example.com", SourceType: AlertEmailSourceBalanceCenter, AlertType: "multiplier_changed", BodyHTML: "旧倍率", CreatedAt: now.Add(-15 * time.Minute)},
		{ID: 6, Recipient: "ops@example.com", SourceType: AlertEmailSourceBalanceCenter, AlertType: "multiplier_changed", BodyHTML: "新倍率", CreatedAt: now.Add(-time.Minute)},
	}}
	sender := &alertEmailSenderStub{}
	processed, err := NewAlertEmailOutboxService(repo, sender, AlertEmailOutboxOptions{}).RunOnce(context.Background(), now)
	require.NoError(t, err)
	require.Equal(t, 1, processed)
	require.Equal(t, "新倍率", sender.body)
	require.Equal(t, []int64{5}, repo.discardedIDs)
	require.Equal(t, []int64{6}, repo.sentIDs)
}

func TestAlertEmailOutboxRetriesWholeBatchAfterSendFailure(t *testing.T) {
	now := time.Date(2026, 8, 14, 10, 0, 0, 0, time.UTC)
	repo := &alertEmailOutboxRepositoryStub{claimed: []*AlertEmailOutboxItem{{ID: 7, Recipient: "ops@example.com", Subject: "上游异常", BodyHTML: "<p>失败</p>"}}}
	sender := &alertEmailSenderStub{err: errors.New("smtp timeout")}
	svc := NewAlertEmailOutboxService(repo, sender, AlertEmailOutboxOptions{RetryDelay: 2 * time.Minute})

	processed, err := svc.RunOnce(context.Background(), now)

	require.ErrorContains(t, err, "smtp timeout")
	require.Equal(t, 1, processed)
	require.Equal(t, []int64{7}, repo.failedIDs)
	require.Equal(t, now.Add(2*time.Minute), repo.nextRetry)
	require.Empty(t, repo.sentIDs)
	require.False(t, repo.mirror)
}

func TestAlertEmailOutboxDiscardsExpiredAlertsButNotTransactions(t *testing.T) {
	now := time.Now().UTC()
	for _, source := range []string{AlertEmailSourceBalanceCenter, AlertEmailSourceOpsAlert, AlertEmailSourceAccountSchedulingError, AlertEmailSourceUserInsufficientBalance, "user_welcome", "balance_center_recharge"} {
		repo := &alertEmailOutboxRepositoryStub{claimed: []*AlertEmailOutboxItem{{ID: 4, Recipient: "ops@example.com", SourceType: source, CreatedAt: now.Add(-time.Hour), Subject: "旧消息"}}}
		sender := &alertEmailSenderStub{}
		_, err := NewAlertEmailOutboxService(repo, sender, AlertEmailOutboxOptions{}).RunOnce(context.Background(), now)
		require.NoError(t, err)
		if source == "user_welcome" || source == "balance_center_recharge" {
			require.Equal(t, []int64{4}, repo.sentIDs)
			require.Empty(t, repo.discardedIDs)
		} else {
			require.Empty(t, sender.to)
			require.Empty(t, repo.sentIDs)
			require.Equal(t, []int64{4}, repo.discardedIDs)
		}
	}
}

func TestAlertEmailOutboxThrottlingPausesClaims(t *testing.T) {
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	item := &AlertEmailOutboxItem{ID: 7, Recipient: "ops@example.com", SourceType: AlertEmailSourceAccountSchedulingError, AlertType: "account_error", Subject: "停调", BodyHTML: "<p>上游账号余额不足，请充值后手动恢复调度</p>", CreatedAt: now}
	repo := &alertEmailOutboxRepositoryStub{claimed: []*AlertEmailOutboxItem{item}}
	sender := &alertEmailSenderStub{err: errors.New("smtp auth: 535 Login frequency limited")}
	svc := NewAlertEmailOutboxService(repo, sender, AlertEmailOutboxOptions{})
	_, err := svc.RunOnce(context.Background(), now)
	require.Error(t, err)
	require.Equal(t, []int64{7}, repo.failedIDs)
	repo.claimed = []*AlertEmailOutboxItem{item}
	_, err = svc.RunOnce(context.Background(), now.Add(time.Second))
	require.NoError(t, err)
	require.EqualValues(t, 1, repo.claims.Load())
	sender.err = nil
	_, err = svc.RunOnce(context.Background(), repo.nextRetry)
	require.NoError(t, err)
	require.Equal(t, []int64{7}, repo.sentIDs)
	require.Equal(t, "停调", sender.subject)
	require.NotContains(t, sender.body, "请充值")
	require.NotContains(t, sender.body, "余额不足")
	_, err = svc.RunOnce(context.Background(), repo.nextRetry.Add(29*time.Second))
	require.NoError(t, err)
	require.EqualValues(t, 2, repo.claims.Load())
	_, err = svc.RunOnce(context.Background(), repo.nextRetry.Add(30*time.Second))
	require.NoError(t, err)
	require.EqualValues(t, 3, repo.claims.Load())
}

func TestAlertEmailOutboxDoesNotMirrorUnrelatedEmail(t *testing.T) {
	now := time.Date(2026, 8, 14, 10, 0, 0, 0, time.UTC)
	repo := &alertEmailOutboxRepositoryStub{claimed: []*AlertEmailOutboxItem{{
		ID: 9, Recipient: "ops@example.com", AlertType: "account_request_failure",
		Subject: "上游请求异常", BodyHTML: "<p>请求失败</p>", CreatedAt: now,
	}}}
	svc := NewAlertEmailOutboxService(repo, &alertEmailSenderStub{}, AlertEmailOutboxOptions{})

	_, err := svc.RunOnce(context.Background(), now)

	require.NoError(t, err)
	require.Equal(t, []int64{9}, repo.sentIDs)
	require.False(t, repo.mirror)
}

func TestAlertEmailOutboxEnqueueRejectsSensitiveOrIncompleteInput(t *testing.T) {
	repo := &alertEmailOutboxRepositoryStub{}
	svc := NewAlertEmailOutboxService(repo, &alertEmailSenderStub{}, AlertEmailOutboxOptions{})

	err := svc.Enqueue(context.Background(), &AlertEmailOutboxInput{Recipient: "ops@example.com"})

	require.EqualError(t, err, "告警邮件队列内容无效")
	require.Empty(t, repo.enqueued)
}
