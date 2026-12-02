//go:build unit

package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// TestOpenAIResponsesEmptyCompletedFailsOver verifies that a Responses stream
// ending with an empty response.completed (no output, no usage, no error) is
// turned into a failover error instead of a successful empty reply (issue
// #5009).
func TestOpenAIResponsesEmptyCompletedFailsOver(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upstream := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body: io.NopCloser(strings.NewReader(
			"data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_empty\",\"object\":\"response\",\"status\":\"in_progress\"}}\n\n" +
				"data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_empty\",\"object\":\"response\",\"status\":\"completed\"}}\n\n",
		)),
	}}
	svc := newOpenAIImageGenerationControlTestService(upstream)
	c, recorder := newOpenAIImageGenerationControlTestContext(true, "codex_cli_rs/0.144.1")
	account := newOpenAIImageGenerationControlTestAccount()
	account.Extra = map[string]any{"openai_passthrough": true}

	body := []byte(`{
		"model":"gpt-5.6-sol",
		"stream":true,
		"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"continue"}]}]
	}`)

	_, err := svc.Forward(context.Background(), c, account, body)
	require.Error(t, err)
	var failoverErr *UpstreamFailoverError
	require.True(t, errors.As(err, &failoverErr), "empty completed must produce UpstreamFailoverError, got: %v", err)
	require.Equal(t, http.StatusBadGateway, failoverErr.StatusCode)
	require.Empty(t, recorder.Body.String(), "no empty success stream may reach the client")
}

// TestOpenAIResponsesEmptyCompletedWithOutputSucceeds ensures streams with real
// semantic output are untouched.
func TestOpenAIResponsesEmptyCompletedWithOutputSucceeds(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upstream := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body: io.NopCloser(strings.NewReader(
			"data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_ok\",\"object\":\"response\",\"status\":\"in_progress\"}}\n\n" +
				"data: {\"type\":\"response.output_text.delta\",\"delta\":\"hello\"}\n\n" +
				"data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_ok\",\"object\":\"response\",\"status\":\"completed\",\"usage\":{\"input_tokens\":10,\"output_tokens\":5,\"total_tokens\":15}}}\n\n",
		)),
	}}
	svc := newOpenAIImageGenerationControlTestService(upstream)
	c, recorder := newOpenAIImageGenerationControlTestContext(true, "codex_cli_rs/0.144.1")
	account := newOpenAIImageGenerationControlTestAccount()
	account.Extra = map[string]any{"openai_passthrough": true}

	body := []byte(`{
		"model":"gpt-5.6-sol",
		"stream":true,
		"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"continue"}]}]
	}`)

	result, err := svc.Forward(context.Background(), c, account, body)
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Contains(t, recorder.Body.String(), "hello")
	require.NotNil(t, result.Usage)
	require.Equal(t, 10, result.Usage.InputTokens)
	require.Equal(t, 5, result.Usage.OutputTokens)
}

