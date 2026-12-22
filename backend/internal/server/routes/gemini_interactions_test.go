package routes

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGeminiInteractionsRoutesAreAdditive(t *testing.T) {
	r := newGatewayRoutesTestRouter()
	have := map[string][]string{}
	for _, route := range r.Routes() {
		key := route.Method + " " + route.Path
		have[key] = append(have[key], route.Handler)
	}
	for path, handler := range map[string]string{
		"POST /v1beta/interactions":                       "GeminiV1BetaInteractions",
		"GET /v1beta/interactions/:interactionID":         "GeminiInteractionsGet",
		"POST /v1beta/interactions/:interactionID/cancel": "GeminiInteractionsCancel",
		"DELETE /v1beta/interactions/:interactionID":      "GeminiInteractionsDelete",
		"POST /v1beta/models/*modelAction":                "GeminiV1BetaModels",
		"POST /v1beta/cachedContents":                     "GeminiCachedContentsCreate",
	} {
		require.Len(t, have[path], 1, path)
		require.Contains(t, have[path][0], handler, path)
	}
	for _, path := range []string{"POST /v1/chat/completions", "POST /v1/responses"} {
		require.Len(t, have[path], 1, path)
	}
}
