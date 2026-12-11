//go:build unit

package service

import (
	"context"
	"io"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestNotifyUserInsufficientBalanceSendsOneEmailPerRequest(t *testing.T) {
	ctx := context.Background()
	repo := newNotificationEmailMemorySettingRepo()
	smtpServer := startNotificationEmailTestSMTPServer(t)
	require.NoError(t, repo.SetMultiple(ctx, smtpServer.settings()))
	require.NoError(t, repo.SetMultiple(ctx, map[string]string{
		SettingKeyBalanceLowNotifyEnabled:     "true",
		SettingKeyBalanceLowNotifyThreshold:   "2",
		SettingKeyBalanceLowNotifyRechargeURL: "https://api.xnkaixin.eu.cc/redeem",
		SettingKeySiteName:                    "xn API中转站",
		SettingKeyFrontendURL:                 "https://portal.example.com/",
	}))

	emailService := NewEmailService(repo, nil)
	service := NewBalanceNotifyService(emailService, repo, nil)
	outboxRepo := &alertEmailOutboxRepositoryStub{}
	outbox := NewAlertEmailOutboxService(outboxRepo, emailService, AlertEmailOutboxOptions{})
	service.insufficientBalanceOutbox = outbox
	t.Cleanup(service.Stop)
	user := &User{
		ID:                   42,
		Username:             "测试用户",
		Email:                "user@example.com",
		Balance:              -0.01,
		BalanceNotifyEnabled: true,
	}

	// 下游已经断开也应保留已确认的拒绝事件，不等待 SMTP。
	requestCtx, cancel := context.WithCancel(ctx)
	cancel()
	service.NotifyUserInsufficientBalance(requestCtx, user, user.Balance)
	require.Len(t, outboxRepo.enqueued, 1)
	for range 3 {
		service.NotifyUserInsufficientBalance(ctx, user, user.Balance)
	}
	require.Len(t, outboxRepo.enqueued, 4)
	require.Zero(t, smtpServer.messageCount())
	keys := make(map[string]struct{})
	for i, input := range outboxRepo.enqueued {
		require.Equal(t, AlertEmailSourceUserInsufficientBalance, input.SourceType)
		require.Equal(t, input.CreatedAt, input.AvailableAt)
		require.NotContains(t, keys, input.SourceKey)
		keys[input.SourceKey] = struct{}{}
		outboxRepo.claimed = append(outboxRepo.claimed, &AlertEmailOutboxItem{
			ID: int64(i + 1), SourceType: input.SourceType, Recipient: input.Recipient,
			Subject: input.Subject, BodyHTML: input.BodyHTML,
		})
	}
	processed, err := outbox.RunOnce(ctx, time.Now())
	require.NoError(t, err)
	require.Equal(t, 4, processed)
	require.EqualValues(t, 4, smtpServer.messageCount())

	// 检查解码后的正文，不能把 MIME 传输编码当作中文明文。
	parsed, err := mail.ReadMessage(strings.NewReader(smtpServer.lastMessage()))
	require.NoError(t, err)
	decoded, err := io.ReadAll(quotedprintable.NewReader(parsed.Body))
	require.NoError(t, err)
	body := strings.ToLower(string(decoded))
	require.Contains(t, body, "余额不足")
	require.Contains(t, body, "立即充值")
	require.Contains(t, body, `href="https://api.xnkaixin.eu.cc/redeem"`)
	require.Contains(t, body, "https://portal.example.com/")
	recipient, err := mail.ParseAddress(parsed.Header.Get("To"))
	require.NoError(t, err)
	require.Equal(t, "user@example.com", recipient.Address)
	require.NotContains(t, body, "<img")
	require.NotContains(t, body, "二维码")
}
