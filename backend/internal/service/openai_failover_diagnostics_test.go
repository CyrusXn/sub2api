package service

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAIFailoverDiagnosticsFinalBody(t *testing.T) {
	c, _ := newKeepaliveForwardContext()
	input := []byte(`{"model":"old","input":"abc"}`)
	final := []byte(`{"model":"new","input":"abc"}`)
	BeginOpenAIDiagnostics(c, input, 0)
	req := httptest.NewRequest("POST", "/", bytes.NewReader(final))
	req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(final)), nil }
	recordOpenAIHTTPRequest(c, &Account{ID: 5}, req, input, "http", false)
	require.Equal(t, "new", gjson.Get(OpenAIErrorDiagnostics(c, 400, 0), "attempts.0.model").String())
	body, err := io.ReadAll(req.Body)
	require.NoError(t, err)
	require.Equal(t, final, body)
	require.Empty(t, OpenAIErrorDiagnostics(c, 200, 0))
	req.GetBody = nil
	recordOpenAIHTTPRequest(c, &Account{ID: 6}, req, input, "http", true)
	s := OpenAIErrorDiagnostics(c, 400, 0)
	require.True(t, gjson.Get(s, "attempts.1.truncated").Bool())
	require.False(t, gjson.Get(s, "attempts.1.body").Exists())
}

func TestOpenAIFailoverDiagnosticsHTTP(t *testing.T) {
	for _, pass := range []bool{false, true} {
		c, rec := newKeepaliveForwardContext()
		svc := newKeepaliveForwardService(0)
		upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 502, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"error":{"code":"server_error","param":"tools[0].parameters","message":"hidden failure"}}`))}}
		svc.httpUpstream = upstream
		a := &Account{ID: 75, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1, Credentials: map[string]any{"api_key": "hidden"}, Extra: map[string]any{"openai_passthrough": pass}}
		raw := []byte(`{"model":"gpt-5.5","stream":false,"input":"admin-only"}`)
		BeginOpenAIDiagnostics(c, raw, 0)
		_, err := svc.Forward(t.Context(), c, a, raw)
		require.Error(t, err)
		s := OpenAIErrorDiagnostics(c, 502, 0)
		require.NotContains(t, s, "hidden")
		require.NotContains(t, rec.Body.String(), "admin-only")
		require.Equal(t, pass, gjson.Get(s, "attempts.0.mode").String() == "passthrough")
		require.Equal(t, diagnosticDigest(openAIDiagnosticState(c).seed, upstream.lastBody), gjson.Get(s, "attempts.0.digest").String())
		require.Equal(t, "tools[0].parameters", gjson.Get(s, "attempts.0.error.param").String())
		require.Equal(t, int64(502), gjson.Get(s, "attempts.0.http_status").Int())
	}
}

func TestOpenAIFailoverDiagnosticsChatFallback(t *testing.T) {
	c, rec := newKeepaliveForwardContext()
	svc := newKeepaliveForwardService(0)
	svc.httpUpstream = &httpUpstreamRecorder{resp: &http.Response{StatusCode: 502, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"error":{"code":"server_error","message":"private failure"}}`))}}
	a := &Account{ID: 75, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1, Credentials: map[string]any{"api_key": "hidden"}, Extra: map[string]any{"openai_responses_supported": false}}
	raw := []byte(`{"model":"gpt-5.5","stream":false,"input":"admin-only"}`)
	BeginOpenAIDiagnostics(c, raw, 0)
	_, err := svc.Forward(t.Context(), c, a, raw)
	require.Error(t, err)
	s := OpenAIErrorDiagnostics(c, 502, 0)
	require.Equal(t, "chat_completions", gjson.Get(s, "attempts.0.transport").String())
	require.Contains(t, gjson.Get(s, "attempts.0.body.messages").Raw, "admin-only")
	require.Equal(t, "server_error", gjson.Get(s, "attempts.0.error.code").String())
	require.EqualValues(t, 502, gjson.Get(s, "attempts.0.http_status").Int())
	require.NotContains(t, s, "private failure")
	require.NotContains(t, rec.Body.String(), "admin-only")
}

func TestOpenAIFailoverDiagnosticsPrivateCandidate(t *testing.T) {
	c, _ := newKeepaliveForwardContext()
	raw := []byte(`{"model":"example","input":"hi"}`)
	BeginOpenAIDiagnostics(c, raw, 0)
	recordOpenAIAttempt(c, &Account{ID: 2}, raw, "http", false)
	c.Set(responsesTextRecoveryKey, &ResponsesTextRecovery{active: true})
	markOpenAIDiagnosticOutput(c)
	markOpenAIDiagnosticWritten(c)
	s := OpenAIErrorDiagnostics(c, 502, 0)
	require.True(t, gjson.Get(s, "attempts.0.real_output").Bool())
	require.False(t, gjson.Get(s, "attempts.0.client_output_written").Bool())
	for _, text := range []string{"log: foo@example.org", "电话 13812345678", "export MY_CONFIG=hidden"} {
		value, _ := diagnosticText(text, 512)
		require.Equal(t, "[REDACTED]", value)
	}
}

