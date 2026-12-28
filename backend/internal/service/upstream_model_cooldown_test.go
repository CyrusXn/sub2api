//go:build unit

package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestUpstreamModelCooldownIsolatedAndRequiresSuccessfulProbe(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	now := time.Now()
	first := &upstreamModelCooldown{redis: rdb, now: func() time.Time { return now }}
	second := &upstreamModelCooldown{redis: rdb, now: func() time.Time { return now }}
	ctx := context.Background()
	group := &Group{ID: 16}
	route := withUpstreamModelCooldown(context.WithValue(ctx, ctxkey.Group, group), second)
	account := Account{ID: 81, Status: StatusActive, Schedulable: true}
	evidence := upstreamModelFault{Group: 16, Account: 81, Model: "gpt-6.2-sol", UpstreamModel: "gpt-6.1-sol", Endpoint: "/v1/responses", Status: 502}
	require.NoError(t, first.trip(ctx, evidence))
	require.False(t, account.IsSchedulableForModelWithContext(route, evidence.Model))
	require.True(t, account.IsSchedulableForModelWithContext(route, evidence.UpstreamModel))
	require.True(t, account.IsSchedulableForModelWithContext(withUpstreamModelCooldown(context.WithValue(ctx, ctxkey.Group, &Group{ID: 31}), second), evidence.Model))
	healthy := Account{ID: 82, Status: StatusActive, Schedulable: true}
	require.True(t, healthy.IsSchedulableForModelWithContext(route, evidence.Model))
	now = now.Add(upstreamModelCooldownInitial + time.Second)
	require.False(t, account.IsSchedulableForModelWithContext(route, evidence.Model), "到期但未探通不能放行")
	var alerts int
	first.probe = func(_ context.Context, got upstreamModelFault) bool {
		require.Equal(t, evidence.UpstreamModel, got.UpstreamModel)
		return false
	}
	first.alert = func(context.Context, upstreamModelFault) error {
		alerts++
		if alerts == 1 {
			return errors.New("queue busy")
		}
		return nil
	}
	require.ErrorContains(t, first.probeNext(ctx), "queue busy")
	require.Equal(t, 1, alerts)
	require.False(t, account.IsSchedulableForModelWithContext(route, evidence.Model))
	now = now.Add(time.Hour)
	require.NoError(t, first.probeNext(ctx))
	require.Equal(t, 2, alerts)
	now = now.Add(time.Hour)
	require.NoError(t, first.probeNext(ctx))
	require.Equal(t, 2, alerts, "同一故障不重复告警")
	first.probe = func(context.Context, upstreamModelFault) bool { return true }
	now = now.Add(time.Hour)
	require.NoError(t, first.probeNext(ctx))
	require.True(t, account.IsSchedulableForModelWithContext(route, evidence.Model))
	account.Schedulable = false
	require.False(t, account.IsSchedulableForModelWithContext(route, evidence.Model), "探针不能解除手动停调")
}