func TestOpenAIResponsesZeroOutputTerminalUsage(t *testing.T) {
	for _, path := range []string{"native", "passthrough", "chat"} {
		for _, tc := range []struct {
			name, status, fields string
			wantUsage            OpenAIUsage
			placeholder          bool
		}{
			{name: "input_and_cache", status: "completed", fields: `,"usage":{"input_tokens":8,"input_tokens_details":{"cached_tokens":3},"output_tokens":0}`, wantUsage: OpenAIUsage{InputTokens: 8, CacheReadInputTokens: 3}},
			{name: "cache_only", status: "completed", fields: `,"usage":{"cache_read_input_tokens":3,"output_tokens":0}`, wantUsage: OpenAIUsage{CacheReadInputTokens: 3}},
			{name: "content_filter", status: "incomplete", fields: `,"incomplete_details":{"reason":"content_filter"},"usage":{"input_tokens":8,"output_tokens":0}`, wantUsage: OpenAIUsage{InputTokens: 8}},
			{name: "content_filter_after_placeholder", status: "incomplete", fields: `,"incomplete_details":{"reason":"content_filter"},"usage":{"input_tokens":8,"output_tokens":0}`, wantUsage: OpenAIUsage{InputTokens: 8}, placeholder: true},
			{name: "no_usage", status: "completed"},
			{name: "zero_usage", status: "completed", fields: `,"usage":{"input_tokens":0,"output_tokens":0}`},
			{name: "content_filter_no_usage", status: "incomplete", fields: `,"incomplete_details":{"reason":"content_filter"}`},
		} {
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				endpoint := "/v1/responses"
				if path == "chat" {
					endpoint = "/v1/chat/completions"
				}
				c.Request = httptest.NewRequest(http.MethodPost, endpoint, nil)
				svc := &OpenAIGatewayService{cfg: &config.Config{}}
				account := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
				started := time.Now()
				ensureTextStreamTiming(c, started)
				if tc.placeholder {
					require.True(t, writeTextStreamPlaceholder(c, c.Writer))
				}
				terminal := "response." + tc.status
				resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(fmt.Sprintf(
					`data: {"type":%q,"response":{"id":"resp_usage","object":"response","status":%q,"output":[]%s}}`+"\n\n", terminal, tc.status, tc.fields)))}
				var err error
				var usage *OpenAIUsage
				var first *int
				switch path {
				case "chat":
					result, e := svc.handleChatStreamingResponse(resp, c, account, "gpt-5.2", "gpt-5.2", "gpt-5.2", started, 0)
					err = e
					if result != nil {
						usage, first = &result.Usage, result.FirstTokenMs
					}
				default:
					if path == "passthrough" {
						result, e := svc.handleStreamingResponsePassthrough(c.Request.Context(), resp, c, account, started, "gpt-5.2", "gpt-5.2")
						err = e
						if result != nil {
							usage, first = result.usage, result.firstTokenMs
						}
					} else {
						result, e := svc.handleStreamingResponse(c.Request.Context(), resp, c, account, started, "gpt-5.2", "gpt-5.2")
						err = e
						if result != nil {
							usage, first = result.usage, result.firstTokenMs
						}
					}
				}
				if tc.wantUsage == (OpenAIUsage{}) {
					require.Error(t, err)
					if tc.status == "completed" {
						var failover *UpstreamFailoverError
						require.ErrorAs(t, err, &failover)
						require.Empty(t, rec.Body.String())
					}
					return
				}
				require.NoError(t, err)
				require.Equal(t, &tc.wantUsage, usage)
				require.Nil(t, first, "终态用量不算上游真实首字")
				require.True(t, TextStreamAwaitingOutput(c), "用量和占位不能标记为真实正文")
				if tc.status == "incomplete" {
					require.True(t, GetOpsStreamErrors(c)[0].RequestScoped)
				}
				if path == "chat" {
					require.Contains(t, rec.Body.String(), "data: [DONE]")
					if tc.status == "incomplete" {
						require.Contains(t, rec.Body.String(), `"finish_reason":"content_filter"`)
					}
				} else {
					require.Contains(t, rec.Body.String(), terminal)
				}
			})
		}
	}
}

func TestOpenAIMessagesZeroOutputKeepsCacheOnlyUsage(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprint(stream), func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
			svc := &OpenAIGatewayService{cfg: &config.Config{}}
			account := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
			const model = "gpt-5.2"
			resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(
				`data: {"type":"response.created","response":{"id":"resp_cache","status":"in_progress"}}` + "\n\n" +
					`data: {"type":"response.completed","response":{"id":"resp_cache","status":"completed","output":[],"usage":{"cache_read_input_tokens":3,"output_tokens":0}}}` + "\n\n"))}
			handle := svc.handleAnthropicBufferedStreamingResponse
			if stream {
				handle = svc.handleAnthropicStreamingResponse
			}
			result, err := handle(resp, c, account, model, model, model, time.Now())
			require.NoError(t, err)
			require.Equal(t, OpenAIUsage{CacheReadInputTokens: 3}, result.Usage)
		})
	}
}

