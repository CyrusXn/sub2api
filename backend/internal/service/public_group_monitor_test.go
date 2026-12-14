//go:build unit

package service

import (
	"context"
	"encoding/json"

	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/stretchr/testify/require"
)

func TestPublicGroupMonitorStatusSelection(t *testing.T) {
	now := time.Now().Truncate(time.Minute)
	points := []PublicGroupMonitorPoint{
		{Source: "quiz", CheckedAt: now.Add(-time.Minute), Status: MonitorStatusError},
		{Source: "probe", CheckedAt: now.Add(-2 * time.Minute), Status: "unknown"},
		{Source: "probe", CheckedAt: now.Add(-3 * time.Minute), Status: MonitorStatusError},
		{Source: "traffic", CheckedAt: now.Add(-48 * time.Hour), Status: MonitorStatusOperational},
	}
	require.Equal(t, MonitorStatusError, selectPublicGroupHealth(points).Status)
	require.Equal(t, MonitorStatusOperational, selectPublicGroupHealth(points[3:]).Status)
	require.Nil(t, selectPublicGroupHealth(points[:2]))
}

func TestPublicGroupMonitorLunaModels(t *testing.T) {
	require.False(t, publicMonitorAllowsModel("【GPT】请神", "GPT-6-LUNA-high"))
	require.False(t, publicMonitorAllowsModel("有 Luna 但不是专线", "gpt-5.6-luna"))
	require.True(t, publicMonitorAllowsModel("【GPT】luna专用", "gpt-6-luna"))
	require.True(t, publicMonitorAllowsModel("GPT Luna-only", "gpt-6-luna"))
	require.True(t, publicMonitorAllowsModel("【GPT】请神", "gpt-6.2"))
}

func TestPublicGroupMonitorOnlyShowsValidQuizResultsPublicly(t *testing.T) {
	for _, point := range []PublicGroupMonitorPoint{
		{Status: MonitorStatusError, ResultText: "20"},
		{Status: MonitorStatusError},
		{Status: MonitorStatusOperational, ResultText: "20"},
		{Status: MonitorStatusOperational},
	} {
		require.False(t, visiblePublicQuiz(point, false))
		require.True(t, visiblePublicQuiz(point, true))
	}
	require.True(t, visiblePublicQuiz(PublicGroupMonitorPoint{Status: MonitorStatusOperational, ResultText: " 21\n"}, false))
}

func TestPublicGroupMonitorDomesticProvider(t *testing.T) {
	for _, name := range []string{"【国模】", "专线 GLM-5", "DeepSeek V4", "Kimi K2", "MiniMax-M2"} {
		require.Equal(t, "domestic", publicGroupMonitorProvider(name, "openai", nil))
	}
	require.Equal(t, "domestic", publicGroupMonitorProvider("专线", "zhipu", nil))
	require.Equal(t, "domestic", publicGroupMonitorProvider("专线", "openai", []PublicGroupMonitorModel{{Model: "glm-5"}}))
	require.Equal(t, "openai", publicGroupMonitorProvider("OpenAI", "openai", []PublicGroupMonitorModel{{Model: "gpt-6"}, {Model: "glm-5"}}))
}

func TestPublicGroupMonitorQuizRequiresIndependentSelection(t *testing.T) {
	cheap, expensive := 0.06, 2.0
	g := PublicGroupMonitorGroup{
		PublicGroupMonitorConfig: PublicGroupMonitorConfig{QuizMinutes: 60},
		Models: []PublicGroupMonitorModel{
			{Model: "cheap", Platform: "openai", Available: true, UnitPrice: &cheap},
			{Model: "expensive", Platform: "anthropic", Available: true, UnitPrice: &expensive},
		},
	}
	require.Equal(t, "cheap", g.SelectedMonitorModel("probe").Model)
	require.Empty(t, g.SelectedMonitorModel("quiz").Model)
	g.QuizModel, g.QuizPlatform = "expensive", "anthropic"
	require.Equal(t, "cheap", g.SelectedMonitorModel("probe").Model)
	require.Equal(t, "expensive", g.SelectedMonitorModel("quiz").Model)
	g.QuizMinutes = 0
	require.Empty(t, g.SelectedMonitorModel("quiz").Model)
}

func TestPublicGroupQuizGrading(t *testing.T) {
	require.True(t, publicGroupQuizCorrect("\n21\n"))
	require.False(t, publicGroupQuizCorrect("121"))
	require.False(t, publicGroupQuizCorrect("不是21，答案是29"))
}

