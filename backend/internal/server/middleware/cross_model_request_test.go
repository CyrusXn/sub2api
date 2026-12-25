//go:build unit

package middleware

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type crossAccounts struct{ routeTestAccounts }

func (r crossAccounts) ListActive(context.Context) ([]service.Account, error) { return r.pool, nil }

func crossGateway(t *testing.T, active bool, policy *service.APIKeyRouting, endpoint gin.HandlerFunc) *gin.Engine {
	return crossGatewayWithSettings(t, active, policy, endpoint, nil)
}

func crossGatewayWithSettings(t *testing.T, active bool, policy *service.APIKeyRouting, endpoint gin.HandlerFunc, settings *service.SettingService) *gin.Engine {
	t.Helper()
	cfg := &config.Config{RunMode: config.RunModeStandard}
	user := &service.User{ID: 7, Role: service.RoleUser, Status: service.StatusActive, Balance: 10}
	groups := routeTestGroups{}
	accounts := crossAccounts{}
	for i, platform := range []string{service.PlatformOpenAI, service.PlatformAnthropic, service.PlatformGemini} {
		id := int64(i + 1)
		model := []string{"gpt-6.3-astra", "claude-sonnet-5-6", "gemini-4-neon"}[i]
		groups.groups = append(groups.groups, service.Group{ID: id, Platform: platform, Hydrated: true, AllowMessagesDispatch: true, Status: service.StatusActive, RateMultiplier: float64(id)})
		accounts.pool = append(accounts.pool, service.Account{ID: id, GroupIDs: []int64{id}, Platform: platform, Status: service.StatusActive, Schedulable: i != 0 || active, Concurrency: 1, Type: service.AccountTypeAPIKey, Credentials: map[string]any{"api_key": "fixture", "model_mapping": map[string]any{model: model}}})
	}
	repo := &stubApiKeyRepo{getByKey: func(context.Context, string) (*service.APIKey, error) {
		return &service.APIKey{ID: 8, User: user, UserID: user.ID, Status: service.StatusActive, Group: &groups.groups[0], GroupID: &groups.groups[0].ID, Routing: policy}, nil
	}}
	svc := service.ProvideAPIKeyService(repo, routeTestUser{user: user}, groups, routeTestSubs{}, nil, nil, cfg, nil, nil, settings)
	svc.ConfigureRouting(accounts, nil, nil, nil, nil, nil)
	r := gin.New()
	r.Use(ClientRequestID(), CrossModelRetry(r))
	for _, path := range []string{"/v1/responses", "/v1/chat/completions", "/v1/messages", "/v1beta/models/*modelAction"} {
		auth := gin.HandlerFunc(NewAPIKeyAuthMiddleware(svc, nil, cfg))
		if strings.Contains(path, "v1beta") {
			auth = APIKeyAuthWithSubscriptionGoogle(svc, nil, cfg)
		}
		r.POST(path, auth, GroupModelAllowlist(), RejectConflictingRequestFields(), endpoint)
	}
	return r
}

func crossSend(r *gin.Engine, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", "fixture")
	req.Header.Set("x-goog-api-key", "fixture")
	r.ServeHTTP(w, req)
	return w
}
func TestKeyRoutingPausedAtGateway(t *testing.T) {
	settings := service.NewSettingService(fakeSettingRepo{values: map[string]string{service.SettingKeyAPIKeyRoutingEnabled: "false"}}, nil)
	calls := 0
	endpoint := func(c *gin.Context) { calls++; c.Status(200) }
	r := crossGatewayWithSettings(t, true, &service.APIKeyRouting{Mode: "smart", Preference: "economy", CrossModelFallback: true}, endpoint, settings)
	for _, path := range []string{"/v1/responses", "/v1/messages", "/v1/chat/completions", "/v1beta/models/gemini-4-neon:generateContent"} {
		w := crossSend(r, path, `{"model":"gpt-6.3-astra"}`)
		require.Equal(t, http.StatusServiceUnavailable, w.Code)
		require.Contains(t, w.Body.String(), service.ErrKeyRoutingPaused.Message)
	}
	require.Zero(t, calls)
	legacy := crossGatewayWithSettings(t, true, nil, endpoint, settings)
	require.Equal(t, 200, crossSend(legacy, "/v1/responses", `{"model":"gpt-6.3-astra"}`).Code)
	require.Equal(t, 1, calls)
}

