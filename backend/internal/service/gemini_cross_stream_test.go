//go:build unit

package service

import (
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

func TestCrossModelChatTruncation(t *testing.T) {
	for _, path := range []string{"/v1/messages", "/v1/responses"} {
		for _, tail := range []string{"", "data: [DONE]\n\n"} {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			account := rawChatCompletionsTestAccount()
			key := &APIKey{routeAccountIDs: map[int64]struct{}{account.ID: {}}}
			c.Request = httptest.NewRequest("POST", path, nil).WithContext(key.WithRouteScheduling(t.Context()))
			body := `data: {"id":"chatcmpl_partial","choices":[{"index":0,"delta":{"content":"partial"}}]}` + "\n\n" + `data: {"choices":[],"usage":{"prompt_tokens":4,"completion_tokens":1,"total_tokens":5}}` + "\n\n" + tail
			resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(body))}
			s := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig()}
			var result *OpenAIForwardResult
			var err error
			if path == "/v1/messages" {
				result, err = s.streamChatCompletionsAsAnthropic(c, resp, account, "a", "a", "a", nil, nil, time.Now())
			} else {
				result, err = s.streamChatCompletionsAsResponses(c, resp, account, "a", nil, nil, false, nil, "a", "a", nil, nil, time.Now())
			}
			require.ErrorIs(t, err, io.ErrUnexpectedEOF)
			require.NotNil(t, result)
			require.Equal(t, 1, result.Usage.OutputTokens)
			require.Contains(t, w.Body.String(), "partial")
			require.NotContains(t, w.Body.String(), "response.completed")
			require.NotContains(t, w.Body.String(), "message_stop")
		}
	}
}

func TestGeminiCrossStreamPartialUsage(t *testing.T) {
	for _, tc := range []struct {
		name, candidate, counters string
		cross, bill               bool
	}{
		{"delivered", `{"content":{"parts":[{"text":"partial"}]}}`, `,"usageMetadata":{"promptTokenCount":12,"candidatesTokenCount":2,"totalTokenCount":14}`, true, true},
		{"unmetered", `{"content":{"parts":[{"text":"partial"}]}}`, ``, true, false},
		{"no_content", `{}`, `,"usageMetadata":{"promptTokenCount":12}`, true, false},
		{"legacy", `{"content":{"parts":[{"text":"partial"}]}}`, `,"usageMetadata":{"promptTokenCount":12,"candidatesTokenCount":2}`, false, false},
	} {
		for _, protocol := range []string{"messages", "responses", "chat/completions"} {
			for _, end := range []error{io.EOF, io.ErrUnexpectedEOF, errAnthropicNativeStreamIdle, nil} {
				name := "error_event"
				if end != nil {
					name = end.Error()
				}
				t.Run(tc.name+"/"+protocol+"/"+name, func(t *testing.T) {
					w := httptest.NewRecorder()
					c, _ := gin.CreateTestContext(w)
					ctx := t.Context()
					if tc.cross {
						ctx = (&APIKey{routeAccountIDs: map[int64]struct{}{1: {}}}).WithRouteScheduling(ctx)
					}
					c.Request = httptest.NewRequest(http.MethodPost, "/v1/"+protocol, nil).WithContext(ctx)
					data := `data: {"candidates":[` + tc.candidate + `]` + tc.counters + `}` + "\n\n"
					readErr := end
					if readErr == nil {
						data += `data: {"error":{"code":503,"status":"UNAVAILABLE","message":"temporary failure"}}` + "\n\n"
						readErr = io.EOF
					}
					stub := &geminiCompatHTTPUpstreamStub{response: &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: &geminiStreamErrorReader{data: []byte(data), err: readErr}}}
					s := &GeminiMessagesCompatService{httpUpstream: stub, cfg: &config.Config{}}
					a := &Account{ID: 1, Platform: PlatformGemini, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "fixture"}}
					body := []byte(`{"model":"gemini-2.5-flash","stream":true,"max_tokens":32,"messages":[{"role":"user","content":"hello"}]}`)
					forward := s.Forward
					switch protocol {
					case "responses":
						body = []byte(`{"model":"gemini-2.5-flash","input":"hello","stream":true,"store":false}`)
						forward = s.ForwardAsResponses
					case "chat/completions":
						forward = s.ForwardAsChatCompletions
					}
					result, err := forward(ctx, c, a, body)
					require.Error(t, err)
					if !tc.bill {
						require.Nil(t, result)
						return
					}
					require.Contains(t, w.Body.String(), "partial")
					require.NotNil(t, result)
					require.Equal(t, 12, result.Usage.InputTokens)
					require.Equal(t, 2, result.Usage.OutputTokens)
					require.Zero(t, result.ImageCount)
					require.False(t, result.ClientDisconnect)
				})
			}
		}
	}
}

func TestGeminiCrossStreamTruncation(t *testing.T) {
	for name, frame := range map[string]string{
		"text_eof":   `{"content":{"parts":[{"text":"partial"}]}}`,
		"tool_limit": `{"content":{"parts":[{"functionCall":{"name":"read_file","args":{}}}]},"finishReason":"MAX_TOKENS"}`,
	} {
		for _, protocol := range []string{"messages", "responses", "chat"} {
			t.Run(name+"/"+protocol, func(t *testing.T) {
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest("POST", "/v1/"+protocol, nil)
				resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(`data: {"candidates":[` + frame + `]}` + "\n\n"))}
				s := &GeminiMessagesCompatService{}
				var err error
				switch protocol {
				case "messages":
					_, err = s.handleStreamingResponse(c, resp, time.Now(), "gemini-test")
				case "chat":
					_, err = s.handleChatCompletionsStreamingResponseFromGemini(c, resp, time.Now(), "gemini-test", false, true)
				default:
					_, err = s.handleOpenAIStreamingResponseFromGemini(t.Context(), c, resp, time.Now(), "gemini-test", false, geminiOpenAIForwardOptions{protocol: geminiOpenAIProtocolResponses})
				}
				require.Error(t, err)
				for _, end := range []string{"response.completed", "message_stop", `"finish_reason":"tool_calls"`, `"finish_reason":"stop"`} {
					require.NotContains(t, rec.Body.String(), end)
				}
			})
		}
	}
}
