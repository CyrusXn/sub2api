//go:build unit

package service

import (
	"context"
	"errors"
	"io"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestNotifyUserInsufficientBalanceSendsOneEmailPerEpisode(t *testing.T) {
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
	service.redisClient = redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = service.redisClient.Close() })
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
	require.Len(t, outboxRepo.enqueued, 1)
	notice, err := service.DesktopBalanceNotice(ctx, user.ID, 0)
	require.NoError(t, err)
	require.EqualValues(t, 4, notice.Rejections)
	require.Zero(t, smtpServer.messageCount())
	input := outboxRepo.enqueued[0]
	require.Equal(t, AlertEmailSourceUserInsufficientBalance, input.SourceType)
	require.Equal(t, input.CreatedAt, input.AvailableAt)
	outboxRepo.claimed = []*AlertEmailOutboxItem{{
		ID: 1, SourceType: input.SourceType, Recipient: input.Recipient,
		Subject: input.Subject, BodyHTML: input.BodyHTML,
	}}
	processed, err := outbox.RunOnce(ctx, time.Now())
	require.NoError(t, err)
	require.Equal(t, 1, processed)
	require.EqualValues(t, 1, smtpServer.messageCount())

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
	billing := &BillingCacheService{balanceNotifyService: service, userRepo: &balanceLoadUserRepoStub{balance: 10}}
	_, err = billing.getUserBalanceFromDB(ctx, user.ID)
	require.NoError(t, err)
	service.NotifyUserInsufficientBalance(ctx, user, 0)
	require.Len(t, outboxRepo.enqueued, 2)
	require.NotEqual(t, outboxRepo.enqueued[0].SourceKey, outboxRepo.enqueued[1].SourceKey)
}

func TestNotifyUserInsufficientBalanceRetriesSameEventAcrossNodes(t *testing.T) {
	ctx := context.Background()
	mr := miniredis.RunT(t)
	outbox := &balanceCenterAlertOutboxStub{err: errors.New("入队失败")}
	newNode := func() *BalanceNotifyService {
		client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
		t.Cleanup(func() { _ = client.Close() })
		return &BalanceNotifyService{redisClient: client, insufficientBalanceOutbox: outbox}
	}
	a, b := newNode(), newNode()
	user := &User{ID: 42, Email: "user@example.com"}
	a.NotifyUserInsufficientBalance(ctx, user, 0)
	key, err := a.redisClient.HGet(ctx, desktopBalanceKey(user.ID), "email_event").Result()
	require.NoError(t, err)
	require.NotEmpty(t, key)
	outbox.err = nil
	b.NotifyUserInsufficientBalance(ctx, user, 0)
	a.NotifyUserInsufficientBalance(ctx, user, 0)
	require.Len(t, outbox.inputs, 1)
	require.Equal(t, key, outbox.inputs[0].SourceKey)
}
