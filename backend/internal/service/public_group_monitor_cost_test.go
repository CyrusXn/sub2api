package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPublicMonitorCostUsage(t *testing.T) {
	for _, tc := range []struct {
		name                            string
		frames                          []string
		input, output, cached, creation int
		complete                        bool
	}{
		{"Chat", []string{`{"usage":{"prompt_tokens":100,"completion_tokens":7,"prompt_tokens_details":{"cached_tokens":40}}}`}, 60, 7, 40, 0, true},
		{"Responses", []string{`{"type":"response.completed","response":{"usage":{"input_tokens":40,"output_tokens":4,"input_tokens_details":{"cached_tokens":10}}}}`}, 30, 4, 10, 0, true},
		{"Responses split usage", []string{`{"response":{"usage":{"input_tokens":40}}}`, `{"response":{"usage":{"input_tokens_details":{"cached_tokens":10}}}}`, `{"response":{"usage":{"output_tokens":4}}}`}, 30, 4, 10, 0, true},
		{"Claude", []string{`{"type":"message_start","message":{"usage":{"input_tokens":10,"output_tokens":1,"cache_read_input_tokens":9,"cache_creation_input_tokens":4}}}`, `{"type":"message_delta","usage":{"output_tokens":8}}`}, 10, 8, 9, 4, true},
		{"Claude early failure", []string{`{"type":"message_start","message":{"usage":{"input_tokens":10,"output_tokens":1}}}`}, 10, 1, 0, 0, false},
		{"Gemini", []string{`{"response":{"usageMetadata":{"promptTokenCount":20,"cachedContentTokenCount":10,"candidatesTokenCount":3,"thoughtsTokenCount":4}}}`}, 10, 7, 10, 0, true},
		{"no counters", []string{`{"usage":{}}`, `{"usage":null}`}, 0, 0, 0, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var capture publicMonitorCostCapture
			for index, frame := range tc.frames {
				capture.observe(frame, index == len(tc.frames)-1 && tc.name != "Claude early failure")
			}
			require.Equal(t, tc.complete, capture.complete)
			require.Equal(t, tc.input, capture.tokens.InputTokens)
			require.Equal(t, tc.output, capture.tokens.OutputTokens)
			require.Equal(t, tc.cached, capture.tokens.CacheReadTokens)
			require.Equal(t, tc.creation, capture.tokens.CacheCreationTokens)
		})
	}
}
