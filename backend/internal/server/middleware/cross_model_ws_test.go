//go:build unit

package middleware

import (
	"context"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestCrossModelSocketPreservesHTTPError(t *testing.T) {
	for _, status := range []int{400, 403, 429, 503} {
		w := &socketResponse{}
		w.WriteHeader(status)
		_, err := w.Write([]byte(`{"error":{"message":"rejected"}}`))
		require.NoError(t, err)
		require.Equal(t, status, w.status)
		require.Empty(t, w.buf)
	}
}

func TestCrossModelSocketTurns(t *testing.T) {
	policy := &service.APIKeyRouting{Mode: "smart", Preference: "economy", CrossModelFallback: true}
	type observed struct {
		id    string
		group int64
		body  string
	}
	attempts := make(chan observed, 6)
	r := crossGateway(t, true, policy, func(c *gin.Context) {
		k, _ := GetAPIKeyFromContext(c)
		raw, _ := io.ReadAll(c.Request.Body)
		id, _ := c.Request.Context().Value(ctxkey.ClientRequestID).(string)
		attempts <- observed{id, *k.GroupID, string(raw)}
		if strings.Contains(string(raw), "second") && !strings.Contains(string(raw), "call_ws") && *k.GroupID == 1 && RetryCrossModel(c, &service.UpstreamFailoverError{StatusCode: 503}) {
			return
		}
		c.Header("Content-Type", "text/event-stream")
		output := crossMessage
		if *k.GroupID == 2 {
			output = `{"type":"function_call","name":"read","call_id":"call_ws","arguments":"{}"}`
		}
		fmt.Fprintf(c.Writer, ": ping\r\n\r\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_%d\",\"status\":\"completed\",\"store\":false,\"output\":[%s]}}\r\n\r\n", *k.GroupID, output)
		c.Writer.Flush()
	})
	r.GET("/v1/responses", func(c *gin.Context) {
		conn, err := websocket.Accept(c.Writer, c.Request, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		_, first, err := conn.Read(c.Request.Context())
		if err != nil {
			return
		}
		ServeCrossModelSocket(c, conn, first, time.Second*5)
	})
	s := httptest.NewServer(r)
	defer s.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(s.URL, "http")+"/v1/responses", &websocket.DialOptions{HTTPHeader: map[string][]string{"X-Api-Key": {"fixture"}}})
	require.NoError(t, err)
	defer conn.CloseNow()
	send := func(fields string) string {
		t.Helper()
		require.NoError(t, conn.Write(ctx, websocket.MessageText, []byte(`{"type":"response.create","model":"gpt-6.3-astra","store":false,`+fields+`}`)))
		_, data, e := conn.Read(ctx)
		require.NoError(t, e)
		return gjson.GetBytes(data, "response.id").String()
	}
	require.Equal(t, "resp_1", send(`"input":"first"`))
	require.Equal(t, "resp_2", send(`"previous_response_id":"resp_1","input":"second"`))
	require.Equal(t, "resp_1", send(`"previous_response_id":"resp_2","input":[{"type":"function_call_output","call_id":"call_ws","output":"done"}]`))
	require.Len(t, attempts, 4)
	a, b, d, e := <-attempts, <-attempts, <-attempts, <-attempts
	require.Equal(t, []int64{1, 1, 2, 1}, []int64{a.group, b.group, d.group, e.group})
	require.NotEmpty(t, a.id)
	require.NotEqual(t, a.id, b.id)
	require.Equal(t, b.id, d.id)
	require.NotEqual(t, d.id, e.id)
	require.Contains(t, d.body, "first")
	require.Contains(t, d.body, "answer")
	require.NotContains(t, d.body, "previous_response_id")
	require.Equal(t, 2, strings.Count(e.body, "call_ws"))
	require.Contains(t, e.body, "done")
}
