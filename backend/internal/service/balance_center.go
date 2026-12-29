package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	SettingKeyBalanceCenterEnabled             = "balance_center_enabled"
	SettingKeyBalanceCenterEventProbeEnabled   = "balance_center_event_probe_enabled"
	SettingKeyBalanceCenterEmailEnabled        = "balance_center_email_enabled"
	SettingKeyBalanceCenterEmailRecipient      = "balance_center_email_recipient"
	SettingKeyBalanceCenterLowBalanceThreshold = "balance_center_low_balance_threshold"

	BalanceCenterAlertLowBalance        = "low_balance"
	BalanceCenterAlertMultiplierChanged = "multiplier_changed"
	BalanceCenterAlertDeliveryQueued    = "queued"
	BalanceCenterAlertDeliveryAccepted  = "accepted"
	BalanceCenterAlertDeliveryFailed    = "failed"

	balanceCenterDefaultLowBalanceThreshold = 5.0
	balanceCenterFloatTolerance             = 1e-9
)

type BalanceCenterSettings struct {
	Enabled             bool    `json:"enabled"`
	EventProbeEnabled   bool    `json:"event_probe_enabled"`
	EmailEnabled        bool    `json:"email_enabled"`
	EmailRecipient      *string `json:"email_recipient"`
	LowBalanceThreshold float64 `json:"low_balance_threshold"`
}

type BalanceCenterSuccessfulSnapshot struct {
	ConvertedBalance *float64
	RateMultiplier   *float64
}

type BalanceCenterAlertState struct {
	LowBalanceActive        bool
	LowBalanceThreshold     *float64
	NextLowBalanceThreshold *float64
	MultiplierBaseline      *float64
}

type BalanceCenterAlertDecision struct {
	Type      string
	OldValue  *float64
	NewValue  *float64
	Threshold *float64
}

type BalanceCenterService struct {
	repository         BalanceCenterRepository
	settingRepo        SettingRepository
	emailSender        BalanceCenterEmailSender
	alertEmailOutbox   AlertEmailOutboxEnqueuer
	upstreamBalanceBus UpstreamSiteBalanceReminderBus
	liandongEncryptor  SecretEncryptor
	liandongClient     *http.Client
}

type BalanceCenterEmailSender interface {
	SendEmail(context.Context, string, string, string) error
}

type BalanceCenterAlertDeliveryInput struct {
	IdentityKey   string
	SiteID        int64
	AccountID     *int64
	SnapshotID    int64
	AlertType     string
	Recipient     string
	Subject       string
	OldValue      *float64
	NewValue      *float64
	Threshold     *float64
	Status        string
	FailureReason string
	AttemptedAt   time.Time
	AcceptedAt    *time.Time
}

type BalanceCenterSnapshot struct {
	ID               int64           `json:"id"`
	SiteID           int64           `json:"site_id"`
	AccountID        *int64          `json:"account_id,omitempty"`
	AccountName      string          `json:"account_name,omitempty"`
	LegacyKeyID      *int64          `json:"legacy_key_id,omitempty"`
	SiteName         string          `json:"site_name"`
	NormalizedDomain string          `json:"normalized_domain"`
	BaseURL          string          `json:"base_url"`
	Source           string          `json:"source"`
	SourceKey        string          `json:"source_key"`
	Status           string          `json:"status"`
	Balance          *float64        `json:"balance,omitempty"`
	ConvertedBalance *float64        `json:"converted_balance,omitempty"`
	RateMultiplier   *float64        `json:"rate_multiplier,omitempty"`
	ConversionScale  float64         `json:"conversion_scale"`
	Currency         string          `json:"currency"`
	Reason           string          `json:"reason"`
	ProbedAt         time.Time       `json:"probed_at"`
	LastUsedAt       *time.Time      `json:"last_used_at,omitempty"`
	Payload          json.RawMessage `json:"payload,omitempty"`

	InitializeMultiplier bool `json:"-"`
}

type BalanceCenterRepository interface {
	PersistSnapshot(context.Context, *BalanceCenterSnapshot) (*BalanceCenterSnapshot, error)
}

