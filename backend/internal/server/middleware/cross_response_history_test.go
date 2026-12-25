package middleware

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const (
	crossFirst   = `{"model":"a","input":"hello","instructions":"old","metadata":{"private":"old"}}`
	crossNext    = `{"model":"b","previous_response_id":"resp_one","input":"next","instructions":"new","temperature":0.3,"metadata":{"n":9007199254740993}}`
	crossMessage = `{"type":"message","role":"assistant","id":"msg_private","status":"completed","content":[{"type":"output_text","text":"answer","annotations":[]}]}`
	crossResult  = `{"object":"response","id":"resp_one","status":"completed","output":[` + crossMessage + `]}`
)

func crossTestContext(t *testing.T) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	r := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(r)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/responses", nil)
	return c, r
}

func crossTestRequest(t *testing.T, h *crossHistoryStore, key *service.APIKey, body string) (*gin.Context, string) {
	t.Helper()
	c, _ := crossTestContext(t)
	return c, string(h.prepare(c, key, []byte(body)))
}

func TestCrossResponseHistoryRoundTrip(t *testing.T) {
	h := newCrossHistoryStore()
	k := &service.APIKey{UserID: 1, ID: 2}
	c, r := crossTestContext(t)
	base := c.Writer
	require.Equal(t, crossFirst, string(h.prepare(c, k, []byte(crossFirst))))
	require.Same(t, base, c.Writer.(interface{ Unwrap() http.ResponseWriter }).Unwrap())
	c.Header("Content-Type", "application/json; charset=utf-8")
	_, err := c.Writer.Write([]byte(crossResult[:35]))
	require.NoError(t, err)
	_, miss := crossTestRequest(t, h, k, crossNext)
	require.Equal(t, crossNext, miss)
	_, err = c.Writer.WriteString(crossResult[35:])
	require.NoError(t, err)
	require.Equal(t, crossResult, r.Body.String())
	for _, wrong := range []*service.APIKey{nil, {}, {ID: 2}, {UserID: 1}, {ID: 2, UserID: 3}, {ID: 3, UserID: 1}, {ID: 2, UserID: 1, User: &service.User{ID: 9}}} {
		_, got := crossTestRequest(t, h, wrong, crossNext)
		require.Equal(t, crossNext, got)
	}
	c, got := crossTestRequest(t, h, k, crossNext)
	require.JSONEq(t, `{"model":"b","instructions":"new","temperature":0.3,"metadata":{"n":9007199254740993},"input":[{"type":"message","role":"user","content":"hello"},{"type":"message","role":"assistant","content":"answer"},{"type":"message","role":"user","content":"next"}]}`, got)
	require.Contains(t, got, "9007199254740993")
	require.Equal(t, int64(len(got)), c.Request.ContentLength)
	c.Header("Content-Type", "application/json")
	_, err = c.Writer.WriteString(strings.NewReplacer("resp_one", "resp_two", "answer", "second").Replace(crossResult))
	require.NoError(t, err)
	_, third := crossTestRequest(t, h, k, `{"model":"c","previous_response_id":"resp_two","input":[{"role":"user","content":"end"}]}`)
	for _, text := range []string{"hello", "answer", "next", "second", "end"} {
		require.Equal(t, 1, strings.Count(third, text))
	}
	require.NotContains(t, third, "instructions")
}

func TestCrossResponseHistorySSETools(t *testing.T) {
	h := newCrossHistoryStore()
	k := &service.APIKey{UserID: 1, ID: 2}
	c, r := crossTestContext(t)
	h.prepare(c, k, []byte(`{"model":"a","stream":true,"input":[{"role":"user","content":[{"type":"input_text","text":"hello"}]}]}`))
	c.Header("Content-Type", "text/event-stream; charset=utf-8")
	const call = `{"type":"function_call","id":"fc_private","name":"read","arguments":"{}","call_id":"call_x"}`
	const result = `{"type":"function_call_output","call_id":"call_x","output":"value"}`
	stream := ": keepalive\r\n\r\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_one\"}}\r\n\r\n" +
		`data: {"type":"response.output_item.done","item":` + call + "}\n\n" +
		"event: response.completed\r\ndata: {\"type\":\"response.completed\",\r\ndata: " + `"response":{"id":"resp_one","status":"completed","output":[` + call + `]}}` + "\r\n\r\ndata: [DONE]\n\n"
	for i := range len(stream) {
		_, err := c.Writer.WriteString(stream[i : i+1])
		require.NoError(t, err)
	}
	c.Writer.Flush()
	require.True(t, r.Flushed)
	require.Equal(t, stream, r.Body.String())
	for _, input := range []string{result, call + "," + result, `{"role":"user","content":"hello"},` + call + "," + result} {
		_, got := crossTestRequest(t, h, k, `{"model":"b","previous_response_id":"resp_one","tools":[],"input":[`+input+`]}`)
		require.JSONEq(t, `{"model":"b","tools":[],"input":[{"type":"message","role":"user","content":"hello"},{"type":"function_call","name":"read","arguments":"{}","call_id":"call_x"},`+result+`]}`, got)
		require.True(t, service.ValidateFunctionCallOutputContextBytes([]byte(got)).HasToolCallContext)
	}
	for _, input := range []string{result + "," + result, strings.ReplaceAll(result, "call_x", "other"), `{"role":"user","content":"no result"}`, strings.ReplaceAll(call, "read", "write") + "," + result} {
		body := `{"model":"b","previous_response_id":"resp_one","input":[` + input + `]}`
		_, got := crossTestRequest(t, h, k, body)
		require.Equal(t, body, got)
	}
}

