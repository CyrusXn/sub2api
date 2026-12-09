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
		{Source: "probe", CheckedAt: now.Add(-3 * time.Minute), Status: MonitorStatusError},
		{Source: "traffic", CheckedAt: now.Add(-8 * time.Minute), Status: MonitorStatusOperational},
	}
	require.Equal(t, MonitorStatusError, selectPublicGroupHealth(points, now, 60).Status)
	require.Equal(t, MonitorStatusOperational, selectPublicGroupHealth(points[2:], now, 60).Status)
	require.Nil(t, selectPublicGroupHealth(points[2:], now, 5))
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
	point := probe.runPublicGroupProbe(context.Background(), account, PublicGroupMonitorPoint{Model: "claude-sonnet-4-6", Source: "probe"})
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
		point := probe.runPublicGroupProbe(context.Background(), account, PublicGroupMonitorPoint{Model: "claude-sonnet-4-6", Source: "probe"})
		require.Equal(t, "unknown", point.Status)
		require.Nil(t, point.LatencyMs)
	}
	require.Zero(t, upstream.calls)
}