func TestOpenAIFailoverDiagnosticsStream(t *testing.T) {
	for _, pass := range []bool{false, true} {
		for _, visible := range []bool{false, true} {
			c, rec := newKeepaliveForwardContext()
			svc := newKeepaliveForwardService(0)
			a := &Account{ID: 1, Platform: PlatformOpenAI}
			body := []byte(`{"input":"admin-only-context"}`)
			BeginOpenAIDiagnostics(c, body, 0)
			recordOpenAIAttempt(c, a, body, "http", pass)
			frames := `data: {"type":"response.created","response":{"id":"resp_a"}}` + "\n\n"
			if visible {
				frames += `data: {"type":"response.output_text.delta","delta":"text"}` + "\n\n"
			}
			frames += `data: {"type":"response.failed","response":{"error":{"code":"invalid_request_error","param":"input[2].call_id","message":"private upstream text"}}}` + "\n\n"
			resp := &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(frames))}
			recordOpenAIHTTPResult(c, resp, nil)
			if pass {
				_, _ = svc.handleStreamingResponsePassthrough(c.Request.Context(), resp, c, a, time.Now(), "model", "model")
			} else {
				_, _ = svc.handleStreamingResponse(c.Request.Context(), resp, c, a, time.Now(), "model", "model")
			}
			s := OpenAIErrorDiagnostics(c, 400, 0)
			require.Equal(t, "invalid_request_error", gjson.Get(s, "attempts.0.error.code").String())
			require.Equal(t, "input[2].call_id", gjson.Get(s, "attempts.0.error.param").String())
			require.Equal(t, visible, gjson.Get(s, "attempts.0.real_output").Bool())
			require.Equal(t, visible, gjson.Get(s, "outcome.client_output_written").Bool())
			require.NotContains(t, s, "private upstream text")
			require.NotContains(t, rec.Body.String(), "admin-only-context")
		}
	}
}

func TestOpenAIFailoverDiagnostics(t *testing.T) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	c.Request.Header.Set("Authorization", "hiddenHeader")
	raw := []byte(`{"model":"example","instructions":"用中文总结","previous_response_id":"resp_hiddenRef","store":false,"tools":[{"type":"function","name":"lookup","parameters":{"type":"object","properties":{"password":{"default":"hiddenDefault"}}}}],"input":[{"role":"user","content":[{"type":"input_text","text":"查找文件"}]},{"type":"reasoning","encrypted_content":"hiddenCipher"},{"type":"function_call","call_id":"call_hiddenId","name":"lookup","arguments":"{\"password\":\"hiddenPwd\"}"},{"type":"function_call_output","call_id":"call_hiddenId","output":"curl -H 'Authorization: Bearer hiddenBearer'\nCookie: sid=hiddenCookie; other=hiddenCookie2"},{"type":"function_call_output","output":"{\"data\":{\"apiKey\":\"hiddenApi\"}}"},{"role":"assistant","content":"已找到"}],"metadata":{"auth":"hiddenMeta"}}`)
	BeginOpenAIDiagnostics(c, raw, 0)
	a := &Account{ID: 1170, Type: AccountTypeAPIKey, Platform: PlatformOpenAI}
	recordOpenAIAttempt(c, a, raw, "http", false)
	recordOpenAIHTTPResult(c, &http.Response{StatusCode: 502}, nil)
	recordOpenAIAttempt(c, a, raw, "http", false)
	b := &Account{ID: 1105, Type: AccountTypeAPIKey, Platform: PlatformOpenAI}
	normalized := []byte(`{"model":"example","input":[{"type":"function_call_output","output":"找到两个文件"}]}`)
	recordOpenAIAttempt(c, b, normalized, "http", false)
	recordOpenAIHTTPResult(c, &http.Response{StatusCode: 200}, nil)
	SetOpenAIDiagnosticDecision(c, "not_retryable", 400)
	s := OpenAIErrorDiagnostics(c, 400, 0)
	require.True(t, json.Valid([]byte(s)))
	require.NotContains(t, s, "hidden")
	for _, v := range []string{"查找文件", "用中文总结", "已找到", "lookup", "找到两个文件", "encrypted_content", "previous_response_id"} {
		require.Contains(t, s, v)
	}
	d := gjson.Parse(s)
	require.Equal(t, int64(502), d.Get("attempts.0.http_status").Int())
	require.Equal(t, "same_account_retry", d.Get("attempts.1.action").String())
	require.Equal(t, "switch_account", d.Get("attempts.2.action").String())
	require.Contains(t, d.Get("attempts.2.changed_paths").String(), "previous_response_id")
	require.Equal(t, "not_retryable", d.Get("outcome.stop_reason").String())
	require.False(t, d.Get("outcome.real_output").Bool())
	require.Equal(t, int64(400), d.Get("outcome.status").Int())
	require.Empty(t, rec.Body.String())
}