func TestCrossResponseHistoryCancellation(t *testing.T) {
	h := newCrossHistoryStore()
	k := &service.APIKey{UserID: 1, ID: 2}
	c, _ := crossTestContext(t)
	ctx, cancel := context.WithCancel(t.Context())
	c.Request = c.Request.WithContext(ctx)
	h.prepare(c, k, []byte(crossFirst))
	cancel()
	c.Header("Content-Type", "application/json")
	_, _ = c.Writer.WriteString(crossResult)
	_, got := crossTestRequest(t, h, k, crossNext)
	require.Equal(t, crossNext, got)
}

func TestCrossResponseHistoryUnsafeRequest(t *testing.T) {
	h := newCrossHistoryStore()
	k := &service.APIKey{UserID: 1, ID: 2}
	c, _ := crossTestRequest(t, h, k, crossFirst)
	c.Header("Content-Type", "application/json")
	_, _ = c.Writer.WriteString(crossResult)
	for _, body := range []string{
		strings.Replace(crossNext, "resp_one", "resp_unknown", 1),
		strings.Replace(crossNext, "resp_one", " resp_one", 1),
		strings.Replace(crossNext, "resp_one", "msg_one", 1),
		`{"input":"a","previous_response_id":"resp_one","previous_response_\u0069d":"resp_two"}`,
		`{"input":"a","previous_response_id":"resp_one","conversation":"conv_x"}`,
		`{"input":"a","previous_response_id":"resp_one","truncation":"auto"}`,
		`{"input":"a","previous_response_id":"resp_one","prompt":{"id":"pmpt_1"}}`,
		`{"input":"a","previous_response_id":"resp_one","store":"false"}`,
		`{"input":"a","previous_response_id":"resp_one","Store":false}`,
		`{"input":[{"type":"item_reference","id":"msg_1"}],"previous_response_id":"resp_one"}`,
		`{"input":[{"role":"user","content":[{"type":"input_file","file_id":"file_x"}]}],"previous_response_id":"resp_one"}`,
		`{"input":[{"type":"function_call_output","call_id":"missing","output":"x"}],"previous_response_id":"resp_one"}`,
		`{"input":"` + strings.Repeat("x", crossHistoryMaxBytes) + `","previous_response_id":"resp_one"}`,
		`{"input":"` + strings.Repeat("x", crossHistoryMaxBytes-70) + `","previous_response_id":"resp_one"}`,
		`{"input":[` + strings.Repeat(`{"role":"user","content":"x"},`, crossHistoryMaxItems) + `{"role":"user","content":"y"}]}`,
		`{"input":"a","store":false}`, `{"input":"a","store":false,"store":true}`, `{"input":null}`, `{"input":[`,
	} {
		c, _ := crossTestContext(t)
		base := c.Writer
		require.Equal(t, body, string(h.prepare(c, k, []byte(body))))
		require.Same(t, base, c.Writer)
		require.Empty(t, h.active)
	}
	for _, route := range []struct{ method, path string }{{"GET", "/v1/responses"}, {"POST", "/v1/responses/compact"}, {"POST", "/v1/messages"}} {
		c, _ := crossTestContext(t)
		c.Request = httptest.NewRequest(route.method, route.path, nil)
		base := c.Writer
		require.Equal(t, crossNext, string(prepareCrossResponseHistory(c, k, []byte(crossNext))))
		require.Same(t, base, c.Writer)
	}
	c, got := crossTestRequest(t, h, k, `{"input":"again","previous_response_id":"resp_one","store":false}`)
	require.Contains(t, got, "answer")
	require.Contains(t, got, `"store":false`)
	_, _ = c.Writer.WriteString(strings.Replace(crossResult, "resp_one", "resp_nostore", 1))
	require.Nil(t, h.load(crossHistoryKey{1, 2, "resp_nostore"}))
	require.Empty(t, h.active)
}