func TestCrossModelRetryGateway(t *testing.T) {
	for _, tc := range []struct {
		name              string
		status            int
		want              int
		partial, disabled bool
	}{
		{"no-account", 0, 2, false, false}, {"429", 429, 2, false, false}, {"503", 503, 2, false, false}, {"timeout", 504, 2, false, false}, {"auth", 401, 1, false, false}, {"bad-request", 400, 1, false, false}, {"partial", 502, 1, true, false}, {"legacy-false", 502, 1, false, true}, {"bounded", 502, 3, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var groups []int64
			policy := &service.APIKeyRouting{Mode: "smart", Preference: "economy", CrossModelFallback: !tc.disabled}
			r := crossGateway(t, true, policy, func(c *gin.Context) {
				k, _ := GetAPIKeyFromContext(c)
				groups = append(groups, *k.GroupID)
				data, e := io.ReadAll(c.Request.Body)
				require.NoError(t, e)
				require.Equal(t, []string{"gpt-6.3-astra", "claude-sonnet-5-6", "gemini-4-neon"}[len(groups)-1], gjson.GetBytes(data, "model").String())
				require.Equal(t, "hello", gjson.GetBytes(data, "input").String())
				if len(groups) == 1 || tc.name == "bounded" {
					if tc.partial {
						c.String(200, "tool-call")
						c.Writer.Flush()
					}
					var failure *service.UpstreamFailoverError
					if tc.status != 0 {
						failure = &service.UpstreamFailoverError{StatusCode: tc.status}
					}
					if RetryCrossModel(c, failure) {
						return
					}
					if !tc.partial {
						c.Status(tc.status)
					}
					return
				}
				require.Equal(t, "gpt-6.3-astra", k.RouteRequestedModel)
				require.Equal(t, "cross_model_retry", k.RouteReason)
				c.String(200, "OK")
			})
			w := crossSend(r, "/v1/responses", `{"model":"gpt-6.3-astra","input":"hello","store":false}`)
			require.Equal(t, []int64{1, 2, 3}[:tc.want], groups)
			if tc.want == 2 {
				require.Equal(t, "OK", w.Body.String())
				require.Equal(t, "claude-sonnet-5-6", w.Header().Get("X-Sub2API-Route-Model"))
			} else if tc.partial {
				require.Equal(t, "tool-call", w.Body.String())
			} else {
				require.Equal(t, tc.status, w.Code)
			}
		})
	}
}
func TestCrossModelGatewayCompatibility(t *testing.T) {
	for _, tc := range []struct {
		path, body string
		status     int
	}{
		{"/v1/responses", `{"model":"gpt-6.3-astra","input":[{"type":"function_call","name":"read","call_id":"c","arguments":"{}"},{"type":"function_call_output","call_id":"c","output":"done"}],"reasoning":{"effort":"high"},"stream":true}`, 200},
		{"/v1/chat/completions", `{"model":"gpt-6.3-astra","messages":[{"role":"assistant","tool_calls":[{"id":"c"}]},{"role":"tool","tool_call_id":"c","content":"done"}]}`, 200},
		{"/v1/messages", `{"model":"gpt-6.3-astra","messages":[{"role":"assistant","content":[{"type":"tool_use","id":"c"}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"c","content":"done"}]}]}`, 200},
		{"/v1beta/models/gpt-6.3-astra:generateContent", `{"contents":[{"parts":[{"text":"done"}]}]}`, 200},
		{"/v1/responses", `{"model":"gpt-6.3-astra","previous_response_id":"resp_unknown","input":"next"}`, 503},
		{"/v1/responses", `{"model":"gpt-6.3-astra","input":[{"type":"function_call_output","call_id":"missing","output":"done"}]}`, 503},
		{"/v1/responses", `{"model":"gpt-6.3-astra","model":"gpt-6.3-astra","input":"done"}`, 400},
		{"/v1/responses", `{"model":"gpt-6.3-astra","input":"done","max_output_tokens":2000000}`, 503},
		{"/v1/responses", `{"model":"gpt-6.3-astra","input":"done","tools":[{"type":"mcp"}]}`, 503},
	} {
		t.Run(tc.path, func(t *testing.T) {
			r := crossGateway(t, false, &service.APIKeyRouting{Mode: "manual", GroupIDs: []int64{1, 2}, CrossModelFallback: true}, func(c *gin.Context) {
				k, _ := GetAPIKeyFromContext(c)
				require.Equal(t, int64(2), *k.GroupID)
				raw, err := io.ReadAll(c.Request.Body)
				require.NoError(t, err)
				require.Contains(t, string(raw), "done")
				if strings.HasPrefix(tc.path, "/v1beta") {
					require.Equal(t, "/claude-sonnet-5-6:generateContent", c.Param("modelAction"))
				} else {
					require.JSONEq(t, strings.Replace(tc.body, "gpt-6.3-astra", "claude-sonnet-5-6", 1), string(raw))
				}
				c.Status(200)
			})
			w := crossSend(r, tc.path, tc.body)
			require.Equal(t, tc.status, w.Code)
		})
	}
}