func TestUpstreamModelCooldownUsesActualAttemptEvidence(t *testing.T) {
	const group, account = int64(16), int64(81)
	for _, tc := range []struct {
		name, payload                string
		wrongAccount, canceled, want bool
	}{
		{name: "explicit stream 503", payload: `{"error":{"status":503,"code":"server_error"}}`, want: true},
		{name: "explicit stream 504", payload: `{"error":{"status":504,"code":"server_error"}}`, want: true},
		{name: "inferred 502", payload: `{"error":{"code":"unknown_error"}}`},
		{name: "client error with 502 wrapper", payload: `{"error":{"status":502,"code":"invalid_parameter","param":"input"}}`},
		{name: "wrong account", payload: `{"error":{"status":503}}`, wrongAccount: true},
		{name: "client canceled", payload: `{"error":{"status":503}}`, canceled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mr := miniredis.RunT(t)
			rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
			t.Cleanup(func() { _ = rdb.Close() })
			store := &upstreamModelCooldown{redis: rdb, now: time.Now}
			ctx, cancel := context.WithCancel(withUpstreamModelCooldown(context.Background(), store))
			defer cancel()
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/responses", nil)
			groupID := group
			SetUpstreamModelCooldownAttempt(c, &groupID, account, "client-model")
			SetOpsUpstreamModel(c, "actual-model")
			SetActualOpenAIUpstreamEndpoint(c, "/v1/responses")
			if tc.canceled {
				cancel()
			}
			a := &Account{ID: account, Platform: PlatformOpenAI}
			if tc.wrongAccount {
				a.ID++
			}
			new(OpenAIGatewayService).recordOpenAIStreamUpstreamError(c, a, false, "", openAIStreamFailedAfterOutputKind, []byte(tc.payload), "")
			require.Equal(t, tc.want, mr.Exists(upstreamModelRouteKey(group, "client-model")))
			require.False(t, mr.Exists(upstreamModelRouteKey(group, "actual-model")))
		})
	}
}

type upstreamModelProbeRepo struct {
	AccountRepository
	account *Account
}

func (r upstreamModelProbeRepo) GetByID(context.Context, int64) (*Account, error) {
	return r.account, nil
}

func TestUpstreamModelCooldownExactProbe(t *testing.T) {
	const content = `data: {"type":"response.output_text.delta","delta":"OK"}` + "\n\n"
	const completed = `data: {"type":"response.completed","response":{"status":"completed"}}` + "\n\n"
	for _, tc := range []struct {
		name, model, endpoint, stream string
		manualPause, dispatched, pass bool
	}{
		{name: "verified", stream: content + completed, dispatched: true, pass: true},
		{name: "truncated", stream: content, dispatched: true},
		{name: "only whitespace", stream: strings.Replace(content, "OK", " ", 1) + completed, dispatched: true},
		{name: "wrong mapped model", model: "other-model", stream: content + completed},
		{name: "wrong protocol", endpoint: "/v1/chat/completions", stream: content + completed},
		{name: "manual stop", manualPause: true, stream: content + completed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &Account{ID: 81, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: !tc.manualPause, GroupIDs: []int64{16},
				Credentials: map[string]any{"api_key": "fake-test-key", "base_url": "https://relay.example", "model_mapping": map[string]any{"client-model": "actual-model", "other-model": "wrong-model"}}}
			dispatched := false
			httpStub := recoveryProbeHTTP(func(req *http.Request, _ string, id int64) (*http.Response, error) {
				require.Equal(t, a.ID, id)
				require.Equal(t, "/v1/responses", req.URL.Path)
				dispatched = true
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(tc.stream))}, nil
			})
			probe := NewAccountTestService(upstreamModelProbeRepo{account: a}, nil, nil, nil, nil, httpStub, &config.Config{}, nil)
			f := upstreamModelFault{Group: 16, Account: a.ID, Model: "client-model", UpstreamModel: "actual-model", Endpoint: "/v1/responses"}
			if tc.model != "" {
				f.UpstreamModel = tc.model
			}
			if tc.endpoint != "" {
				f.Endpoint = tc.endpoint
			}
			require.Equal(t, tc.pass, probe.probeUpstreamModel(context.Background(), f))
			require.Equal(t, tc.dispatched, dispatched)
		})
	}
}

