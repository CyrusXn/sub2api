package service

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"strings"
	"sync"
	"time"
)

const (
	alertEmailOutboxDefaultBatchWindow  = time.Minute
	alertEmailOutboxMinInterval         = 30 * time.Second
	alertEmailOutboxLifetime            = 15 * time.Minute
	alertEmailOutboxDefaultRetryDelay   = 2 * time.Minute
	alertEmailOutboxDefaultClaimLease   = 2 * time.Minute
	alertEmailOutboxDefaultPollInterval = time.Second
	alertEmailOutboxDefaultBatchSize    = 100

	AlertEmailSourceBalanceCenter           = "balance_center"
	AlertEmailSourceOpsAlert                = "ops_alert"
	AlertEmailSourceUserInsufficientBalance = "user_insufficient_balance"
)

type AlertEmailOutboxInput struct {
	SourceType  string
	SourceID    string
	SourceKey   string
	AlertType   string
	Recipient   string
	Subject     string
	BodyHTML    string
	CreatedAt   time.Time
	AvailableAt time.Time
}

type AlertEmailOutboxItem struct {
	ID           int64
	SourceType   string
	SourceID     string
	SourceKey    string
	AlertType    string
	Recipient    string
	Subject      string
	BodyHTML     string
	AttemptCount int
	CreatedAt    time.Time
}

type AlertEmailOutboxOptions struct {
	BatchWindow  time.Duration
	RetryDelay   time.Duration
	ClaimLease   time.Duration
	PollInterval time.Duration
	BatchSize    int
}

type AlertEmailOutboxRepository interface {
	EnqueueAlertEmail(context.Context, *AlertEmailOutboxInput) error
	ClaimAlertEmailBatch(context.Context, time.Time, time.Duration, int) ([]*AlertEmailOutboxItem, error)
	MarkAlertEmailBatchSent(context.Context, []int64, time.Time, string, string, bool) error
	RetryAlertEmailBatch(context.Context, []int64, string, time.Time) error
	DiscardAlertEmailBatch(context.Context, []int64) error
}

type AlertEmailOutboxEnqueuer interface {
	Enqueue(context.Context, *AlertEmailOutboxInput) error
}

type AlertEmailOutboxService struct {
	repository  AlertEmailOutboxRepository
	sender      BalanceCenterEmailSender
	options     AlertEmailOutboxOptions
	stopCh      chan struct{}
	startOnce   sync.Once
	stopOnce    sync.Once
	wg          sync.WaitGroup
	runMu       sync.Mutex
	pausedUntil time.Time
	backoff     time.Duration
}

func NewAlertEmailOutboxService(repository AlertEmailOutboxRepository, sender BalanceCenterEmailSender, options AlertEmailOutboxOptions) *AlertEmailOutboxService {
	options = normalizeAlertEmailOutboxOptions(options)
	return &AlertEmailOutboxService{
		repository: repository,
		sender:     sender,
		options:    options,
		stopCh:     make(chan struct{}),
	}
}

// Enqueue 以业务幂等键持久化告警，只有成功入队后调用方才推进告警状态。
func (s *AlertEmailOutboxService) Enqueue(ctx context.Context, input *AlertEmailOutboxInput) error {
	if s == nil || s.repository == nil || input == nil {
		return errors.New("告警邮件队列内容无效")
	}
	queued := *input
	queued.SourceType = strings.TrimSpace(queued.SourceType)
	queued.SourceID = strings.TrimSpace(queued.SourceID)
	queued.SourceKey = strings.TrimSpace(queued.SourceKey)
	queued.AlertType = strings.TrimSpace(queued.AlertType)
	queued.Recipient = strings.ToLower(strings.TrimSpace(queued.Recipient))
	queued.Subject = strings.TrimSpace(queued.Subject)
	queued.BodyHTML = strings.TrimSpace(queued.BodyHTML)
	if queued.SourceType == "" || queued.SourceKey == "" || queued.AlertType == "" || queued.Recipient == "" || queued.Subject == "" || queued.BodyHTML == "" {
		return errors.New("告警邮件队列内容无效")
	}
	if queued.CreatedAt.IsZero() {
		queued.CreatedAt = time.Now().UTC()
	} else {
		queued.CreatedAt = queued.CreatedAt.UTC()
	}
	if queued.AvailableAt.IsZero() {
		queued.AvailableAt = queued.CreatedAt.Add(s.options.BatchWindow)
	} else {
		queued.AvailableAt = queued.AvailableAt.UTC()
	}
	return s.repository.EnqueueAlertEmail(ctx, &queued)
}

