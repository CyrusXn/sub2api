//go:build unit

package service

import (
	"context"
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
	require.True(t, preferPublicMonitorModel(g.Models[0], g.Models[1]))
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
