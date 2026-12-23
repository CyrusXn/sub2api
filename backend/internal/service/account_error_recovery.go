package service

import (
	"context"
	"errors"
	"fmt"
	"html"
	"math"
	"strconv"
	"strings"
	"time"
)

// AccountErrorRecoveryDelay 只为明确可重试的原因安排复查；未知、认证及封禁错误需要人工处理。
func AccountErrorRecoveryDelay(message string) time.Duration {
	if isUpstreamBillingStopMessage(message) || strings.HasPrefix(message, "Stream data interval timeout (repeated failures) for model:") {
		return 5 * time.Minute
	}
	if raw, ok := strings.CutPrefix(message, "Custom error code "); ok {
		codeText, _, found := strings.Cut(raw, ":")
		code, err := strconv.Atoi(codeText)
		if found && err == nil && code >= 500 && code <= 599 {
			return 5 * time.Minute
		}
	}
	return 0
}

// CanRecoverAccountFromBillingProbe 不用旧余额，也不把付款、鉴权失败当作可用证据。
func CanRecoverAccountFromBillingProbe(snapshot *UpstreamBillingProbeSnapshot) bool {
	if snapshot == nil || snapshot.LastAttemptAt.IsZero() {
		return false
	}
	switch snapshot.HTTPStatus {
	case 401, 402, 403, 429:
		return false
	}
	b := snapshot.Balance
	return b != nil && b.Status == UpstreamBillingProbeStatusOK && b.ReceivedAt != nil &&
		!b.ReceivedAt.Before(snapshot.LastAttemptAt) && b.Amount != nil && *b.Amount > 0 && !math.IsInf(*b.Amount, 0)
}

const AlertEmailSourceAccountSchedulingError = "account_scheduling_error"

// AccountSchedulingErrorNotifier 与余额告警共用收件人和持久邮件队列，但不等待余额告警的聚合窗口。
type AccountSchedulingErrorNotifier struct {
	settings *BalanceCenterService
	outbox   AlertEmailOutboxEnqueuer
}

func NewAccountSchedulingErrorNotifier(settings SettingRepository, outbox *AlertEmailOutboxService) *AccountSchedulingErrorNotifier {
	return &AccountSchedulingErrorNotifier{settings: NewBalanceCenterService(nil, settings), outbox: outbox}
}

func (n *AccountSchedulingErrorNotifier) schedulingAlertRecipients(ctx context.Context) ([]string, error) {
	settings, err := n.settings.GetSettings(ctx)
	if err != nil {
		return nil, err
	}
	if settings.EmailRecipient != nil {
		return []string{*settings.EmailRecipient}, nil
	}
	return n.settings.balanceCenterAlertRecipients(ctx)
}

func (n *AccountSchedulingErrorNotifier) Notify(ctx context.Context, id int64, name, message string, occurredAt time.Time) error {
	recipients, err := n.schedulingAlertRecipients(ctx)
	if err != nil {
		return err
	}
	subject, body := buildAccountSchedulingErrorEmail(id, name, message, occurredAt)
	sourceID := strconv.FormatInt(id, 10)
	var result error
	for _, recipient := range recipients {
		address, err := parseSMTPAddress(recipient, "recipient")
		if err != nil {
			result = errors.Join(result, errors.New("账号停调告警收件邮箱无效"))
			continue
		}
		if err := n.outbox.Enqueue(ctx, &AlertEmailOutboxInput{SourceType: AlertEmailSourceAccountSchedulingError,
			SourceID: sourceID, SourceKey: sourceID + ":" + strconv.FormatInt(occurredAt.UnixMicro(), 10), AlertType: "account_error",
			Recipient: address.Address, Subject: subject, BodyHTML: body, CreatedAt: occurredAt, AvailableAt: occurredAt}); err != nil {
			result = errors.Join(result, err)
		}
	}
	return result
}

func buildAccountSchedulingErrorEmail(id int64, name, message string, occurredAt time.Time) (string, string) {
	if message == legacyUpstreamBalanceMessage {
		message = upstreamBillingUnknownMessage
	}
	name = strings.Join(strings.Fields(redactOpsAlertEmailText(name)), " ")
	nameRunes := []rune(name)
	name = string(nameRunes[:min(len(nameRunes), 100)])
	// SetError 可能保存的是截断的原始 JSON 或附加的验证链接。邮件只保留首行的可读错误，不外传原始对象、响应头或链接。
	original := message
	message, _, _ = strings.Cut(message, "\n")
	if cut := strings.IndexAny(message, "\r{["); cut >= 0 {
		message = message[:cut]
	}
	for _, marker := range []string{"http://", "https://", "headers:", "authorization:", "cookie:", "<!doctype", "<html", "<script"} {
		if cut := strings.Index(strings.ToLower(message), marker); cut >= 0 {
			message = message[:cut]
		}
	}
	message = redactOpsAlertEmailText(message)
	if message == "" && original != "" {
		message = "原始错误包含结构化响应，请在账号管理中查看详情。"
	}
	if message == "" {
		message = "未提供错误内容"
	}
	detail := []rune(message)
	message = string(detail[:min(len(detail), 350)])
	return fmt.Sprintf("[上游账号停止调度] %s（#%d）", name, id),
		fmt.Sprintf("<p>账号：%s（ID：%d）</p><p>当时状态：错误；调度已关闭</p><p>错误：%s</p><p>发生时间：%s（北京时间）</p>",
			html.EscapeString(name), id, html.EscapeString(message), occurredAt.In(time.FixedZone("CST", 8*60*60)).Format("2006-01-02 15:04:05"))
}