type BalanceCenterAlertRepository interface {
	GetAlertState(context.Context, string, int64, *int64) (BalanceCenterAlertState, error)
	SaveAlertState(context.Context, string, int64, *int64, int64, BalanceCenterAlertState, *BalanceCenterAlertDecision, time.Time) error
	SetNextLowBalanceThreshold(context.Context, string, int64, float64) error
	RecordAlertDelivery(context.Context, *BalanceCenterAlertDeliveryInput) error
}

func NewBalanceCenterService(repository BalanceCenterRepository, settingRepo SettingRepository) *BalanceCenterService {
	return &BalanceCenterService{repository: repository, settingRepo: settingRepo}
}

func ProvideBalanceCenterService(repository BalanceCenterRepository, settingRepo SettingRepository, emailService *EmailService, encryptor SecretEncryptor, alertOutbox *AlertEmailOutboxService, reminderBus UpstreamSiteBalanceReminderBus) *BalanceCenterService {
	service := NewBalanceCenterService(repository, settingRepo)
	service.SetEmailSender(emailService)
	service.SetAlertEmailOutbox(alertOutbox)
	service.SetUpstreamSiteBalanceReminderBus(reminderBus)
	service.SetLiandongDependencies(encryptor, nil)
	return service
}

func (s *BalanceCenterService) SetEmailSender(sender BalanceCenterEmailSender) {
	if s != nil {
		s.emailSender = sender
	}
}

// SetAlertEmailOutbox 将告警投递切换为持久化汇总队列，探测协程不再直接等待 SMTP。
func (s *BalanceCenterService) SetAlertEmailOutbox(outbox AlertEmailOutboxEnqueuer) {
	if s != nil {
		s.alertEmailOutbox = outbox
	}
}

func (s *BalanceCenterService) PersistSnapshot(ctx context.Context, snapshot *BalanceCenterSnapshot) (*BalanceCenterSnapshot, error) {
	if s == nil || s.repository == nil {
		return nil, errors.New("余额中心仓储不可用")
	}
	settings, err := s.GetSettings(ctx)
	if err != nil {
		return nil, err
	}
	_, mobileEnabled := mobileAlertDigest()
	if !settings.Enabled && !mobileEnabled {
		return nil, nil
	}
	persisted, err := s.repository.PersistSnapshot(ctx, snapshot)
	if err != nil || persisted == nil {
		return persisted, err
	}
	// 倍率失败不应阻断独立成功的余额告警；完全没有成功余额的失败快照仍只做留痕。
	if persisted.Status != "ok" && persisted.ConvertedBalance == nil {
		return persisted, nil
	}
	var mobileErr error
	// 桌面和手机共用站点事件，不依赖手机口令或邮件投递成功。
	if mobileRepo, ok := s.repository.(mobileAlertRepository); ok {
		mobileCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		mobileErr = mobileRepo.CaptureMobileBalanceAlerts(mobileCtx, persisted, settings.LowBalanceThreshold)
		cancel()
	}
	if !settings.Enabled {
		return persisted, mobileErr
	}
	return persisted, errors.Join(mobileErr, s.processSnapshotEmailAlerts(ctx, persisted, settings))
}

func (s *BalanceCenterService) processSnapshotEmailAlerts(ctx context.Context, persisted *BalanceCenterSnapshot, settings *BalanceCenterSettings) error {
	// 手动探测与定时探测可在不同节点并发。只在持久队列模式下将判定、入队和状态推进放进同一事务。
	if repo, ok := s.repository.(interface {
		WithBalanceAlertTx(context.Context, *BalanceCenterSnapshot, func(context.Context) error) error
	}); ok && s.alertEmailOutbox != nil {
		return repo.WithBalanceAlertTx(ctx, persisted, func(txCtx context.Context) error {
			return s.applySnapshotEmailAlerts(txCtx, persisted, settings)
		})
	}
	return s.applySnapshotEmailAlerts(ctx, persisted, settings)
}