func TestPublicGroupProbeThreshold(t *testing.T) {
	require.Equal(t, MonitorStatusOperational, publicGroupProbeStatus(true, 9999))
	require.Equal(t, MonitorStatusDegraded, publicGroupProbeStatus(true, 10000))
	require.Equal(t, MonitorStatusError, publicGroupProbeStatus(false, 0))
}

type publicMonitorDeniedUpstream struct {
	HTTPUpstream
	calls      int
	replayable bool
}

func (u *publicMonitorDeniedUpstream) DoWithTLS(req *http.Request, _ string, _ int64, _ int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	u.calls++
	u.replayable = req.GetBody != nil
	return &http.Response{StatusCode: http.StatusForbidden, Body: io.NopCloser(strings.NewReader(`{"error":"denied"}`))}, nil
}

func TestPublicGroupProbeVertexDeniedDoesNotWriteAccountState(t *testing.T) {
	account := &Account{Platform: PlatformAnthropic, Type: AccountTypeServiceAccount, Credentials: map[string]any{
		"service_account_json": `{"project_id":"test-project","client_email":"test@example.test","private_key":"unused"}`,
	}}
	key, err := parseVertexServiceAccountKey(account)
	require.NoError(t, err)
	cache := newClaudeTokenCacheStub()
	cache.tokens[vertexServiceAccountCacheKey(account, key)] = "test-token"
	upstream := &publicMonitorDeniedUpstream{}
	probe := &AccountTestService{claudeTokenProvider: &ClaudeTokenProvider{tokenCache: cache}, httpUpstream: upstream}
	point := probe.runPublicGroupProbe(context.Background(), account, PublicGroupMonitorPoint{Model: "claude-sonnet-4-6", Source: "probe"}, nil)
	require.Equal(t, 1, upstream.calls)
	require.False(t, upstream.replayable)
	require.Equal(t, MonitorStatusError, point.Status)
}

func TestPublicGroupProbeDoesNotUseBufferedAccountTestPaths(t *testing.T) {
	upstream := &publicMonitorDeniedUpstream{}
	probe := &AccountTestService{httpUpstream: upstream}
	for _, account := range []*Account{
		{Platform: PlatformAnthropic, Type: AccountTypeBedrock},
		{Platform: PlatformAntigravity, Type: AccountTypeOAuth},
	} {
		point := probe.runPublicGroupProbe(context.Background(), account, PublicGroupMonitorPoint{Model: "claude-sonnet-4-6", Source: "probe"}, nil)
		require.Equal(t, "unknown", point.Status)
		require.Nil(t, point.LatencyMs)
	}
	require.Zero(t, upstream.calls)
}

func TestPublicMonitorTextWithoutPrice(t *testing.T) {
	factory := &ModelFactoryService{plaza: &ModelPlazaService{}}
	require.True(t, factory.isPublicMonitorText("deepseek-v4.1-flash"))
	require.True(t, factory.isPublicMonitorText("mimo-v2.6-pro"))
	require.False(t, factory.isPublicMonitorText("deepseek-v4-flash-vision-exp"))
	require.False(t, factory.isPublicMonitorText("qwen3-omni"))
	require.True(t, factory.isPublicMonitorText("models/gemini-8-flash"))
	require.False(t, factory.isPublicMonitorText("unclassified-model"))
	require.False(t, factory.isPublicMonitorText("gemini-8-embedding"))
}