func TestOpenAIFailoverDiagnosticsErrorAllowlist(t *testing.T) {
	c, _ := newKeepaliveForwardContext()
	raw := []byte(`{"input":"admin"}`)
	BeginOpenAIDiagnostics(c, raw, 1)
	recordOpenAIAttempt(c, &Account{ID: 2}, raw, "ws", false)
	observeOpenAIDiagnosticFrame(c, "response.output_text.delta", []byte(`{"delta":" "}`))
	observeOpenAIDiagnosticFrame(c, "error", []byte(`{"code":"hidden","param":"input[0].hidden","message":"hidden"}`))
	s := OpenAIErrorDiagnostics(c, 400, 1)
	require.NotContains(t, s, "hidden")
	require.False(t, gjson.Get(s, "outcome.real_output").Bool())
	observeOpenAIDiagnosticFrame(c, "error", []byte(`{"code":"previous_response_not_found","param":"previous_response_id","message":"hidden"}`))
	observeOpenAIDiagnosticFrame(c, "response.function_call_arguments.delta", []byte(`{"delta":"{}"}`))
	s = OpenAIErrorDiagnostics(c, 400, 1)
	require.NotContains(t, s, "hidden")
	require.True(t, gjson.Get(s, "outcome.real_output").Bool())
	require.False(t, gjson.Get(s, "outcome.client_output_written").Bool())
	require.Equal(t, "previous_response_not_found", gjson.Get(s, "attempts.0.error.code").String())
	require.Equal(t, "previous_response_id", gjson.Get(s, "attempts.0.error.param").String())
}