func (s *BalanceCenterService) applySnapshotEmailAlerts(ctx context.Context, persisted *BalanceCenterSnapshot, settings *BalanceCenterSettings) error {
	alertRepo, ok := s.repository.(BalanceCenterAlertRepository)
	if !ok {
		return errors.New("余额告警仓储不可用")
	}
	identityKey := balanceCenterAlertIdentityKey(persisted)
	state, err := alertRepo.GetAlertState(ctx, identityKey, persisted.SiteID, persisted.AccountID)
	if err != nil {
		return fmt.Errorf("读取余额告警状态失败: %w", err)
	}
	// 复制后可能先探测到源账号，随后才换成新配置。只更新倍率基线，不屏蔽低余额。
	if persisted.InitializeMultiplier && persisted.RateMultiplier != nil {
		state.MultiplierBaseline = nil
	}
	decisions, next := EvaluateBalanceCenterAlerts(state, BalanceCenterSuccessfulSnapshot{
		ConvertedBalance: persisted.ConvertedBalance,
		RateMultiplier:   persisted.RateMultiplier,
	}, settings.LowBalanceThreshold)
	if err := alertRepo.SaveAlertState(ctx, identityKey, persisted.SiteID, persisted.AccountID, persisted.ID, next, nil, persisted.ProbedAt); err != nil {
		return fmt.Errorf("保存余额告警基线失败: %w", err)
	}
	if len(decisions) == 0 || !settings.EmailEnabled || (s.alertEmailOutbox == nil && s.emailSender == nil) {
		return nil
	}
	var recipients []string
	if settings.EmailRecipient != nil {
		address, err := parseSMTPAddress(*settings.EmailRecipient, "recipient")
		if err != nil {
			return errors.New("余额中心告警收件邮箱无效")
		}
		recipients = []string{address.Address}
	} else {
		var err error
		recipients, err = s.balanceCenterAlertRecipients(ctx)
		if err != nil {
			return err
		}
	}
	if len(recipients) == 0 {
		return nil
	}

	current := next
	var sendErrors []error
	for i := range decisions {
		decision := decisions[i]
		accepted := true
		subject, body := buildBalanceCenterAlertEmail(persisted, decision)
		for _, recipient := range recipients {
			attemptedAt := time.Now().UTC()
			delivery := &BalanceCenterAlertDeliveryInput{
				IdentityKey: identityKey, SiteID: persisted.SiteID, AccountID: persisted.AccountID,
				SnapshotID: persisted.ID, AlertType: decision.Type, Recipient: strings.ToLower(recipient), Subject: subject,
				OldValue: decision.OldValue, NewValue: decision.NewValue, Threshold: decision.Threshold,
				Status: BalanceCenterAlertDeliveryAccepted, AttemptedAt: attemptedAt,
			}
			if s.alertEmailOutbox != nil {
				delivery.Status = BalanceCenterAlertDeliveryQueued
				enqueueErr := s.alertEmailOutbox.Enqueue(ctx, &AlertEmailOutboxInput{
					SourceType: AlertEmailSourceBalanceCenter,
					SourceID:   strconv.FormatInt(persisted.ID, 10),
					SourceKey:  fmt.Sprintf("snapshot:%d:%s", persisted.ID, decision.Type),
					AlertType:  decision.Type,
					Recipient:  recipient,
					Subject:    subject,
					BodyHTML:   body,
					CreatedAt:  attemptedAt,
				})
				if enqueueErr != nil {
					accepted = false
					delivery.Status = BalanceCenterAlertDeliveryFailed
					delivery.FailureReason = "告警邮件入队失败"
					sendErrors = append(sendErrors, fmt.Errorf("写入%s告警邮件队列失败: %w", balanceCenterAlertTypeName(decision.Type), enqueueErr))
				}
			} else if sendErr := s.emailSender.SendEmail(ctx, recipient, subject, body); sendErr != nil {
				accepted = false
				delivery.Status = BalanceCenterAlertDeliveryFailed
				delivery.FailureReason = "SMTP 未接受"
				sendErrors = append(sendErrors, fmt.Errorf("发送余额告警邮件失败: %w", sendErr))
			} else {
				delivery.AcceptedAt = &attemptedAt
			}
			if auditErr := alertRepo.RecordAlertDelivery(ctx, delivery); auditErr != nil {
				sendErrors = append(sendErrors, fmt.Errorf("记录余额告警投递失败: %w", auditErr))
			}
		}
		if accepted {
			current = AcceptBalanceCenterAlert(current, decision)
			if saveErr := alertRepo.SaveAlertState(ctx, identityKey, persisted.SiteID, persisted.AccountID, persisted.ID, current, &decision, persisted.ProbedAt); saveErr != nil {
				sendErrors = append(sendErrors, fmt.Errorf("推进余额告警状态失败: %w", saveErr))
			}
		}
	}
	return errors.Join(sendErrors...)
}

