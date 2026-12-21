//go:build unit

package handler

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type continuationUpstream struct {
	*astraProCapturedUpstream
	carried []bool
}

func (u *continuationUpstream) Do(req *http.Request, proxy string, id int64, concurrency int) (*http.Response, error) {
	u.carried = append(u.carried, req.Header.Get("X-Codex-Turn-State") != "")
	return u.astraProCapturedUpstream.Do(req, proxy, id, concurrency)
}

func TestCodexContinuationAfterAccountSwitch(t *testing.T) {
	const history = `[{"role":"user","content":"查文件"},{"type":"function_call","name":"lookup","call_id":"call_a","arguments":"{}"},{"type":"function_call_output","call_id":"call_a","output":"已查到"}]`
	const tools = `[{"type":"function","name":"lookup","parameters":{"type":"object"}}]`
	failure := func(status int, code string) *http.Response {
		kind := "invalid_request_error"
		if status >= 500 {
			kind = "server_error"
		}
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"error":{"type":"` + kind + `","code":"` + code + `","message":"request failed"}}`))}
	}
	for _, tc := range []struct {
		name, code, input string
		reference, retry  bool
	}{
		{"full_history", "previous_response_not_found", history, true, true},
		{"codex_stream", "previous_response_not_found", history, true, true},
		{"passthrough", "previous_response_not_found", history, true, true},
		{"partial_history", "previous_response_not_found", `[{"type":"function_call_output","call_id":"call_a","output":"已查到"}]`, true, false},
		{"unmatched_output", "previous_response_not_found", strings.Replace(history, `"call_a","output"`, `"call_b","output"`, 1), true, false},
		{"generic_invalid_prompt", "invalid_prompt", history, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			success := astra200()
			stream := tc.name == "codex_stream"
			if stream {
				success.Header.Set("Content-Type", "text/event-stream")
				success.Body = io.NopCloser(strings.NewReader(`data: {"type":"response.output_text.delta","delta":"续接成功"}

data: {"type":"response.completed","response":{"id":"resp_new","status":"completed","model":"gpt-6.1-sol","output":[],"usage":{"input_tokens":5,"output_tokens":1}}}

`))
			}
			upstream := &continuationUpstream{astraProCapturedUpstream: newAstraProCapturedUpstream(failure(502, "server_error"), failure(400, tc.code), success)}
			accounts := solToolsTestAccounts(true, true)
			if tc.name == "passthrough" {
				accounts[0].Extra["openai_passthrough"] = true
				accounts[1].Extra["openai_passthrough"] = true
			}
			accounts[1].Credentials["base_url"] = "https://second.example"
			h := newOpenAIResponsesFailoverTestHandler(t, upstream, accounts)
			h.opsService = service.NewOpsService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			ref := ""
			if tc.reference {
				ref = `"previous_response_id":"resp_old",`
				require.NoError(t, h.gatewayService.BindOpenAIHTTPResponseOwner(t.Context(), 3132, "resp_old", 100, 99))
			}
			body := `{"model":"public-alias","instructions":"保持上下文","stream":false,"store":false,` + ref + `"tools":` + tools + `,"input":` + tc.input + `}`
			if stream {
				body = strings.Replace(body, `"stream":false`, `"stream":true`, 1)
			}
			c, rec := newAstraProFailoverContext(t, body)
			c.Request.Header.Set("User-Agent", "codex_cli_rs/0.115.0")
			c.Request.Header.Set("X-Codex-Turn-State", "opaque-test-state")
			h.Responses(c)
			_, ids, bodies := upstream.snapshot()
			want := []int64{1, 2}
			if tc.retry {
				want = append(want, 2)
			}
			require.Equal(t, want, ids, "status=%d stop=%s", rec.Code, gjson.Get(service.OpenAIErrorDiagnostics(c, rec.Code, 0), "outcome.stop_reason"))
			require.True(t, upstream.carried[0])
			for i, b := range bodies {
				if i > 0 {
					require.False(t, upstream.carried[i], "切号不得继续回带来源未知的旧回合状态")
				}
				require.Equal(t, tc.reference && i < 2, gjson.GetBytes(b, "previous_response_id").Exists())
				require.JSONEq(t, tc.input, gjson.GetBytes(b, "input").Raw)
				require.JSONEq(t, tools, gjson.GetBytes(b, "tools").Raw)
				require.Equal(t, "保持上下文", gjson.GetBytes(b, "instructions").String())
			}
			require.NotContains(t, rec.Body.String(), "保持上下文")
			require.NotContains(t, rec.Body.String(), "opaque-test-state")
			if tc.retry {
				require.Equal(t, 200, rec.Code)
				if stream {
					// 终帧可能同时包含聚合文本，只有 delta 是增量输出。
					var deltas []string
					for _, line := range strings.Split(rec.Body.String(), "\n") {
						data := strings.TrimPrefix(line, "data: ")
						if gjson.Get(data, "type").String() == "response.output_text.delta" {
							deltas = append(deltas, gjson.Get(data, "delta").String())
						}
					}
					require.Equal(t, []string{"续接成功"}, deltas)
					require.NotContains(t, rec.Body.String(), "previous_response_not_found")
				}
			} else {
				require.GreaterOrEqual(t, rec.Code, 400)
			}
			if !tc.retry {
				d := service.OpenAIErrorDiagnostics(c, rec.Code, 0)
				require.Equal(t, "switch_account", gjson.Get(d, "attempts.1.action").String())
				require.Equal(t, int64(502), gjson.Get(d, "attempts.0.http_status").Int())
				require.Equal(t, tc.code, gjson.Get(d, "attempts.1.error.code").String())
				require.True(t, gjson.Get(d, "attempts.1.turn_state_isolated").Bool())
				require.False(t, gjson.Get(d, "attempts.0.turn_state_isolated").Bool())
				require.NotContains(t, d, "opaque-test-state")
			}
		})
	}
}
