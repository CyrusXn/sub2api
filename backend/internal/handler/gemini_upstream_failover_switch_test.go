//go:build unit

package handler

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type geminiSwitchUpstream struct {
	service.HTTPUpstream
	mu          sync.Mutex
	accountIDs  []int64
	firstStatus int
}

// This test only needs the account state lookup and the cooldown write invoked
// before retrying a transient upstream failure.
type geminiSwitchAccountRepo struct {
	*cachedBillingAccountRepo
}

func (r *geminiSwitchAccountRepo) SetTempUnschedulable(context.Context, int64, time.Time, string) error {
	return nil
}

func (u *geminiSwitchUpstream) Do(_ *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	u.mu.Lock()
	u.accountIDs = append(u.accountIDs, accountID)
	attempt := len(u.accountIDs)
	u.mu.Unlock()

	status := http.StatusOK
	body := `{"candidates":[{"content":{"role":"model","parts":[{"text":"second account succeeded"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1,"totalTokenCount":2}}`
	if attempt == 1 {
		status = u.firstStatus
		if status == http.StatusNotFound {
			body = `{"error":{"code":404,"message":"Model gemini-4-argon-high is not found for this upstream account","status":"NOT_FOUND"}}`
		} else {
			body = `{"error":{"code":503,"message":"Upstream temporarily unavailable","status":"UNAVAILABLE"}}`
		}
	}
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}, nil
}

func (u *geminiSwitchUpstream) calls() []int64 {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]int64(nil), u.accountIDs...)
}

// 上游 404 是终态：不能为同一请求轮换其他账号。
func TestGeminiV1BetaModels_Upstream404DoesNotSwitchAccount(t *testing.T) {
	rec, calls := serveGeminiUpstreamFailure(t, http.StatusNotFound)
	require.Len(t, calls, 1, "404 后不得重试其他账号")
	require.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
}

func TestGeminiV1BetaModels_Upstream503SwitchesAccount(t *testing.T) {
	rec, calls := serveGeminiUpstreamFailure(t, http.StatusServiceUnavailable)
	require.Len(t, calls, 2)
	require.NotEqual(t, calls[0], calls[1], "第二次上游请求必须使用另一账号")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "second account succeeded")
}

func serveGeminiUpstreamFailure(t *testing.T, status int) (*httptest.ResponseRecorder, []int64) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	env := newCachedBillingEnv(t, 500, 900, 901)
	env.h.maxAccountSwitchesGemini = 3
	upstream := &geminiSwitchUpstream{firstStatus: status}
	env.h.geminiCompatService = service.NewGeminiMessagesCompatService(
		&geminiSwitchAccountRepo{cachedBillingAccountRepo: &cachedBillingAccountRepo{accounts: env.accounts}}, nil, nil, nil, nil, nil, upstream, nil, &config.Config{},
	)

	rec := env.serve(http.MethodPost,
		"/v1beta/models/gemini-4-argon-high:generateContent",
		`{"contents":[{"role":"user","parts":[{"text":"hello"}]}]}`,
		gin.Params{{Key: "modelAction", Value: "/gemini-4-argon-high:generateContent"}},
		env.h.GeminiV1BetaModels,
	)

	return rec, upstream.calls()
}
