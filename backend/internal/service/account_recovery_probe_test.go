//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/stretchr/testify/require"
)

type recoveryProbeRepo struct {
	AccountRepository // 意外写入或重新取号应直接让测试失败。
	due, modelPassed  bool
	writes            int
}

func (r *recoveryProbeRepo) IsAccountErrorRecoveryDue(context.Context, int64, time.Time) (bool, error) {
	return r.due, nil
}

func (r *recoveryProbeRepo) UpdateUpstreamBillingProbeSnapshot(_ context.Context, _ *Account, s *UpstreamBillingProbeSnapshot, _ *float64, _ BillingGroupInfo) error {
	r.writes++
	r.modelPassed = s.RecoveryModelVerified
	return nil
}

type recoveryProbeHTTP func(*http.Request, string, int64) (*http.Response, error)

func (f recoveryProbeHTTP) Do(req *http.Request, proxy string, id int64, _ int) (*http.Response, error) {
	return f(req, proxy, id)
}

func (f recoveryProbeHTTP) DoWithTLS(req *http.Request, proxy string, id int64, _ int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return f(req, proxy, id)
}

func TestAccountRecoveryModelProbeGate(t *testing.T) {
	const content = "data: {\"type\":\"response.output_text.delta\",\"delta\":\"OK\"}\n\n"
	const completed = "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n"
	for _, tc := range []struct {
		name, stream   string
		httpStatus     int
		active, noDue  bool
		noFunds        bool
		timedOut       bool
		wantRequest    bool
		wantModelProof bool
	}{
		{name: "verified", stream: content + completed, wantRequest: true, wantModelProof: true},
		{name: "http error", httpStatus: 503, wantRequest: true},
		{name: "auth error without state writes", httpStatus: 401, wantRequest: true},
		{name: "rate limited without state writes", httpStatus: 429, wantRequest: true},
		{name: "failed event after text", stream: content + "data: {\"type\":\"response.failed\"}\n\n", wantRequest: true},
		{name: "error envelope in HTTP 200", stream: content + "data: {\"error\":\"failed\"}\n\n" + completed, wantRequest: true},
		{name: "truncated", stream: content, wantRequest: true},
		{name: "completed without text", stream: completed, wantRequest: true},
		{name: "placeholder only", stream: "data: {\"type\":\"response.output_text.delta\",\"delta\":\" \"}\n\n" + completed, wantRequest: true},
		{name: "timed out", timedOut: true, wantRequest: true},
		{name: "regular balance collection", active: true},
		{name: "manually paused or not due", noDue: true},
		{name: "insufficient funds", noFunds: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now().UTC()
			repo := &recoveryProbeRepo{due: !tc.noDue}
			account := &Account{ID: 42, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusError,
				Credentials: map[string]any{"api_key": "fake-test-key", "base_url": "https://relay.example", "model_mapping": map[string]any{"configured-chat": "gpt-test"}},
				Extra:       map[string]any{UpstreamBillingProbeEnabledExtraKey: true}}
			if tc.active {
				account.Status = StatusActive
				account.Schedulable = true
			}
			requests := 0
			upstream := recoveryProbeHTTP(func(req *http.Request, _ string, id int64) (*http.Response, error) {
				requests++
				require.Equal(t, account.ID, id)
				require.Equal(t, "/v1/responses", req.URL.Path)
				body, err := io.ReadAll(req.Body)
				require.NoError(t, err)
				require.Contains(t, string(body), `"model":"gpt-test"`)
				_, hasDeadline := req.Context().Deadline()
				require.True(t, hasDeadline)
				if tc.timedOut {
					return nil, context.DeadlineExceeded
				}
				status := tc.httpStatus
				if status == 0 {
					status = http.StatusOK
				}
				return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(tc.stream))}, nil
			})
			amount := 50.0
			if tc.noFunds {
				amount = 0
			}
			snapshot := &UpstreamBillingProbeSnapshot{Status: UpstreamBillingProbeStatusOK, LastAttemptAt: now,
				Balance: &UpstreamAccountBalanceSnapshot{Status: UpstreamBillingProbeStatusOK, Amount: &amount, ReceivedAt: &now}}
			probe := &UpstreamBillingProbeService{accountRepo: repo,
				accountTestService: NewAccountTestService(repo, nil, nil, nil, nil, upstream, &config.Config{}, nil)}
			require.NoError(t, probe.updateSnapshot(context.Background(), account, snapshot, nil, BillingGroupInfo{}))
			require.Equal(t, tc.wantRequest, requests == 1)
			require.Equal(t, 1, repo.writes)
			require.Equal(t, tc.wantModelProof, repo.modelPassed)
		})
	}
}

func TestAccountRecoveryModelProbeProtocolCompletion(t *testing.T) {
	const chatText = `{"choices":[{"delta":{"content":"OK"}}]}`
	const claudeText = `{"type":"content_block_delta","delta":{"type":"text_delta","text":"OK"}}`
	const geminiText = `{"candidates":[{"content":{"parts":[{"text":"OK"}]}}]}`
	for _, tc := range []struct {
		name, platform, text, terminal string
		extra                          map[string]any
		want                           bool
	}{
		{name: "chat completed", platform: PlatformOpenAI, text: chatText, terminal: "[DONE]", extra: map[string]any{"openai_responses_supported": false}, want: true},
		{name: "chat truncated", platform: PlatformOpenAI, text: chatText, extra: map[string]any{"openai_responses_supported": false}},
		{name: "anthropic completed", platform: PlatformAnthropic, text: claudeText, terminal: `{"type":"message_stop"}`, want: true},
		{name: "anthropic truncated", platform: PlatformAnthropic, text: claudeText},
		{name: "gemini completed", platform: PlatformGemini, text: geminiText, terminal: `{"candidates":[{"finishReason":"STOP"}]}`, want: true},
		{name: "gemini truncated", platform: PlatformGemini, text: geminiText},
		{name: "gemini blocked", platform: PlatformGemini, text: geminiText, terminal: `{"candidates":[{"finishReason":"SAFETY"}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := recoveryProbeHTTP(func(_ *http.Request, _ string, _ int64) (*http.Response, error) {
				stream := "data: " + tc.text + "\n\n"
				if tc.terminal != "" {
					stream += "data: " + tc.terminal + "\n\n"
				}
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(stream))}, nil
			})
			account := &Account{ID: 42, Type: AccountTypeAPIKey, Platform: tc.platform, Extra: tc.extra,
				Credentials: map[string]any{"api_key": "fake-test-key", "base_url": "https://relay.example"}}
			probe := NewAccountTestService(nil, nil, nil, nil, nil, upstream, &config.Config{}, nil)
			require.Equal(t, tc.want, probe.verifyRecoveryModel(context.Background(), account))
		})
	}
}