func TestOpenAIFailoverDiagnosticsWSBridge(t *testing.T) {
	c, _ := newKeepaliveForwardContext()
	svc := newKeepaliveForwardService(0)
	upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 429, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"error":{"code":"rate_limit_exceeded","param":"model","message":"hidden upstream"}}`))}}
	svc.httpUpstream = upstream
	a := &Account{ID: 9, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Concurrency: 1}
	raw := []byte(`{"type":"response.create","model":"gpt-5","input":[{"role":"user","content":"诊断"}]}`)
	BeginOpenAIDiagnostics(c, raw, 2)
	_, err := svc.proxyOpenAIWSHTTPBridgeTurn(t.Context(), c, a, "hidden", raw, len(raw), "gpt-5", "", "", "", "", 2, nil, func([]byte) error { return nil })
	require.Error(t, err)
	s := OpenAIErrorDiagnostics(c, 429, 2)
	require.NotContains(t, s, "hidden")
	require.Equal(t, "ws_http_bridge", gjson.Get(s, "attempts.0.transport").String())
	require.Equal(t, "rate_limit_exceeded", gjson.Get(s, "attempts.0.error.code").String())
	require.Equal(t, int64(429), gjson.Get(s, "attempts.0.http_status").Int())
	require.Equal(t, diagnosticDigest(openAIDiagnosticState(c).seed, upstream.lastBody), gjson.Get(s, "attempts.0.digest").String())
}

func TestOpenAIFailoverDiagnosticsForwardWS(t *testing.T) {
	c, rec := newKeepaliveForwardContext()
	cfg := newOpenAIWSV2TestConfig()
	cfg.Gateway.OpenAIWS.MinIdlePerAccount = 0
	pool := newOpenAIWSConnPool(cfg)
	defer pool.Close()
	conn := &openAIWSCaptureConn{events: [][]byte{[]byte(`{"type":"response.failed","response":{"error":{"code":"server_error","message":"hidden error"}}}`)}}
	pool.setClientDialerForTest(&openAIWSCaptureDialer{conn: conn})
	svc := &OpenAIGatewayService{cfg: cfg, rateLimitService: NewRateLimitService(transientCooldownAccountRepo{}, nil, cfg, nil, nil), httpUpstream: &httpUpstreamRecorder{}, cache: &stubGatewayCache{}, openaiWSResolver: NewOpenAIWSProtocolResolver(cfg), toolCorrector: NewCodexToolCorrector(), openaiWSPool: pool}
	account := &Account{ID: 1302, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 1, Credentials: map[string]any{"api_key": "hidden"}, Extra: map[string]any{"responses_websockets_v2_enabled": true}}
	raw := []byte(`{"model":"gpt-5.5","stream":false,"input":"admin-only"}`)
	BeginOpenAIDiagnostics(c, raw, 0)
	_, err := svc.Forward(t.Context(), c, account, raw)
	require.Error(t, err)
	s := OpenAIErrorDiagnostics(c, 502, 0)
	require.NotContains(t, s, "hidden")
	require.Empty(t, rec.Body.String())
	require.Equal(t, "ws", gjson.Get(s, "attempts.0.transport").String())
	require.Equal(t, "response.create", gjson.Get(s, "attempts.0.body.type").String())
	require.Equal(t, "server_error", gjson.Get(s, "attempts.0.error.code").String())
}

func TestOpenAIFailoverDiagnosticsBounded(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	body := []byte(`{"instructions":"` + strings.Repeat("文", 5000) + `","input":[` + strings.Repeat(`{"role":"user","content":"hello"},`, 3000) + `{}]}`)
	BeginOpenAIDiagnostics(c, body, 1)
	for i := 1; i < 24; i++ {
		recordOpenAIAttempt(c, &Account{ID: int64(i)}, body, "ws", true)
	}
	markOpenAIDiagnosticOutput(c)
	s := OpenAIErrorDiagnostics(c, 502, 1)
	require.LessOrEqual(t, len(s), 64<<10)
	require.True(t, json.Valid([]byte(s)))
	require.True(t, gjson.Get(s, "truncated").Bool())
	require.True(t, gjson.Get(s, "outcome.real_output").Bool())
	rows := gjson.Get(s, "attempts").Array()
	require.Equal(t, int64(23), rows[len(rows)-1].Get("account_id").Int())
	BeginOpenAIDiagnostics(c, []byte(`{"input":"next turn"}`), 2)
	require.Empty(t, OpenAIErrorDiagnostics(c, 400, 1))
	require.NotContains(t, OpenAIErrorDiagnostics(c, 400, 2), "hello")
}

func TestOpenAIFailoverDiagnosticsHistoryEvidence(t *testing.T) {
	c, _ := newKeepaliveForwardContext()
	raw := `{"input":[{"role":"user","content":"task"},{"type":"function_call","call_id":"hiddenCall","arguments":"{}"},{"type":"function_call_output","call_id":"hiddenCall","output":"done"},{"type":"reasoning","encrypted_content":"hiddenBlob"},` + strings.Repeat(`{"role":"assistant","content":"history"},`, 20) + `{"role":"user","content":"last"}]}`
	BeginOpenAIDiagnostics(c, []byte(raw), 0)
	send := func(body, key, turn string) {
		req, err := http.NewRequest("POST", "https://example.invalid", strings.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Cookie", "hiddenCookie")
		req.Header.Set("X-Codex-Turn-State", turn)
		recordOpenAIHTTPRequest(c, &Account{ID: 2}, req, []byte(body), "http", false)
	}
	send(raw, "hiddenKey1", "hiddenState")
	next := strings.Replace(raw, `"hiddenCall","output"`, `"otherId","output"`, 1)
	next = strings.Replace(next, "hiddenBlob", "otherBlob", 1)
	send(next, "hiddenKey2", "")
	send(next, "hiddenKey2", "")
	doc := OpenAIErrorDiagnostics(c, 400, 0)
	for _, secret := range []string{"hidden", "otherId", "otherBlob", "Bearer", "Authorization", "Cookie"} {
		require.NotContains(t, doc, secret)
	}
	for path, want := range map[string]int64{"request.history.paired": 1, "request.roles.assistant": 20, "request.encrypted_count": 1, "attempts.1.history.unmatched_results": 1, "attempts.1.history.pending_calls": 1, "attempts.1.history.scanned": 25, "attempts.1.history_changed.0": 2, "attempts.1.history_changed.1": 3} {
		require.Equal(t, want, gjson.Get(doc, path).Int(), path)
	}
	require.True(t, gjson.Get(doc, "attempts.0.transport_state.turn_present").Bool())
	require.True(t, gjson.Get(doc, "attempts.1.transport_state.auth_changed").Bool())
	require.True(t, gjson.Get(doc, "attempts.1.transport_state.turn_changed").Bool())
	require.Equal(t, "false", gjson.Get(doc, "attempts.2.transport_state.auth_changed").Raw)
	require.False(t, gjson.Get(doc, "attempts.2.history_changed").Exists())
	require.NotEqual(t, gjson.Get(doc, "request.history.encrypted_digest").String(), gjson.Get(doc, "attempts.1.history.encrypted_digest").String())
}