// RunOnce 仓储每次只认领同一收件人的一个窗口，单次最多发一封。
func (s *AlertEmailOutboxService) RunOnce(ctx context.Context, now time.Time) (int, error) {
	if s == nil || s.repository == nil || s.sender == nil {
		return 0, errors.New("告警邮件队列服务不可用")
	}
	s.runMu.Lock()
	defer s.runMu.Unlock()
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	if now.Before(s.pausedUntil) {
		return 0, nil
	}
	items, err := s.repository.ClaimAlertEmailBatch(ctx, now, s.options.ClaimLease, s.options.BatchSize)
	if err != nil {
		return 0, fmt.Errorf("认领告警邮件失败: %w", err)
	}
	if len(items) == 0 {
		return 0, nil
	}

	var batch []*AlertEmailOutboxItem
	var expired []int64
	for _, item := range items {
		if item == nil || strings.TrimSpace(item.Recipient) == "" {
			return 0, errors.New("邮件批次缺少收件人")
		}
		switch item.SourceType {
		case AlertEmailSourceBalanceCenter, AlertEmailSourceOpsAlert, AlertEmailSourceAccountSchedulingError, AlertEmailSourceUserInsufficientBalance:
			if !item.CreatedAt.IsZero() && now.Sub(item.CreatedAt) >= alertEmailOutboxLifetime {
				expired = append(expired, item.ID)
				continue
			}
		}
		if len(batch) > 0 && !strings.EqualFold(batch[0].Recipient, item.Recipient) {
			return 0, errors.New("邮件批次收件人不一致")
		}
		batch = append(batch, item)
	}
	if len(expired) > 0 {
		if err := s.repository.DiscardAlertEmailBatch(ctx, expired); err != nil {
			return 0, fmt.Errorf("丢弃过期告警失败: %w", err)
		}
	}
	if len(batch) == 0 {
		return 0, nil
	}
	recipient := strings.ToLower(strings.TrimSpace(batch[0].Recipient))
	ids := alertEmailOutboxIDs(batch)
	subject, body := buildAlertEmailOutboxMessage(batch)
	// 主节点共用同一 SMTP 账号，成功和失败均需限速，不能下一秒换一封继续登录。
	s.pausedUntil = now.Add(alertEmailOutboxMinInterval)
	if sendErr := s.sender.SendEmail(ctx, recipient, subject, body); sendErr != nil {
		reason := truncateString(redactOpsAlertEmailText(sendErr.Error()), 1000)
		retryAt := now.Add(s.options.RetryDelay)
		if shouldPauseAlertSMTP(sendErr) {
			if s.backoff == 0 {
				s.backoff = s.options.RetryDelay
			} else {
				s.backoff = min(30*time.Minute, 2*s.backoff)
			}
			retryAt = now.Add(s.backoff)
			if retryAt.After(s.pausedUntil) {
				s.pausedUntil = retryAt
			}
		}
		retryErr := s.repository.RetryAlertEmailBatch(ctx, ids, reason, retryAt)
		return len(batch), errors.Join(fmt.Errorf("发送告警汇总邮件失败: %w", sendErr), retryErr)
	}
	s.backoff = 0
	if err := s.repository.MarkAlertEmailBatchSent(ctx, ids, now, subject, body, containsBalanceAlert(batch)); err != nil {
		return len(batch), fmt.Errorf("确认告警邮件批次失败: %w", err)
	}
	return len(batch), nil
}

