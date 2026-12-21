package service

import (
	"context"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestHTTPContinuationReplayBoundaries(t *testing.T) {
	const original = `{"store":false,"previous_response_id":"resp_old","input":[{"role":"user","content":[{"type":"input_text","text":"task"}]},{"type":"function_call","call_id":"one","name":"read","arguments":"{}"},{"type":"function_call_output","call_id":"one","output":"result"}]}`
	failure := []byte(`{"error":{"code":"previous_response_not_found"}}`)
	account := &Account{ID: 2, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
	for _, tc := range []struct{ name, from, to string }{
		{"stored", `"store":false`, `"store":true`},
		{"conversation", `"store":false`, `"store":false,"conversation":"conv_old"`},
		{"reference", `"role":"user"`, `"type":"item_reference","id":"old"},{"role":"user"`},
		{"file", `"type":"input_text"`, `"type":"input_file","file_id":"file_old"`},
		{"missing_user", `"task"`, `" "`},
		{"numeric_id", `"one"`, `42`},
		{"no_arguments", `,"arguments":"{}"`, ``},
		{"duplicate", `"store":false`, `"store":false,"store":true`},
		{"orphan_call", `"type":"function_call_output"`, `"type":"custom_tool_call","call_id":"two","name":"x","input":"y"},{"type":"function_call_output"`},
		{"duplicate_output", `"output":"result"`, `"output":"result"},{"type":"function_call_output","call_id":"one","output":"another"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := newTurnStateTestContext(t, 7, "")
			BeginOpenAIHTTPAccountAttempt(c, 1)
			BeginOpenAIHTTPAccountAttempt(c, 2)
			body := []byte(strings.ReplaceAll(original, tc.from, tc.to))
			require.True(t, gjson.ValidBytes(body))
			_, ok := recoverOpenAIHTTPContinuation(c, account, 400, body, failure, openAIResponsesRejectedFieldRetryStateForRequest(c, body))
			require.False(t, ok)
		})
	}
	retry := func(c *gin.Context) bool {
		body := []byte(original)
		_, ok := recoverOpenAIHTTPContinuation(c, account, 404, body, failure, openAIResponsesRejectedFieldRetryStateForRequest(c, body))
		return ok
	}
	c, _ := newTurnStateTestContext(t, 7, "")
	BeginOpenAIHTTPAccountAttempt(c, 2)
	require.False(t, retry(c))
	for _, mode := range []string{"cancel", "committed", "compact", "once"} {
		c, _ := newTurnStateTestContext(t, 7, "")
		BeginOpenAIHTTPAccountAttempt(c, 1)
		BeginOpenAIHTTPAccountAttempt(c, 2)
		switch mode {
		case "cancel":
			ctx, cancel := context.WithCancel(c.Request.Context())
			c.Request = c.Request.WithContext(ctx)
			cancel()
		case "committed":
			MarkResponseCommitted(c)
		case "compact":
			MarkOpenAINativeCompactionV2(c)
		case "once":
			require.True(t, retry(c))
		}
		require.False(t, retry(c), mode)
	}
}