func TestOpenAIResponsesCompletedEventIsEmpty(t *testing.T) {
	cases := []struct {
		name  string
		data  string
		usage *OpenAIUsage
		want  bool
	}{
		{
			name: "bare completed",
			data: `{"type":"response.completed"}`,
			want: true,
		},
		{
			name: "completed with empty output array",
			data: `{"type":"response.completed","response":{"id":"r1","status":"completed","output":[]}}`,
			want: true,
		},
		{
			name: "completed with usage",
			data: `{"type":"response.completed","response":{"id":"r1","status":"completed","usage":{"input_tokens":1,"output_tokens":1}}}`,
			want: false,
		},
		{
			name: "completed with error",
			data: `{"type":"response.completed","response":{"id":"r1","status":"completed","error":{"code":"x"}}}`,
			want: false,
		},
		{
			name: "completed with output item",
			data: `{"type":"response.completed","response":{"id":"r1","status":"completed","output":[{"type":"message","id":"msg_1"}]}}`,
			want: false,
		},
		{
			name: "accumulated usage",
			data: `{"type":"response.completed"}`,
			usage: &OpenAIUsage{
				InputTokens:  7,
				OutputTokens: 2,
			},
			want: false,
		},
		{
			name: "invalid json",
			data: `{"type":`,
			want: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, openAIResponsesCompletedEventIsEmpty([]byte(tc.data), tc.usage))
		})
	}
}

// TestOpenAIResponsesEmptyCompletedFailsOverGrok verifies that Grok platform
// accounts — which reach the stream relay through forwardGrokResponses instead
// of the passthrough path — get the same #5009 silent-refusal failover for an
// empty response.completed (issue #7774).
func TestOpenAIResponsesEmptyCompletedFailsOverGrok(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upstream := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body: io.NopCloser(strings.NewReader(
			"data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_grok\",\"object\":\"response\",\"status\":\"in_progress\"}}\n\n" +
				"data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_grok\",\"object\":\"response\",\"status\":\"completed\",\"output\":[]}}\n\n",
		)),
	}}
	svc := newOpenAIImageGenerationControlTestService(upstream)
	c, recorder := newOpenAIImageGenerationControlTestContext(true, "codex_cli_rs/0.144.1")
	account := newOpenAIImageGenerationControlTestAccount()
	account.Platform = PlatformGrok

	body := []byte(`{
		"model":"grok-4.7",
		"stream":true,
		"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"continue"}]}]
	}`)

	_, err := svc.Forward(context.Background(), c, account, body)
	require.Error(t, err)
	var failoverErr *UpstreamFailoverError
	require.True(t, errors.As(err, &failoverErr), "empty completed must produce UpstreamFailoverError, got: %v", err)
	require.Equal(t, http.StatusBadGateway, failoverErr.StatusCode)
	require.Empty(t, recorder.Body.String(), "no empty success stream may reach the client")
}

// TestOpenAIResponsesEmptyCompletedWithOutputSucceedsGrok ensures normal Grok
// streams with real semantic output still succeed.
func TestOpenAIResponsesEmptyCompletedWithOutputSucceedsGrok(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upstream := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body: io.NopCloser(strings.NewReader(
			"data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_grok_ok\",\"object\":\"response\",\"status\":\"in_progress\"}}\n\n" +
				"data: {\"type\":\"response.output_text.delta\",\"delta\":\"hello grok\"}\n\n" +
				"data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_grok_ok\",\"object\":\"response\",\"status\":\"completed\",\"usage\":{\"input_tokens\":11,\"output_tokens\":4,\"total_tokens\":15}}}\n\n",
		)),
	}}
	svc := newOpenAIImageGenerationControlTestService(upstream)
	c, recorder := newOpenAIImageGenerationControlTestContext(true, "codex_cli_rs/0.144.1")
	account := newOpenAIImageGenerationControlTestAccount()
	account.Platform = PlatformGrok

	body := []byte(`{
		"model":"grok-4.7",
		"stream":true,
		"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"continue"}]}]
	}`)

	result, err := svc.Forward(context.Background(), c, account, body)
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Contains(t, recorder.Body.String(), "hello grok")
	require.NotNil(t, result.Usage)
	require.Equal(t, 11, result.Usage.InputTokens)
	require.Equal(t, 4, result.Usage.OutputTokens)
}