func TestUpstreamModelCooldownOnlyAcceptsUpstreamFailure(t *testing.T) {
	for _, tc := range []struct {
		ev   OpsUpstreamErrorEvent
		want bool
	}{
		{OpsUpstreamErrorEvent{Kind: "failover", UpstreamStatusCode: 502, Scope: string(GatewayFailureScopeAccount), Stage: string(GatewayFailureStageInference)}, true},
		{OpsUpstreamErrorEvent{Kind: "http_error", UpstreamStatusCode: 503, Scope: string(GatewayFailureScopeAccount), Stage: string(GatewayFailureStageInference)}, true},
		{OpsUpstreamErrorEvent{Kind: "timeout", UpstreamStatusCode: 504, Scope: string(GatewayFailureScopeAccount), Stage: string(GatewayFailureStageInference), Reason: string(responsesFirstTextTimeout)}, true},
		{OpsUpstreamErrorEvent{Kind: "timeout", UpstreamStatusCode: 504, Scope: string(GatewayFailureScopeAccount), Stage: string(GatewayFailureStageInference), Reason: string(responsesTextIdleTimeout)}, true},
		{OpsUpstreamErrorEvent{Kind: "http_error", UpstreamStatusCode: 504, Scope: string(GatewayFailureScopeAccount), Stage: string(GatewayFailureStageInference)}, true},
		{OpsUpstreamErrorEvent{Kind: openAIStreamFailedAfterOutputKind, UpstreamStatusCode: 503, Scope: string(GatewayFailureScopeAccount), Stage: string(GatewayFailureStageInference)}, true},
		{OpsUpstreamErrorEvent{Kind: "failover", UpstreamStatusCode: 502, Scope: string(GatewayFailureScopeAccount), Stage: string(GatewayFailureStageInference), inferredStatus: true}, false},
		{OpsUpstreamErrorEvent{Kind: "failover", UpstreamStatusCode: 502, Scope: "request"}, false},
		{OpsUpstreamErrorEvent{Kind: "failover", UpstreamStatusCode: 502, Stage: "request_compatibility"}, false},
		{OpsUpstreamErrorEvent{Kind: "request_error", UpstreamStatusCode: 502, Scope: string(GatewayFailureScopeAccount), Stage: string(GatewayFailureStageInference), Message: "context canceled"}, false},
		{OpsUpstreamErrorEvent{Kind: "http_error", UpstreamStatusCode: 403, Scope: string(GatewayFailureScopeAccount), Stage: string(GatewayFailureStageInference), Message: "Insufficient account balance"}, false},
		{OpsUpstreamErrorEvent{Kind: "failover", UpstreamStatusCode: 429, Scope: string(GatewayFailureScopeAccount), Stage: string(GatewayFailureStageInference)}, false},
		{OpsUpstreamErrorEvent{Kind: "http_error", UpstreamStatusCode: 404, Scope: string(GatewayFailureScopeAccount), Stage: string(GatewayFailureStageInference)}, false},
		{OpsUpstreamErrorEvent{UpstreamStatusCode: 503, Scope: string(GatewayFailureScopeAccount), Stage: string(GatewayFailureStageInference)}, false},
	} {
		require.Equal(t, tc.want, upstreamModelFaultFromEvent(tc.ev), "%+v", tc.ev)
	}
}

func TestUpstreamModelCooldownRequiresConfirmedUpstreamInferenceFailure(t *testing.T) {
	for _, tc := range []struct {
		name string
		ev   OpsUpstreamErrorEvent
		want bool
	}{
		{name: "缺少来源范围不能推断为上游", ev: OpsUpstreamErrorEvent{Kind: "failover", UpstreamStatusCode: 502}},
		{name: "确认的上游推理故障", ev: OpsUpstreamErrorEvent{Kind: "failover", UpstreamStatusCode: 502, Scope: string(GatewayFailureScopeAccount), Stage: string(GatewayFailureStageInference)}, want: true},
		{name: "请求级403不冷却", ev: OpsUpstreamErrorEvent{Kind: "http_error", UpstreamStatusCode: 403, Scope: string(GatewayFailureScopeRequest), Stage: string(GatewayFailureStageInference)}},
		{name: "本站路由429不冷却", ev: OpsUpstreamErrorEvent{Kind: "http_error", UpstreamStatusCode: 429, Scope: string(GatewayFailureScopeRequest), Stage: string(GatewayFailureStageInference)}},
		{name: "余额不足不冷却", ev: OpsUpstreamErrorEvent{Kind: "http_error", UpstreamStatusCode: 402, Scope: string(GatewayFailureScopeRequest), Stage: string(GatewayFailureStageInference)}},
		{name: "404模型缺失不冷却", ev: OpsUpstreamErrorEvent{Kind: "failover", UpstreamStatusCode: 404, Scope: string(GatewayFailureScopeAccount), Stage: string(GatewayFailureStageInference)}},
		{name: "认证阶段5xx不冷却模型", ev: OpsUpstreamErrorEvent{Kind: "failover", UpstreamStatusCode: 502, Scope: string(GatewayFailureScopeAccount), Stage: string(GatewayFailureStageAccountAuth)}},
		{name: "推断阶段不明不冷却", ev: OpsUpstreamErrorEvent{Kind: "failover", UpstreamStatusCode: 502, Scope: string(GatewayFailureScopeAccount)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, upstreamModelFaultFromEvent(tc.ev), "%+v", tc.ev)
		})
	}
}