func TestPublicGroupProbeFailover(t *testing.T) {
	accounts := []*Account{{ID: 1, Name: "派大星"}, {ID: 2, Name: "龙元"}, {ID: 3, Name: "备用"}}
	for _, tc := range []struct {
		name      string
		states    []string
		want      string
		stopEarly bool
	}{
		{"首账号失败后切号成功", []string{MonitorStatusError, MonitorStatusOperational}, MonitorStatusOperational, false},
		{"所有账号均失败", []string{MonitorStatusError, MonitorStatusError, MonitorStatusError}, MonitorStatusError, false},
		{"有账号未能实际出站", []string{MonitorStatusError, "unknown", MonitorStatusError}, "unknown", false},
		{"总时限耗尽未试完", []string{MonitorStatusError}, "unknown", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			point := PublicGroupMonitorPoint{Source: "probe", Status: "unknown", Model: "gpt-6.2-sol"}
			now, cost := time.Now(), 0.01
			calls := 0
			got := runPublicGroupProbeAttempts(ctx, accounts, point, func(_ context.Context, a *Account, p PublicGroupMonitorPoint) PublicGroupMonitorPoint {
				require.Equal(t, int64(calls+1), a.ID)
				require.Empty(t, p.Attempts)
				p.Status = tc.states[calls]
				calls++
				p.AccountID, p.AccountName = a.ID, a.Name
				if p.Status != "unknown" {
					p.AttemptedAt, p.EstimatedCost = &now, &cost
				}
				if p.Status != MonitorStatusOperational {
					p.Message = "账号请求失败"
				}
				if tc.stopEarly {
					cancel()
				}
				return p
			})
			require.Equal(t, tc.want, got.Status)
			require.Equal(t, len(tc.states), calls)
			require.Len(t, got.Attempts, calls)
			require.Equal(t, "派大星", got.Attempts[0].AccountName)
			require.Equal(t, "账号请求失败", got.Attempts[0].Message)
			require.Equal(t, &cost, got.Attempts[0].EstimatedCost)
			if got.Status == MonitorStatusOperational {
				require.Equal(t, "龙元", got.AccountName)
			}
			public, err := json.Marshal(got)
			require.NoError(t, err)
			require.NotContains(t, string(public), "派大星")
			require.NotContains(t, string(public), "账号请求失败")
		})
	}
}

func TestPublicGroupMonitorProbePriorityAndLatestPricedDefault(t *testing.T) {
	cheap, regular, costly := 1.0, 5.0, 10.0
	g := PublicGroupMonitorGroup{RoutingPlatform: "openai", Models: []PublicGroupMonitorModel{
		{Model: "gpt-4o-2024-08-06", Platform: "openai", Available: true, UnitPrice: &cheap},
		{Model: "gpt-6.2-sol", Platform: "openai", Available: false, UnitPrice: &costly},
		{Model: "gpt-6.1-sol", Platform: "openai", Available: true, UnitPrice: &costly},
		{Model: "gpt-6.1-terra", Platform: "openai", Available: true, UnitPrice: &regular},
		{Model: "gpt-6.1-unknown-price", Platform: "openai", Available: true},
		{Model: "claude-haiku-5-5", Platform: "anthropic", Available: true, UnitPrice: &cheap},
	}}
	require.Equal(t, "gpt-6.1-terra", g.SelectedMonitorModel("probe").Model)
	g.probePriority = PublicGroupMonitorProbePriority{"openai": {"gpt-6.2-sol", "gpt-6.1-sol", "gpt-6.1-terra"}}
	require.Equal(t, "gpt-6.1-sol", g.SelectedMonitorModel("probe").Model)
	g.Models[1].Available = true
	require.Equal(t, "gpt-6.2-sol", g.SelectedMonitorModel("probe").Model)
	g.Model, g.Platform = "gpt-4o-2024-08-06", "openai"
	require.Equal(t, g.Model, g.SelectedMonitorModel("probe").Model)
	g.QuizModel, g.QuizPlatform, g.QuizMinutes = "claude-haiku-5-5", "anthropic", 60
	require.Equal(t, g.QuizModel, g.SelectedMonitorModel("quiz").Model)
}

func TestPublicGroupMonitorDefaultsCompareClaudeTiersAndIgnoreSnapshotDates(t *testing.T) {
	cheap, costly := 1.0, 5.0
	g := PublicGroupMonitorGroup{Models: []PublicGroupMonitorModel{
		{Model: "claude-haiku-4-5-20250901", Platform: "anthropic", Available: true, UnitPrice: &cheap},
		{Model: "claude-opus-5-5-20261201", Platform: "anthropic", Available: true, UnitPrice: &costly},
		{Model: "claude-haiku-5-5", Platform: "anthropic", Available: true, UnitPrice: &cheap},
	}}
	require.Equal(t, "claude-haiku-5-5", g.SelectedMonitorModel("probe").Model)
	g.Models[2].UnitPrice = nil
	require.Equal(t, "claude-opus-5-5-20261201", g.SelectedMonitorModel("probe").Model)
	g.Models[1].UnitPrice = nil
	require.Empty(t, g.SelectedMonitorModel("probe").Model, "新版无已知价格不应偷偷发旧型号探针")
}