func TestPortableModelRequestAllowsSanitizableProviderState(t *testing.T) {
	body := []byte(`{"model":"gpt-6.3-astra","input":[{"type":"reasoning","encrypted_content":"foreign-signature","summary":[]},{"type":"message","role":"assistant","content":[{"type":"thinking","thinking":"visible plan","signature":"foreign"}]}]}`)
	require.NotNil(t, portableModelRequest("/v1/responses", "gpt-6.3-astra", body))
	updated := sanitizeCrossModelRequestBody(body)
	require.NotContains(t, string(updated), "foreign-signature")
	require.NotContains(t, string(updated), `"signature":"foreign"`)
	require.Contains(t, string(updated), "visible plan")
}

func TestPortableModelRequestStillRejectsProviderResources(t *testing.T) {
	for _, raw := range []string{
		`{"model":"gpt-6.3-astra","input":[{"type":"input_file","file_id":"file_123"}]}`,
		`{"model":"gpt-6.3-astra","input":[{"type":"computer_call","id":"call_123"}]}`,
		`{"model":"gpt-6.3-astra","tools":[{"type":"mcp","server_label":"private"}]}`,
	} {
		require.Nil(t, portableModelRequest("/v1/responses", "gpt-6.3-astra", []byte(raw)), raw)
	}
}

func TestCrossClaudeCodeKeepAll(t *testing.T) {
	body := `{"model":"claude-sonnet-5-6","context_management":{"edits":[{"type":"clear_thinking_20251015","keep":"all"}]},"messages":[{"role":"user","content":"hello"}]}`
	parse := func(s string) *service.CrossModelRequirements {
		return portableModelRequest("/v1/messages", "claude-sonnet-5-6", []byte(s))
	}
	require.NotNil(t, parse(body))
	require.Nil(t, parse(strings.Replace(body, `"all"`, `1`, 1)))
	require.Nil(t, parse(strings.Replace(body, `"edits"`, `"other":true,"edits"`, 1)))
	require.Nil(t, parse(strings.Replace(body, `clear_thinking_20251015`, `compact`, 1)))
}

func TestCrossGeminiPortability(t *testing.T) {
	parse := func(body string) *service.CrossModelRequirements {
		return portableModelRequest("/v1beta/models/gemini-test:generateContent", "gemini-test", []byte(body))
	}
	r := parse(`{"generationConfig":{"thinkingConfig":{"thinkingBudget":2048}},"contents":[{"role":"model","parts":[{"functionCall":{"name":"read","id":"a"}},{"functionCall":{"name":"read","id":"b"}}]},{"role":"user","parts":[{"functionResponse":{"name":"read","id":"b","response":{}}},{"functionResponse":{"name":"read","id":"a","response":{}}}]}]}`)
	require.NotNil(t, r)
	require.True(t, r.Reasoning)
	require.NotNil(t, parse(`{"systemInstruction":{"parts":[{"text":"Keep context"}]},"contents":[{"role":"user","parts":[{"text":"read"}]},{"role":"model","parts":[{"text":"ok"},{"functionCall":{"name":"read"}}]},{"role":"user","parts":[{"functionResponse":{"id":"call_gemini_1_1","name":"read","response":{}}}]}]}`))
	for _, body := range []string{
		`{"contents":[{"parts":[{"inlineData":{"mimeType":"audio/mp3"}}]}]}`,
		`{"contents":[{"parts":[{"functionResponse":{"name":"read","response":{}}}]}]}`,
		`{"contents":[{"role":"model","parts":[{"functionCall":{"name":"read"}},{"functionCall":{"name":"read"}}]},{"role":"user","parts":[{"functionResponse":{"name":"read","response":{}}}]}]}`,
		`{"tools":[{"codeExecution":{}}]}`,
		`{"generationConfig":{"thinkingConfig":{"thinkingBudget":-2}}}`,
	} {
		require.Nil(t, parse(body))
	}
}

func TestCrossSignatureScope(t *testing.T) {
	body := []byte(`{"contents":[{"parts":[{"thoughtSignature":"drop","functionCall":{"args":{"type":"thinking","signature":"keep"}}},{"functionResponse":{"response":{"type":"reasoning","encrypted_content":"keep"}}}]}]}`)
	result := string(sanitizeCrossModelRequestBody(body))
	require.NotContains(t, result, "drop")
	require.Equal(t, 2, strings.Count(result, "keep"))
}