func TestUpstreamModelCooldownHTTP502UsesErrorSource(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       bool
	}{
		{"真实上游故障", `{"error":{"type":"server_error","message":"upstream temporarily unavailable"}}`, true},
		{"502 包装请求参数错误", `{"error":{"type":"invalid_request_error","code":"invalid_parameter","param":"input","message":"invalid input"}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mr := miniredis.RunT(t)
			rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
			t.Cleanup(func() { _ = rdb.Close() })
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequestWithContext(withUpstreamModelCooldown(context.Background(), &upstreamModelCooldown{redis: rdb, now: time.Now}), http.MethodPost, "/v1/responses", nil)
			groupID := int64(16)
			account := &Account{ID: 81, Platform: PlatformOpenAI}
			SetUpstreamModelCooldownAttempt(c, &groupID, account.ID, "client-model")
			SetOpsUpstreamModel(c, "actual-model")
			SetActualOpenAIUpstreamEndpoint(c, "/v1/responses")
			resp := &http.Response{StatusCode: http.StatusBadGateway, Header: make(http.Header)}
			_ = new(OpenAIGatewayService).handleFailoverErrorResponsePassthrough(c.Request.Context(), resp, c, account, nil, []byte(tc.body))
			require.Equal(t, tc.want, mr.Exists(upstreamModelRouteKey(groupID, "client-model")))
		})
	}
}

func TestUpstreamModelCooldownCompatHTTPFailoverUsesErrorSource(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       bool
	}{
		{"upstream gateway unavailable", `{"error":{"type":"server_error","message":"upstream temporarily unavailable"}}`, true},
		{"request-scoped overload", `{"error":{"code":"server_is_overloaded","message":"Our servers are currently overloaded"}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mr := miniredis.RunT(t)
			rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
			t.Cleanup(func() { _ = rdb.Close() })
			ctx := withUpstreamModelCooldown(context.Background(), &upstreamModelCooldown{redis: rdb, now: time.Now})
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/chat/completions", nil)
			groupID := int64(16)
			account := &Account{ID: 81, Platform: PlatformOpenAI}
			SetUpstreamModelCooldownAttempt(c, &groupID, account.ID, "client-model")
			SetOpsUpstreamModel(c, "actual-model")
			SetActualOpenAIUpstreamEndpoint(c, "/v1/chat/completions")
			resp := &http.Response{StatusCode: http.StatusServiceUnavailable, Header: make(http.Header)}
			err := new(OpenAIGatewayService).failoverOpenAIUpstreamHTTPError(ctx, c, account, resp, []byte(tc.body), extractUpstreamErrorMessage([]byte(tc.body)), "actual-model")
			require.NotNil(t, err, "原有请求内切号策略不变")
			require.Equal(t, tc.want, mr.Exists(upstreamModelRouteKey(groupID, "client-model")))
		})
	}
}