func TestCrossResponseHistoryUnsafeResponse(t *testing.T) {
	k := &service.APIKey{UserID: 1, ID: 2}
	const event = `data: {"type":"response.completed","response":` + crossResult + "}\n\n"
	for _, tc := range []struct {
		name, body string
		status     int
		stream     bool
	}{
		{"status", crossResult, 503, false}, {"partial", crossResult, 206, false},
		{"failed", strings.ReplaceAll(crossResult, "completed", "failed"), 200, false},
		{"missing status", strings.Replace(crossResult, `"status":"completed",`, "", 1), 200, false},
		{"store false", `{"store":false,` + crossResult[1:], 200, false},
		{"error", `{"error":{"code":"test"},` + crossResult[1:], 200, false},
		{"bad id", strings.Replace(crossResult, "resp_one", "msg_one", 1), 200, false},
		{"duplicate id", `{"id":"resp_two",` + crossResult[1:], 200, false},
		{"incomplete", strings.Replace(crossResult, "completed", "incomplete", 1), 200, false},
		{"bad role", strings.Replace(crossResult, "assistant", "system", 1), 200, false},
		{"reasoning", strings.Replace(crossResult, crossMessage, `{"type":"reasoning","encrypted_content":"x"},`+crossMessage, 1), 200, false},
		{"opaque tool", strings.Replace(crossResult, crossMessage, `{"type":"web_search_call"}`, 1), 200, false},
		{"huge", strings.Repeat(" ", crossHistoryMaxBytes) + crossResult, 200, false},
		{"empty", strings.Replace(crossResult, crossMessage, "", 1), 200, false},
		{"not json", crossResult + `{}`, 200, false},
		{"delta only", `data: {"type":"response.output_text.delta","delta":"hello"}` + "\n\ndata: [DONE]\n\n", 200, true},
		{"no boundary", strings.TrimSpace(event), 200, true},
		{"failed then completed", `data: {"type":"response.failed"}` + "\n\n" + event, 200, true},
		{"event mismatch", "event: error\n" + event, 200, true},
		{"id mismatch", `data: {"type":"response.created","response":{"id":"resp_two"}}` + "\n\n" + event, 200, true},
		{"lost tool", `data: {"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","name":"read","arguments":"{}","call_id":"call_x"}}` + "\n\n" + event, 200, true},
		{"lost item", `data: {"type":"response.output_item.added","output_index":1,"item":{"type":"function_call"}}` + "\n\n" + event, 200, true},
		{"untrusted event", `data: {"type":"response.completed","store":false,"response":` + crossResult + "}\n\n", 200, true},
		{"failed terminal", strings.ReplaceAll(event, "completed", "incomplete"), 200, true},
		{"truncated", crossResult[:len(crossResult)-1], 200, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newCrossHistoryStore()
			c, r := crossTestContext(t)
			h.prepare(c, k, []byte(crossFirst))
			c.Header("Content-Type", "application/json")
			if tc.stream {
				c.Header("Content-Type", "text/event-stream")
			}
			c.Status(tc.status)
			_, err := c.Writer.Write([]byte(tc.body))
			require.NoError(t, err)
			require.Equal(t, tc.body, r.Body.String())
			require.Empty(t, h.entries)
		})
	}
}