func shouldPauseAlertSMTP(err error) bool {
	text := strings.ToLower(err.Error())
	// SMTP 535 也可能是认证失败，同样不应逐封重复登录；不改变原始失败分类。
	for _, marker := range []string{"smtp auth: 535", "frequency limit", "too frequent", "rate limit", "too many login", "too many messages", "频率限制", "频繁"} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

func containsBalanceAlert(items []*AlertEmailOutboxItem) bool {
	for _, item := range items {
		if item != nil && (item.AlertType == BalanceCenterAlertLowBalance || item.AlertType == BalanceCenterAlertMultiplierChanged) {
			return true
		}
	}
	return false
}

func (s *AlertEmailOutboxService) Start() {
	if s == nil || s.repository == nil || s.sender == nil {
		return
	}
	s.startOnce.Do(func() {
		s.wg.Add(1)
		go s.run()
	})
}

func (s *AlertEmailOutboxService) Stop() {
	if s == nil {
		return
	}
	s.stopOnce.Do(func() {
		close(s.stopCh)
		s.wg.Wait()
	})
}

func (s *AlertEmailOutboxService) run() {
	defer s.wg.Done()
	ticker := time.NewTicker(s.options.PollInterval)
	defer ticker.Stop()
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		_, err := s.RunOnce(ctx, time.Now().UTC())
		cancel()
		if err != nil {
			slog.Warn("处理告警邮件汇总队列失败", "error", redactOpsAlertEmailText(err.Error()))
		}
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
		}
	}
}

func normalizeAlertEmailOutboxOptions(options AlertEmailOutboxOptions) AlertEmailOutboxOptions {
	if options.BatchWindow <= 0 {
		options.BatchWindow = alertEmailOutboxDefaultBatchWindow
	}
	if options.RetryDelay <= 0 {
		options.RetryDelay = alertEmailOutboxDefaultRetryDelay
	}
	if options.ClaimLease <= 0 {
		options.ClaimLease = alertEmailOutboxDefaultClaimLease
	}
	if options.PollInterval <= 0 {
		options.PollInterval = alertEmailOutboxDefaultPollInterval
	}
	if options.BatchSize <= 0 {
		options.BatchSize = alertEmailOutboxDefaultBatchSize
	}
	return options
}

func alertEmailOutboxIDs(items []*AlertEmailOutboxItem) []int64 {
	ids := make([]int64, 0, len(items))
	for _, item := range items {
		if item != nil && item.ID > 0 {
			ids = append(ids, item.ID)
		}
	}
	return ids
}

func buildAlertEmailOutboxMessage(items []*AlertEmailOutboxItem) (string, string) {
	// 升级前同一用户每次重试都可能生成一封；只使用本批次最新的提醒，不拼接历史正文。
	if items[0].SourceType == AlertEmailSourceUserInsufficientBalance {
		latest := items[len(items)-1]
		return latest.Subject, latest.BodyHTML
	}
	// 滚动升级时队列中可能尚有旧版停调文案。
	for i, item := range items {
		if item.SourceType == AlertEmailSourceAccountSchedulingError && item.AlertType == "account_error" {
			copy := *item
			copy.BodyHTML = strings.ReplaceAll(item.BodyHTML, legacyUpstreamBalanceMessage, upstreamBillingUnknownMessage)
			items[i] = &copy
		}
	}
	if len(items) == 1 {
		return items[0].Subject, items[0].BodyHTML
	}
	var body strings.Builder
	body.WriteString("<h2>上游告警汇总</h2>")
	for _, item := range items {
		if item == nil {
			continue
		}
		body.WriteString("<section><h3>")
		body.WriteString(html.EscapeString(item.Subject))
		body.WriteString("</h3>")
		body.WriteString(item.BodyHTML)
		body.WriteString("</section>")
	}
	return fmt.Sprintf("[上游告警汇总] %d 条异常", len(items)), body.String()
}