func TestUpstreamModelCooldownGeminiStreamUsesConfirmedStatus(t *testing.T) {
	for _, tc := range []struct {
		name, payload string
		want          bool
	}{
		{"明确500", `{"error":{"code":500}}`, true},
		{"明确502", `{"error":{"code":502}}`, true},
		{"明确503", `{"error":{"status":"UNAVAILABLE"}}`, true},
		{"明确504", `{"error":{"status":"DEADLINE_EXCEEDED"}}`, true},
		{"未知信号", `{"error":{"message":"unknown problem"}}`, false},
		{"请求403", `{"error":{"code":403}}`, false},
		{"限流429", `{"error":{"status":"RESOURCE_EXHAUSTED"}}`, false},
		{"找不到404", `{"error":{"code":404}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, mr, a, groupID := newUpstreamModelCooldownTestAttempt(t, PlatformGemini, "/v1beta/models/actual-model:streamGenerateContent")
			ensureTextStreamTiming(c, time.Now())
			resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("data: " + tc.payload + "\n\n"))}
			_, err := new(GeminiMessagesCompatService).handleNativeStreamingResponse(c, resp, time.Now(), false, a, "test", nil)
			var failover *UpstreamFailoverError
			require.Equal(t, tc.want, errors.As(err, &failover) && failover.ShouldRetryNextAccount())
			require.Equal(t, tc.want, mr.Exists(upstreamModelRouteKey(groupID, "client-model")))
		})
	}
}

func TestUpstreamModelCooldownGeminiHTTP503OnlyPausesRoute(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	ctx := withUpstreamModelCooldown(context.Background(), &upstreamModelCooldown{redis: rdb, now: time.Now})
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1beta/models/gemini-2.5-flash:streamGenerateContent", nil)
	groupID := int64(16)
	account := geminiSameAccountRetryTestAccount()
	SetUpstreamModelCooldownAttempt(c, &groupID, account.ID, "gemini-2.5-flash")
	svc, upstream, repo := newGeminiSingleCheckService(geminiSequenceUpstreamResponse{
		status: http.StatusServiceUnavailable, body: geminiRetryTest503Body,
	})
	_, err := svc.ForwardNative(ctx, c, account, "gemini-2.5-flash", "streamGenerateContent", true, []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`))
	var switched *UpstreamFailoverError
	require.ErrorAs(t, err, &switched)
	require.Equal(t, 1, upstream.calls)
	require.True(t, upstreamModelCooling(withUpstreamModelSelection(ctx, &groupID), account.ID, "gemini-2.5-flash"))
	otherGroup := int64(17)
	require.False(t, upstreamModelCooling(withUpstreamModelSelection(ctx, &otherGroup), account.ID, "gemini-2.5-flash"))
	require.False(t, upstreamModelCooling(withUpstreamModelSelection(ctx, &groupID), account.ID, "gemini-2.5-pro"))
	require.Zero(t, repo.tempCalls)
}