func TestCrossResponseHistoryParallelTools(t *testing.T) {
	h := newCrossHistoryStore()
	k := &service.APIKey{UserID: 1, ID: 2}
	c, _ := crossTestRequest(t, h, k, crossFirst)
	c.Header("Content-Type", "application/json")
	const call = `{"type":"function_call","name":"read","call_id":"call_a","arguments":"{}"}`
	const result = `{"type":"function_call_output","call_id":"call_a","output":""}`
	_, _ = c.Writer.WriteString(strings.Replace(crossResult, crossMessage, call+","+strings.Replace(call, "call_a", "call_b", 1), 1))
	const start = `{"model":"b","previous_response_id":"resp_one","input":[`
	_, got := crossTestRequest(t, h, k, start+result+`]}`)
	require.Equal(t, start+result+`]}`, got)
	c, got = crossTestRequest(t, h, k, start+strings.Replace(result, "call_a", "call_b", 1)+","+result+`]}`)
	require.NotContains(t, got, "previous_response_id")
	require.Equal(t, 2, strings.Count(got, `"output":""`))
	c.Header("Content-Type", "application/json")
	_, _ = c.Writer.WriteString(strings.Replace(crossResult, "resp_one", "resp_two", 1))
	_, got = crossTestRequest(t, h, k, strings.Replace(crossNext, "resp_one", "resp_two", 1))
	require.Equal(t, 2, strings.Count(got, "call_a"))
	require.Equal(t, 2, strings.Count(got, "call_b"))
	require.Equal(t, 1, strings.Count(got, "answer"))
}

func TestCrossResponseHistoryPlaceholder(t *testing.T) {
	h := newCrossHistoryStore()
	k := &service.APIKey{UserID: 1, ID: 2}
	c, _ := crossTestRequest(t, h, k, crossFirst)
	c.Header("Content-Type", "text/event-stream")
	placeholder := strings.NewReplacer("answer", " ", "msg_private", "msg_wait").Replace(crossMessage)
	terminal := strings.Replace(crossResult, crossMessage, placeholder+","+crossMessage, 1)
	_, _ = c.Writer.WriteString(`data: {"type":"response.output_item.done","output_index":0,"item":` + placeholder + "}\n\n" + `data: {"type":"response.completed","response":` + terminal + "}\n\n")
	_, got := crossTestRequest(t, h, k, crossNext)
	require.Equal(t, 1, strings.Count(got, "answer"))
	require.Equal(t, 1, strings.Count(got, `"role":"assistant"`))
	_, got = crossTestRequest(t, h, k, `{"previous_response_id":"resp_one","input":[{"role":"user","content":"hello"},`+placeholder+`,`+crossMessage+`,{"role":"user","content":"next"}]}`)
	require.Equal(t, 1, strings.Count(got, "hello"))
	require.Equal(t, 1, strings.Count(got, `"role":"assistant"`))
}

func TestCrossResponseHistoryClaudeConverted(t *testing.T) {
	k := &service.APIKey{UserID: 1, ID: 2}
	msg := &apicompat.AnthropicResponse{ID: "msg_converted", Type: "message", Role: "assistant", Model: "claude-test",
		Content: []apicompat.AnthropicContentBlock{{Type: "text", Text: "answer"}}, StopReason: apicompat.AnthropicStopReasonPtr("end_turn")}
	next := strings.Replace(crossNext, "resp_one", msg.ID, 1)
	converted := apicompat.AnthropicToResponsesResponse(msg)
	data, err := json.Marshal(converted)
	require.NoError(t, err)
	require.Equal(t, msg.ID, converted.ID)
	var stream strings.Builder
	state := apicompat.NewAnthropicEventToResponsesState()
	for _, event := range []apicompat.AnthropicStreamEvent{
		{Type: "message_start", Message: msg},
		{Type: "content_block_start", ContentBlock: &apicompat.AnthropicContentBlock{Type: "text"}},
		{Type: "content_block_delta", Delta: &apicompat.AnthropicDelta{Type: "text_delta", Text: "answer"}},
		{Type: "content_block_stop"}, {Type: "message_stop"},
	} {
		for _, e := range apicompat.AnthropicEventToResponsesEvents(&event, state) {
			frame, err := apicompat.ResponsesEventToSSE(e)
			require.NoError(t, err)
			stream.WriteString(frame)
		}
	}
	for _, tc := range []struct {
		name, ops, actual, response string
		stream, allowed             bool
	}{
		{"gateway", "/v1/messages", "", string(data), false, true},
		{"native bridge", "", "/v1/messages", stream.String(), true, true},
		{"unknown", "", "", string(data), false, false},
		{"passthrough", "", "/v1/responses", stream.String(), true, false},
		{"conflict", "/v1/messages", "/v1/responses", string(data), false, false},
		{"wrong object", "/v1/messages", "", strings.Replace(string(data), `"object":"response"`, `"object":"message"`, 1), false, false},
		{"item collision", "/v1/messages", "", strings.Replace(string(data), converted.Output[0].ID, msg.ID, 1), false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newCrossHistoryStore()
			c, _ := crossTestRequest(t, h, k, crossFirst)
			// 路由及账号在观察器安装后才确定，客户端头不能代替出站记录。
			c.Request.Header.Set("X-Upstream-Endpoint", "/v1/messages")
			service.SetOpsUpstreamEndpoint(c, tc.ops)
			service.SetActualOpenAIUpstreamEndpoint(c, tc.actual)
			c.Header("Content-Type", "application/json")
			if tc.stream {
				c.Header("Content-Type", "text/event-stream")
			}
			_, err := c.Writer.WriteString(tc.response)
			require.NoError(t, err)
			for _, wrong := range []*service.APIKey{{UserID: 1, ID: 3}, {UserID: 3, ID: 2}} {
				_, got := crossTestRequest(t, h, wrong, next)
				require.Equal(t, next, got)
			}
			_, got := crossTestRequest(t, h, k, next)
			if !tc.allowed {
				require.Equal(t, next, got)
				require.Empty(t, h.entries)
				return
			}
			require.NotContains(t, got, "previous_response_id")
			require.NotContains(t, got, msg.ID)
			require.NotContains(t, got, converted.Output[0].ID)
			require.Equal(t, 1, strings.Count(got, "answer"))
			require.Contains(t, got, "hello")
		})
	}
}

