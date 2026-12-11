package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestGatewayClientErrorResponseHidesModels(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"openai", `{"error":{"type":"invalid_request_error","param":"reasoning_effort","message":"gpt-6.1-sol does not support reasoning effort \"none\"; use low, medium, high, xhigh or max"}}`, `{"error":{"type":"invalid_request_error","param":"reasoning_effort","message":"does not support reasoning effort \"none\"; use low, medium, high, xhigh or max"}}`},
		{"claude", `{"type":"error","error":{"type":"not_found_error","message":"Model \"public-alias\" is unavailable on claude-sonnet-4-5."}}`, `{"type":"error","error":{"type":"not_found_error","message":"Model is unavailable on the requested model."}}`},
		{"gemini", `{"error":{"code":400,"status":"INVALID_ARGUMENT","message":"Explicit caching is not available for model gemini-3-pro: storage pricing is not configured","details":[{"reason":"UNSUPPORTED_MODEL","metadata":{"model":"gemini-3-pro"}}]}}`, `{"error":{"code":400,"status":"INVALID_ARGUMENT","message":"Explicit caching is not available for model: storage pricing is not configured","details":[{"reason":"UNSUPPORTED_MODEL","metadata":{}}]}}`},
		{"grok", `{"error":"Model \"private-deployment\" is overloaded","code":"rate_limit_error"}`, `{"error":"Model is overloaded","code":"rate_limit_error"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := gin.New()
			r.Use(GatewayClientErrorMiddleware())
			r.Use(OpsErrorLoggerMiddleware(nil))
			r.GET("/", func(c *gin.Context) {
				c.Set(opsModelKey, "public-alias")
				c.Set(service.OpsUpstreamModelKey, "private-deployment")
				c.Header("Retry-After", "4")
				c.Header("Content-Length", "999")
				c.Data(http.StatusBadRequest, "application/json", []byte(tc.body))
				require.Equal(t, tc.body, string(c.Writer.(*opsCaptureWriter).capturedBytes()))
			})
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
			require.Equal(t, http.StatusBadRequest, w.Code)
			require.Equal(t, "4", w.Header().Get("Retry-After"))
			require.Empty(t, w.Header().Get("Content-Length"))
			require.JSONEq(t, tc.want, w.Body.String())
			t.Logf("HTTP %d\n%s", w.Code, w.Body.String())
		})
	}
}

func TestGatewayClientErrorSSEPreservesOutputAndRedactsSplitError(t *testing.T) {
	const success = "data: {\"type\":\"response.output_text.delta\",\"delta\":\"gpt-6.1-sol\"}\n\n"
	const terminal = "event: response.failed\r\nid: event-1\r\ndata: {\"type\":\"response.failed\",\r\ndata: \"response\":{\"model\":\"gpt-6.1-sol\",\"error\":{\"code\":\"model_not_found\",\"message\":\"Model gpt-6.1-sol is unavailable\"}}}\r\n\r\n"
	const googleError = "data: {\"error\":{\"code\":503,\"message\":\"Model gemini-3-pro is overloaded\"}}\n\n"
	r := gin.New()
	r.Use(GatewayClientErrorMiddleware())
	r.GET("/", func(c *gin.Context) {
		c.Header("Content-Type", "text/event-stream")
		_, _ = c.Writer.WriteString(success)
		c.Writer.Flush()
		for _, b := range []byte(terminal) {
			_, _ = c.Writer.Write([]byte{b})
			c.Writer.Flush()
		}
		_, _ = c.Writer.WriteString(googleError + "data: [DONE]\n\n")
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	require.Equal(t, http.StatusOK, w.Code)
	require.True(t, w.Flushed)
	got := w.Body.String()
	require.True(t, strings.HasPrefix(got, success))
	require.Equal(t, 1, strings.Count(got, "gpt-6.1-sol"))
	require.NotContains(t, got, "gemini-3-pro")
	require.Contains(t, got, "event: response.failed\r\nid: event-1\r\n")
	require.Contains(t, got, `"code":"model_not_found","message":"Model is unavailable"`)
	require.Contains(t, got, `"message":"Model is overloaded"`)
	require.True(t, strings.HasSuffix(got, "data: [DONE]\n\n"))
}

func TestGatewayClientErrorPreservesSuccessfulJSON(t *testing.T) {
	const payload = ` {"model":"gpt-6.1-sol","content":"The word error in generated text"} `
	r := gin.New()
	r.Use(GatewayClientErrorMiddleware())
	r.GET("/", func(c *gin.Context) { c.Data(http.StatusOK, "application/json", []byte(payload)) })
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	require.Equal(t, payload, w.Body.String())
}
