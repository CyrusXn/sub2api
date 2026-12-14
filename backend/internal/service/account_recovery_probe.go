package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/claude"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/gin-gonic/gin"
)

const recoveryModelTestKey = "account_recovery_model_test"

type recoveryModelTestResult struct {
	hasText, completed, failed bool
	started                    time.Time
	firstTextMs                int64
	captureText, textOverflow  bool
	captureCost                bool
	text                       string
	model                      string
	cost                       publicMonitorCostCapture
	captureError               func(string)
}

func recoveryModelTest(c *gin.Context) *recoveryModelTestResult {
	value, _ := c.Get(recoveryModelTestKey)
	result, _ := value.(*recoveryModelTestResult)
	return result
}

func (s *UpstreamBillingProbeService) verifyRecoveryModel(ctx context.Context, account *Account, snapshot *UpstreamBillingProbeSnapshot) bool {
	if s.accountTestService == nil || account.Status != StatusError || account.Schedulable ||
		!upstreamBillingProbeEnabled(account) || account.IsQuotaExceeded() || !CanRecoverAccountFromBillingProbe(snapshot) {
		return false
	}
	checker, ok := s.accountRepo.(upstreamBillingProbeRecoveryChecker)
	if !ok {
		return false
	}
	// 手动刷新余额也必须满足同一套恢复条件。写回时再核对账号版本和暂停状态。
	due, err := checker.IsAccountErrorRecoveryDue(ctx, account.ID, snapshot.LastAttemptAt)
	return err == nil && due && s.accountTestService.verifyRecoveryModel(ctx, account)
}

func (s *AccountTestService) verifyRecoveryModel(ctx context.Context, account *Account) bool {
	// 影子号取用其他账号凭据，TypeSafe 没有常规文本探针；不能用它们替代同账号的模型成功证据。
	if s.httpUpstream == nil || account.Type != AccountTypeAPIKey || account.IsCredentialShadow() || account.IsTypeSafe() {
		return false
	}
	ctx, cancel := context.WithTimeout(WithHTTPUpstreamRedirectsDisabled(ctx), upstreamBillingProbeRequestTimeout)
	defer cancel()
	model := s.recoveryProbeModel(ctx, account)
	if model == "" || ctx.Err() != nil {
		return false
	}

	// 复用常规探针的协议和出站配置，但不让诊断请求修改错误、限流或调度状态。
	probe := NewAccountTestService(nil, nil, nil, nil, nil, s.httpUpstream, s.cfg, s.tlsFPProfileService)
	probe.SetOpenAIGatewayService(s.openaiGatewayService)
	probe.SetSettingService(s.settingService)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, "/", nil)
	c.Set(accountTestBackgroundKey, true)
	c.Set(textStreamTimingDisabledKey, true)
	result := &recoveryModelTestResult{}
	c.Set(recoveryModelTestKey, result)
	initAccountTestLogger(c, account.ID, model, AccountTestModeDefault)
	err := probe.testLoadedAccountConnection(c, account, model, "Reply with OK.", AccountTestModeDefault, AccountTestOptions{})
	return err == nil && ctx.Err() == nil && result.completed && result.hasText && !result.failed
}

func (s *AccountTestService) recoveryProbeModel(ctx context.Context, account *Account) string {
	mapping := account.GetModelMapping()
	usable := func(model string) bool {
		if model == "" || strings.Contains(model, "*") || !account.IsModelSupported(model) || account.isModelRateLimitedWithContext(ctx, model) {
			return false
		}
		mapped := strings.ToLower(strings.TrimSpace(account.GetMappedModel(model)))
		return mapped != "" && !strings.Contains(mapped, "*") && !isGrokMediaFamilyModel(mapped) &&
			!isImageGenerationModel(mapped) && !isOpenAIImageModel(mapped) &&
			!strings.Contains(mapped, "embedding") && !strings.Contains(mapped, "moderation") && !strings.Contains(mapped, "rerank")
	}
	models := make([]string, 0, len(mapping))
	for model := range mapping {
		if usable(model) {
			models = append(models, model)
		}
	}
	if len(models) > 0 {
		sort.Strings(models)
		return models[0]
	}
	if account.IsOpenAI() {
		if discovered, err := s.FetchOpenAIAccountModels(ctx, account); err == nil {
			for _, model := range discovered {
				if usable(model.ID) {
					models = append(models, model.ID)
				}
			}
			sort.Strings(models)
			if len(models) > 0 {
				return models[0]
			}
			return ""
		}
	}
	model := account.providerDefaultTestModel()
	if model == "" {
		switch {
		case account.IsOpenAI():
			model = openai.DefaultTestModel
		case account.IsGemini():
			model = geminiDefaultTestModel(account)
		case account.Platform == PlatformGrok:
			model = grokDefaultResponsesModel
		default:
			model = claude.DefaultTestModel
		}
	}
	if usable(model) {
		return model
	}
	return ""
}