type crossShortWriter struct{ gin.ResponseWriter }

func (w crossShortWriter) Write(p []byte) (int, error)       { return len(p) - 1, nil }
func (w crossShortWriter) WriteString(s string) (int, error) { return 0, io.ErrClosedPipe }

func TestCrossResponseHistoryWriteFailure(t *testing.T) {
	for _, short := range []bool{true, false} {
		h := newCrossHistoryStore()
		c, _ := crossTestContext(t)
		c.Writer = crossShortWriter{c.Writer}
		h.prepare(c, &service.APIKey{UserID: 1, ID: 2}, []byte(crossFirst))
		if short {
			n, err := c.Writer.Write([]byte(crossResult))
			require.NoError(t, err)
			require.Equal(t, len(crossResult)-1, n)
		} else {
			n, err := c.Writer.WriteString(crossResult)
			require.ErrorIs(t, err, io.ErrClosedPipe)
			require.Zero(t, n)
		}
		require.Empty(t, h.entries)
		require.Empty(t, h.active)
	}
}

func TestCrossResponseHistoryLimits(t *testing.T) {
	h := newCrossHistoryStore()
	k := crossHistoryKey{1, 2, "resp_old"}
	h.save(k, make([]byte, crossHistoryMaxBytes+1))
	require.Empty(t, h.entries)
	h.save(k, []byte("first"))
	h.save(k, []byte("second"))
	require.Nil(t, h.load(k))
	for i := range crossHistoryMaxEntries {
		h.save(crossHistoryKey{1, 2, "resp_" + strconv.Itoa(i)}, []byte("ok"))
	}
	require.Len(t, h.entries, crossHistoryMaxEntries)
	require.NotContains(t, h.entries, k)
	k.id = "resp_1"
	h.entries[k].expires = time.Now().Add(-time.Second)
	require.Nil(t, h.load(k))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	key := &service.APIKey{UserID: 1, ID: 2}
	for range crossHistoryMaxActive {
		c, _ := crossTestContext(t)
		c.Request = c.Request.WithContext(ctx)
		h.prepare(c, key, []byte(crossFirst))
		_, _ = c.Writer.WriteString("{")
	}
	require.Len(t, h.active, crossHistoryMaxActive)
	c, _ := crossTestContext(t)
	base := c.Writer
	h.prepare(c, key, []byte(crossFirst))
	require.Same(t, base, c.Writer)
	cancel()
	require.Eventually(t, func() bool { return len(h.active) == 0 }, time.Second, time.Millisecond)
}

func TestCrossResponseHistoryConcurrent(t *testing.T) {
	h := newCrossHistoryStore()
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			key := &service.APIKey{ID: int64(i + 1), UserID: 1}
			text := "hello-" + strconv.Itoa(i) + "!"
			c, _ := crossTestRequest(t, h, key, strings.ReplaceAll(crossFirst, "hello", text))
			c.Header("Content-Type", "application/json")
			_, _ = c.Writer.WriteString(crossResult)
			_, got := crossTestRequest(t, h, key, strings.Replace(crossNext, "{", `{"store":false,`, 1))
			if !strings.Contains(got, text) {
				t.Error("密钥对应的历史不匹配")
			}
		})
	}
	wg.Wait()
	require.Empty(t, h.active)
}