func balanceCenterAlertTypeName(alertType string) string {
	if alertType == BalanceCenterAlertMultiplierChanged {
		return "倍率变化"
	}
	return "余额不足"
}

func (s *BalanceCenterService) balanceCenterAlertRecipients(ctx context.Context) ([]string, error) {
	raw, err := s.settingRepo.GetValue(ctx, SettingKeyOpsEmailNotificationConfig)
	if err != nil {
		if errors.Is(err, ErrSettingNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("读取余额告警收件人失败: %w", err)
	}
	var config OpsEmailNotificationConfig
	if err := json.Unmarshal([]byte(raw), &config); err != nil {
		return nil, errors.New("余额告警收件人配置无效")
	}
	seen := make(map[string]struct{})
	result := make([]string, 0, len(config.Alert.Recipients))
	for _, item := range config.Alert.Recipients {
		address := strings.TrimSpace(strings.ToLower(item))
		if address == "" {
			continue
		}
		if _, ok := seen[address]; ok {
			continue
		}
		seen[address] = struct{}{}
		result = append(result, address)
	}
	sort.Strings(result)
	return result, nil
}

func balanceCenterAlertIdentityKey(snapshot *BalanceCenterSnapshot) string {
	if snapshot.AccountID != nil {
		return fmt.Sprintf("account:%d", *snapshot.AccountID)
	}
	return fmt.Sprintf("site:%d", snapshot.SiteID)
}

func buildBalanceCenterAlertEmail(snapshot *BalanceCenterSnapshot, decision BalanceCenterAlertDecision) (string, string) {
	value := func(input *float64) string {
		if input == nil {
			return "-"
		}
		return strconv.FormatFloat(*input, 'f', -1, 64)
	}
	siteName := strings.TrimSpace(snapshot.SiteName)
	if decision.Type == BalanceCenterAlertLowBalance {
		body := fmt.Sprintf("%s余额：%s元", html.EscapeString(siteName), value(snapshot.ConvertedBalance))
		if !snapshot.ProbedAt.IsZero() {
			body += fmt.Sprintf("<br>采集时间：%s（北京时间）。以上为触发提醒时的余额，当前余额请查看余额中心。", snapshot.ProbedAt.In(time.FixedZone("CST", 8*60*60)).Format("2006-01-02 15:04:05"))
		}
		return fmt.Sprintf("%s-余额低于%s元", siteName, value(decision.Threshold)),
			body
	}

	direction := "上涨"
	if decision.OldValue != nil && decision.NewValue != nil && *decision.NewValue < *decision.OldValue {
		direction = "下降"
	}
	accountName := balanceCenterAlertAccountLabel(snapshot)
	return fmt.Sprintf("%s-%s账号-倍率%s", siteName, accountName, direction),
		fmt.Sprintf("%s %s账号倍率%s，%s->%s", html.EscapeString(siteName), html.EscapeString(accountName), direction, value(decision.OldValue), value(decision.NewValue))
}

func balanceCenterAlertAccountLabel(snapshot *BalanceCenterSnapshot) string {
	accountName := strings.TrimSpace(snapshot.AccountName)
	if siteName := strings.TrimSpace(snapshot.SiteName); siteName != "" {
		accountName = strings.TrimSpace(strings.TrimPrefix(accountName, "【"+siteName+"】"))
	}
	if accountName != "" {
		return accountName
	}
	return balanceCenterAccountLabel(snapshot.AccountID)
}

func balanceCenterAccountLabel(accountID *int64) string {
	if accountID == nil {
		return "历史账号"
	}
	return strconv.FormatInt(*accountID, 10)
}

func (s *BalanceCenterService) GetSettings(ctx context.Context) (*BalanceCenterSettings, error) {
	settings := &BalanceCenterSettings{LowBalanceThreshold: balanceCenterDefaultLowBalanceThreshold}
	if s == nil || s.settingRepo == nil {
		return settings, nil
	}
	values, err := s.settingRepo.GetMultiple(ctx, []string{
		SettingKeyBalanceCenterEnabled,
		SettingKeyBalanceCenterEventProbeEnabled,
		SettingKeyBalanceCenterEmailEnabled,
		SettingKeyBalanceCenterEmailRecipient,
		SettingKeyBalanceCenterLowBalanceThreshold,
	})
	if err != nil {
		return nil, fmt.Errorf("读取余额中心设置失败: %w", err)
	}
	settings.Enabled = parseBalanceCenterBool(values[SettingKeyBalanceCenterEnabled])
	settings.EventProbeEnabled = parseBalanceCenterBool(values[SettingKeyBalanceCenterEventProbeEnabled])
	settings.EmailEnabled = parseBalanceCenterBool(values[SettingKeyBalanceCenterEmailEnabled])
	if recipient := strings.TrimSpace(values[SettingKeyBalanceCenterEmailRecipient]); recipient != "" {
		settings.EmailRecipient = &recipient
	}
	// 页面只暴露邮件开关；开启邮件即需要采集，兼容历史隐藏总开关关闭的配置。
	settings.Enabled = settings.Enabled || settings.EmailEnabled
	settings.EventProbeEnabled = settings.EventProbeEnabled || settings.EmailEnabled
	if value, parseErr := strconv.ParseFloat(values[SettingKeyBalanceCenterLowBalanceThreshold], 64); parseErr == nil && value >= 0 && !math.IsInf(value, 0) && !math.IsNaN(value) {
		settings.LowBalanceThreshold = value
	}
	return settings, nil
}

func (s *BalanceCenterService) UpdateSettings(ctx context.Context, settings *BalanceCenterSettings) error {
	if s == nil || s.settingRepo == nil {
		return errors.New("余额中心设置仓储不可用")
	}
	if settings == nil || settings.LowBalanceThreshold < 0 || math.IsInf(settings.LowBalanceThreshold, 0) || math.IsNaN(settings.LowBalanceThreshold) {
		return errors.New("低余额阈值必须是大于或等于 0 的有限数值")
	}
	values := map[string]string{
		SettingKeyBalanceCenterEnabled:             strconv.FormatBool(settings.Enabled),
		SettingKeyBalanceCenterEventProbeEnabled:   strconv.FormatBool(settings.EventProbeEnabled),
		SettingKeyBalanceCenterEmailEnabled:        strconv.FormatBool(settings.EmailEnabled),
		SettingKeyBalanceCenterLowBalanceThreshold: strconv.FormatFloat(settings.LowBalanceThreshold, 'f', -1, 64),
	}
	// 旧客户端省略此字段时保留已配置的邮箱，显式空字符串才恢复沿用运维告警收件人。
	if settings.EmailRecipient != nil {
		recipient := strings.TrimSpace(*settings.EmailRecipient)
		if recipient != "" {
			address, err := parseSMTPAddress(*settings.EmailRecipient, "recipient")
			if err != nil {
				return errors.New("余额中心告警收件邮箱无效")
			}
			recipient = address.Address
		}
		values[SettingKeyBalanceCenterEmailRecipient] = recipient
		settings.EmailRecipient = &recipient
	}
	return s.settingRepo.SetMultiple(ctx, values)
}

func (s *BalanceCenterService) SetNextLowBalanceThreshold(ctx context.Context, accountID int64, threshold float64) error {
	if accountID <= 0 || threshold < 0 || math.IsInf(threshold, 0) || math.IsNaN(threshold) {
		return errors.New("账号或下一提醒阈值无效")
	}
	if s == nil {
		return errors.New("余额中心服务不可用")
	}
	alertRepo, ok := s.repository.(BalanceCenterAlertRepository)
	if !ok {
		return errors.New("余额告警仓储不可用")
	}
	return alertRepo.SetNextLowBalanceThreshold(ctx, fmt.Sprintf("account:%d", accountID), accountID, threshold)
}

func EvaluateBalanceCenterAlerts(state BalanceCenterAlertState, snapshot BalanceCenterSuccessfulSnapshot, threshold float64) ([]BalanceCenterAlertDecision, BalanceCenterAlertState) {
	next := cloneBalanceCenterAlertState(state)
	decisions := make([]BalanceCenterAlertDecision, 0, 2)
	if snapshot.ConvertedBalance != nil {
		resetThreshold := threshold
		if state.LowBalanceActive && state.LowBalanceThreshold != nil {
			resetThreshold = *state.LowBalanceThreshold
		}
		if *snapshot.ConvertedBalance >= resetThreshold {
			next.LowBalanceActive = false
			next.LowBalanceThreshold = nil
			next.NextLowBalanceThreshold = nil
		} else if state.LowBalanceActive {
			if state.NextLowBalanceThreshold != nil && *snapshot.ConvertedBalance <= *state.NextLowBalanceThreshold {
				value := *snapshot.ConvertedBalance
				thresholdValue := *state.NextLowBalanceThreshold
				decisions = append(decisions, BalanceCenterAlertDecision{
					Type:      BalanceCenterAlertLowBalance,
					NewValue:  &value,
					Threshold: &thresholdValue,
				})
			}
		} else if !state.LowBalanceActive {
			value := *snapshot.ConvertedBalance
			thresholdValue := threshold
			decisions = append(decisions, BalanceCenterAlertDecision{
				Type:      BalanceCenterAlertLowBalance,
				NewValue:  &value,
				Threshold: &thresholdValue,
			})
		}
	}

	if snapshot.RateMultiplier == nil {
		return decisions, next
	}
	if state.MultiplierBaseline == nil {
		value := *snapshot.RateMultiplier
		next.MultiplierBaseline = &value
		return decisions, next
	}
	if math.Abs(*snapshot.RateMultiplier-*state.MultiplierBaseline) <= balanceCenterFloatTolerance {
		return decisions, next
	}
	oldValue := *state.MultiplierBaseline
	newValue := *snapshot.RateMultiplier
	decisions = append(decisions, BalanceCenterAlertDecision{
		Type:     BalanceCenterAlertMultiplierChanged,
		OldValue: &oldValue,
		NewValue: &newValue,
	})
	return decisions, next
}

func AcceptBalanceCenterAlert(state BalanceCenterAlertState, decision BalanceCenterAlertDecision) BalanceCenterAlertState {
	next := cloneBalanceCenterAlertState(state)
	switch decision.Type {
	case BalanceCenterAlertLowBalance:
		if !next.LowBalanceActive && decision.Threshold != nil {
			value := *decision.Threshold
			next.LowBalanceThreshold = &value
		}
		next.LowBalanceActive = true
		if next.NextLowBalanceThreshold != nil && decision.Threshold != nil && *next.NextLowBalanceThreshold == *decision.Threshold {
			next.NextLowBalanceThreshold = nil
		}
	case BalanceCenterAlertMultiplierChanged:
		if decision.NewValue != nil {
			value := *decision.NewValue
			next.MultiplierBaseline = &value
		}
	}
	return next
}

func cloneBalanceCenterAlertState(state BalanceCenterAlertState) BalanceCenterAlertState {
	next := state
	if state.LowBalanceThreshold != nil {
		value := *state.LowBalanceThreshold
		next.LowBalanceThreshold = &value
	}
	if state.NextLowBalanceThreshold != nil {
		value := *state.NextLowBalanceThreshold
		next.NextLowBalanceThreshold = &value
	}
	if state.MultiplierBaseline != nil {
		value := *state.MultiplierBaseline
		next.MultiplierBaseline = &value
	}
	return next
}

func parseBalanceCenterBool(value string) bool {
	parsed, err := strconv.ParseBool(value)
	return err == nil && parsed
}