func TestUpstreamModelCooldownGeminiCompatErrorsAndIdle(t *testing.T) {
	for _, protocol := range []string{"chat", "responses", "messages"} {
		t.Run(protocol, func(t *testing.T) {
			for _, tc := range []struct {
				name, payload string
				status        int
				switchAccount bool
			}{
				{"502", `{"error":{"code":502}}`, 502, true},
				{"503", `{"error":{"status":"UNAVAILABLE"}}`, 503, true},
				{"404", `{"error":{"code":404}}`, 404, false},
				{"403", `{"error":{"code":403}}`, 403, false},
				{"429", `{"error":{"status":"RESOURCE_EXHAUSTED"}}`, 429, false},
				{"未知", `{"error":{"message":"unknown problem"}}`, 502, false},
				{"空闲超时", "", 504, true},
			} {
				t.Run(tc.name, func(t *testing.T) {
					c, mr, account, groupID := newUpstreamModelCooldownTestAttempt(t, PlatformGemini, "/v1beta/models/actual-model:streamGenerateContent")
					c.Request.URL.Path = map[string]string{"chat": "/v1/chat/completions", "responses": "/v1/responses", "messages": "/v1/messages"}[protocol]
					// 验证占位前的 HTTP 切号，避免随机占位先于一秒空闲超时提交响应。
					ensureTextStreamTiming(c, time.Now()).placeholderDelay = TextStreamPlaceholderMaxDelay
					var body io.ReadCloser
					if tc.payload == "" {
						r, w := io.Pipe()
						defer r.Close()
						defer w.Close()
						stop := time.AfterFunc(2*time.Second, func() { _ = w.Close() })
						defer stop.Stop()
						body = r
					} else {
						body = io.NopCloser(strings.NewReader("data: " + tc.payload + "\n\n"))
					}
					resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: body}
					s := &GeminiMessagesCompatService{cfg: &config.Config{}}
					s.cfg.Gateway.StreamDataIntervalTimeout = 1
					var err error
					switch protocol {
					case "messages":
						_, err = s.handleStreamingResponse(c, resp, time.Now(), "client-model", account)
					case "chat":
						_, err = s.handleOpenAIStreamingResponseFromGemini(c.Request.Context(), c, resp, time.Now(), "client-model", false, geminiOpenAIForwardOptions{protocol: geminiOpenAIProtocolChatCompletions}, account)
					case "responses":
						_, err = s.handleOpenAIStreamingResponseFromGemini(c.Request.Context(), c, resp, time.Now(), "client-model", false, geminiOpenAIForwardOptions{protocol: geminiOpenAIProtocolResponses}, account)
					}
					var failover *UpstreamFailoverError
					require.Equal(t, tc.switchAccount, errors.As(err, &failover) && failover.ShouldRetryNextAccount())
					if tc.switchAccount {
						require.Equal(t, tc.status, failover.StatusCode)
						require.False(t, c.Writer.Written())
					} else {
						require.Equal(t, tc.status, c.Writer.Status())
					}
					require.Equal(t, tc.switchAccount, mr.Exists(upstreamModelRouteKey(groupID, "client-model")))
				})
			}
		})
	}
}

func TestUpstreamModelCooldownGeminiClaudeTransform(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		status      int
		keepOpen    bool
		canceled    bool
		failover    bool
	}{
		{name: "上游503", input: `{"error":{"status":"UNAVAILABLE"}}`, status: 503, failover: true},
		{name: "未知错误", input: `{"error":{"message":"unknown"}}`, status: 502},
		{name: "上游404", input: `{"error":{"code":404}}`, status: 404},
		{name: "空格后读超时", input: `{"candidates":[{"content":{"parts":[{"text":" "}]}}]}`, status: 504, keepOpen: true, failover: true},
		{name: "终态已到但连接仍开着", input: `{"candidates":[{"content":{"parts":[{"text":"OK"}]},"finishReason":"STOP"}]}`, status: 200, keepOpen: true},
		{name: "客户取消", status: 200, keepOpen: true, canceled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, mr, account, group := newUpstreamModelCooldownTestAttempt(t, PlatformGemini, "/v1beta/models/actual-model:streamGenerateContent")
			start := time.Now()
			ensureTextStreamTiming(c, start)
			if tc.canceled {
				ctx, cancel := context.WithCancel(c.Request.Context())
				c.Request = c.Request.WithContext(ctx)
				cancel()
			}
			frame := "data: " + tc.input + "\n\n"
			var body io.ReadCloser = io.NopCloser(strings.NewReader(frame))
			if tc.keepOpen {
				r, w := io.Pipe()
				defer r.Close()
				defer w.Close()
				stop := time.AfterFunc(3*time.Second, func() { _ = w.Close() })
				defer stop.Stop()
				if tc.input != "" {
					go func() { _, _ = io.WriteString(w, frame) }()
				}
				body = r
				if tc.failover {
					defer func() { _, err := io.WriteString(w, "late"); require.ErrorIs(t, err, io.ErrClosedPipe) }()
				}
			}
			cfg := &config.Config{Gateway: config.GatewayConfig{StreamDataIntervalTimeout: 1}}
			resp := &http.Response{StatusCode: 200, Body: body}
			_, err := streamGeminiSSEAsClaude(c, resp, start, "client-model", cfg, nil, antigravity.ResponseTransformOptions{}, account)
			var failover *UpstreamFailoverError
			require.Equal(t, tc.failover, errors.As(err, &failover) && failover.ShouldRetryNextAccount())
			if tc.failover {
				require.Equal(t, tc.status, failover.StatusCode)
				require.False(t, c.Writer.Written())
			} else {
				require.Equal(t, tc.status, c.Writer.Status())
				if tc.status == 200 {
					require.NoError(t, err)
				}
			}
			require.Equal(t, tc.failover, mr.Exists(upstreamModelRouteKey(group, "client-model")))
		})
	}
}

func TestUpstreamModelCooldownGeminiNativeIdle(t *testing.T) {
	c, mr, a, groupID := newUpstreamModelCooldownTestAttempt(t, PlatformGemini, "/v1beta/models/actual-model:streamGenerateContent")
	ensureTextStreamTiming(c, time.Now())
	r, w := io.Pipe()
	defer r.Close()
	defer w.Close()
	// 现有路径若没有网关计时器，由测试兜底结束，不能永久挂起。
	stop := time.AfterFunc(2*time.Second, func() { _ = w.Close() })
	defer stop.Stop()
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: r}
	s := &GeminiMessagesCompatService{cfg: &config.Config{}}
	s.cfg.Gateway.StreamDataIntervalTimeout = 1
	_, err := s.handleNativeStreamingResponse(c, resp, time.Now(), false, a, "test", nil)
	var failover *UpstreamFailoverError
	require.ErrorAs(t, err, &failover)
	require.Equal(t, http.StatusGatewayTimeout, failover.StatusCode)
	require.True(t, mr.Exists(upstreamModelRouteKey(groupID, "client-model")))
	_, writeErr := w.Write([]byte("late"))
	require.ErrorIs(t, writeErr, io.ErrClosedPipe)
}

func TestUpstreamModelCooldownClaudeIdleBeforeText(t *testing.T) {
	c, mr, a, groupID := newUpstreamModelCooldownTestAttempt(t, PlatformAnthropic, "/v1/messages")
	ensureTextStreamTiming(c, time.Now()).placeholderDelay = TextStreamPlaceholderMaxDelay
	r, w := io.Pipe()
	defer r.Close()
	defer w.Close()
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: r}
	s := newMinimalGatewayService()
	s.cfg.Gateway.StreamDataIntervalTimeout = 1
	_, err := s.handleStreamingResponse(c.Request.Context(), resp, c, a, time.Now(), "client-model", "actual-model", false)
	require.True(t, mr.Exists(upstreamModelRouteKey(groupID, "client-model")))
	var failover *UpstreamFailoverError
	require.ErrorAs(t, err, &failover)
	require.Equal(t, http.StatusGatewayTimeout, failover.StatusCode)
	require.False(t, failover.RetryableOnSameAccount)
	require.False(t, c.Writer.Written(), "没有正文时不得提前写入错误终态")
}

func newUpstreamModelCooldownTestAttempt(t *testing.T, platform, endpoint string) (*gin.Context, *miniredis.Miniredis, *Account, int64) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequestWithContext(withUpstreamModelCooldown(context.Background(), &upstreamModelCooldown{redis: rdb, now: time.Now}), http.MethodPost, endpoint, nil)
	groupID := int64(16)
	a := &Account{ID: 81, Platform: platform}
	SetUpstreamModelCooldownAttempt(c, &groupID, a.ID, "client-model")
	SetOpsUpstreamModel(c, "actual-model")
	SetOpsUpstreamEndpoint(c, endpoint)
	return c, mr, a, groupID
}
