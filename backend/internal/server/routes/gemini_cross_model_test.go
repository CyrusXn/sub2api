//go:build unit

package routes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	servermiddleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type geminiRouteGroups struct{ service.GroupRepository }
type geminiRouteSubscriptions struct {
	service.UserSubscriptionRepository
}
type geminiRouteAccounts struct{ *compositeDispatchAccountRepo }

func (geminiRouteGroups) ListActive(context.Context) ([]service.Group, error) {
	return []service.Group{{ID: 1, Platform: service.PlatformComposite, Status: service.StatusActive, RateMultiplier: 1}}, nil
}

func (geminiRouteSubscriptions) ListActiveByUserID(context.Context, int64) ([]service.UserSubscription, error) {
	return nil, nil
}

func (r geminiRouteAccounts) ListActive(context.Context) ([]service.Account, error) {
	return cloneCompositeDispatchAccounts(r.accounts), nil
}

func TestCompositeGeminiCrossModelDispatch(t *testing.T) {
	const source, target = "gemini-2.5-flash", "claude-sonnet-5-6"
	const claude, openai, gemini = service.PlatformAnthropic, service.PlatformOpenAI, service.PlatformGemini
	for _, tc := range []struct {
		name             string
		eligible, owners []string
		want             string
	}{
		{"single", []string{claude}, []string{claude}, claude},
		{"pool_filtered", []string{openai}, []string{gemini, openai}, openai},
		{"mixed_pool", []string{claude, openai}, []string{claude, openai, gemini}, service.PlatformComposite},
		{"no_intersection", []string{claude}, []string{openai}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := geminiRouteAccounts{&compositeDispatchAccountRepo{}}
			for i, p := range append([]string{gemini}, tc.eligible...) {
				model := target
				if i == 0 {
					model = source
				}
				repo.accounts = append(repo.accounts, service.Account{ID: int64(i + 1), GroupIDs: []int64{1}, Platform: p,
					Status: service.StatusActive, Schedulable: i != 0, Concurrency: 1, Type: service.AccountTypeAPIKey,
					Credentials: map[string]any{"api_key": "fixture", "model_mapping": map[string]any{model: model}}})
			}
			keys := service.NewAPIKeyService(nil, supportUsers{user: &service.User{ID: 1}}, geminiRouteGroups{}, geminiRouteSubscriptions{}, nil, nil, &config.Config{})
			keys.ConfigureRouting(repo, nil, nil, nil, nil, nil)
			key, err := keys.ResolveKeyRoute(t.Context(), &service.APIKey{UserID: 1, Routing: &service.APIKeyRouting{Mode: "manual", GroupIDs: []int64{1}, CrossModelFallback: true}}, service.KeyRouteRequest{
				Model: source, Path: "/v1beta/models/" + source + ":generateContent", Cross: &service.CrossModelRequirements{InputBytes: 100},
			})
			require.NoError(t, err)
			require.Equal(t, target, key.RouteTargetModel)
			resolver := service.NewCompositeRouteResolver(nil)
			resolver.SetModelOwnershipResolver(func(context.Context, int64, string) (service.CompositeModelOwnership, error) {
				owner := service.CompositeModelOwnership{Matched: true, RequiredClaimStrength: service.CompositeClaimExplicit}
				if len(tc.owners) == 1 {
					owner.TargetPlatform = tc.owners[0]
				} else {
					owner.CandidatePlatforms = tc.owners
				}
				return owner, nil
			})
			called := ""
			chat := func(family string) gin.HandlerFunc {
				return func(c *gin.Context) {
					called = family
					require.Equal(t, tc.want, getGroupPlatform(c))
					require.Equal(t, service.CompositeClaimExplicit, c.Request.Context().Value(ctxkey.CompositeRequiredClaimStrength))
					if tc.want == service.PlatformComposite {
						require.ElementsMatch(t, tc.eligible, service.CompositeCandidatePlatformsFromContext(c.Request.Context()))
					}
					c.JSON(200, gin.H{"choices": []any{gin.H{"index": 0, "message": gin.H{"role": "assistant", "content": "ok"}, "finish_reason": "stop"}}})
				}
			}
			r := gin.New()
			r.POST("/v1beta/models/*modelAction", func(c *gin.Context) {
				c.Set(string(servermiddleware.ContextKeyAPIKey), key)
				c.Request = c.Request.WithContext(key.WithRouteScheduling(c.Request.Context()))
			}, compositeGeminiTargetPlatformMiddleware(resolver), routedGeminiV1BetaModels(func(c *gin.Context) { c.Status(418) }, chat("openai"), chat("generic"), 16, 4096))
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest("POST", "/v1beta/models/"+target+":generateContent", strings.NewReader(`{"contents":[{"parts":[{"text":"hi"}]}]}`)))
			if tc.want == "" {
				require.Equal(t, 503, w.Code)
				require.Empty(t, called)
				return
			}
			require.Equal(t, 200, w.Code)
			require.Equal(t, map[bool]string{true: "openai", false: "generic"}[tc.want == openai], called)
			require.Equal(t, "ok", gjson.GetBytes(w.Body.Bytes(), "candidates.0.content.parts.0.text").String())
		})
	}
}

func TestGeminiNativeRequestToChatRejectsUnsafeOrMalformedSchemas(t *testing.T) {
	valid := []byte(`{"contents":[{"role":"user","parts":[{"text":"hello"}]}],"generationConfig":{"maxOutputTokens":128}}`)
	req, err := geminiNativeRequestToChat(valid, "claude-sonnet-5-6", false, 16)
	require.NoError(t, err)
	require.Equal(t, "claude-sonnet-5-6", req.Model)
	require.Len(t, req.Messages, 1)

	for _, body := range []string{
		`{"contents":[{"role":"user","parts":[{"text":"hello"}]}],"unsupported":true}`,
		`{"contents":[{"role":"user","parts":[{"text":"hello"}]}],"tools":[{"functionDeclarations":[{"name":"bad","parameters":{"type":"array"}}]}]}`,
		`{"contents":[{"role":"user","parts":[{"text":"hello"}]}],"tools":[{"functionDeclarations":[{"name":"bad","parameters":{"type":"array","items":null}}]}]}`,
	} {
		_, err := geminiNativeRequestToChat([]byte(body), "claude-sonnet-5-6", false, 16)
		require.Error(t, err, body)
	}
}

func TestGeminiNativeRequestToolHistoryWithSystem(t *testing.T) {
	const body = `{"systemInstruction":{"parts":[{"text":"Keep context"}]},"contents":[
		{"role":"user","parts":[{"text":"read"}]},
		{"role":"model","parts":[{"text":"ok"},{"functionCall":{"name":"read","args":{"signature":"keep"}}}]},
		{"role":"user","parts":[{"functionResponse":{"id":"call_gemini_1_1","name":"read","response":{"value":1}}}]}]}`
	req, err := geminiNativeRequestToChat([]byte(body), "claude-sonnet-5-6", false, 16)
	require.NoError(t, err)
	require.Len(t, req.Messages, 4)
	require.Equal(t, "system", req.Messages[0].Role)
	require.Len(t, req.Messages[2].ToolCalls, 1)
	call := req.Messages[2].ToolCalls[0]
	require.Equal(t, "call_gemini_1_1", call.ID)
	require.JSONEq(t, `{"signature":"keep"}`, call.Function.Arguments)
	require.Equal(t, call.ID, req.Messages[3].ToolCallID)
	ambiguous := `{"contents":[{"role":"model","parts":[{"functionCall":{"name":"read"}},{"functionCall":{"name":"read"}}]},{"role":"user","parts":[{"functionResponse":{"name":"read","response":{}}},{"functionResponse":{"name":"read","response":{}}}]}]}`
	_, err = geminiNativeRequestToChat([]byte(ambiguous), "claude-sonnet-5-6", false, 16)
	require.ErrorIs(t, err, errGeminiChatHistory)
}

func TestGeminiNativeRequestThinking(t *testing.T) {
	for cfg, want := range map[string]string{`"thinkingLevel":"HIGH"`: "high", `"thinkingBudget":-1`: "high", `"thinkingBudget":0`: "none", `"thinkingBudget":1024`: "low", `"thinkingBudget":8192`: "medium", `"thinkingBudget":8193`: "high"} {
		body := []byte(`{"generationConfig":{"thinkingConfig":{` + cfg + `}},"contents":[{"parts":[{"text":"hi"}]}]}`)
		r, err := geminiNativeRequestToChat(body, "gpt-6.3-astra", true, 16)
		require.NoError(t, err)
		require.Equal(t, want, r.ReasoningEffort)
	}
}

func TestGeminiChatRejectsIncompleteStream(t *testing.T) {
	for _, tail := range []string{"", " data: [DONE]\n\n", "data: [DONE]\n\n"} {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		w := &geminiChatWriter{ResponseWriter: c.Writer, output: geminiChatOutput{request: &apicompat.ChatCompletionsRequest{Stream: true}}}
		w.Header().Set("Content-Type", "text/event-stream")
		_, err := w.WriteString(`data: {"choices":[{"index":0,"delta":{"content":"partial"}}]}` + "\n\n" + tail)
		require.NoError(t, err)
		w.finish()
		require.Contains(t, rec.Body.String(), `"error"`)
		require.NotContains(t, rec.Body.String(), `"finishReason"`)
	}
}

func TestGeminiChatOutputHandlesSparseToolIndexes(t *testing.T) {
	request := &apicompat.ChatCompletionsRequest{Model: "claude-sonnet-5-6", Tools: []apicompat.ChatTool{{Type: "function", Function: &apicompat.ChatFunction{Name: "read_file"}}}}
	out := &geminiChatOutput{request: request}
	parts, err := out.accept([]byte(`{"id":"chat-1","model":"claude-sonnet-5-6","choices":[{"index":0,"message":{"role":"assistant","tool_calls":[{"index":1,"id":"call-1","type":"function","function":{"name":"read_file","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`))
	require.NoError(t, err)
	require.Empty(t, parts)
	payload, err := out.response(nil, true)
	require.NoError(t, err)
	require.Equal(t, "read_file", gjson.GetBytes(payload, "candidates.0.content.parts.0.functionCall.name").String())
	require.Equal(t, "call-1", gjson.GetBytes(payload, "candidates.0.content.parts.0.functionCall.id").String())
}

func TestRoutedGeminiV1BetaModelsBridgesJSONAndSSE(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name   string
		stream bool
	}{
		{name: "json"},
		{name: "sse", stream: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			group := &service.Group{ID: 2, Platform: service.PlatformAnthropic}
			key := &service.APIKey{Group: group, GroupID: &group.ID, RouteRequestedModel: "gpt-6.3-astra", RouteTargetModel: "claude-sonnet-5-6", Routing: &service.APIKeyRouting{CrossModelFallback: true}}
			r := gin.New()
			r.POST("/v1beta/models/*modelAction", func(c *gin.Context) {
				c.Set(string(servermiddleware.ContextKeyAPIKey), key)
				got, ok := servermiddleware.GetAPIKeyFromContext(c)
				require.True(t, ok)
				require.Same(t, key, got)
				require.Equal(t, service.PlatformAnthropic, getGroupPlatform(c))
				require.False(t, servermiddleware.HasForcePlatform(c))
				require.NotEmpty(t, key.RouteRequestedModel)
				require.True(t, key.Group.ModelAllowlist.Allows("claude-sonnet-5-6"))
				require.True(t, service.IsSafeGeminiModelPathSegment("claude-sonnet-5-6"))
				require.True(t, service.IsModelQualityTextModel("claude-sonnet-5-6"))
				c.Params = gin.Params{{Key: "modelAction", Value: "/claude-sonnet-5-6:" + map[bool]string{true: "streamGenerateContent", false: "generateContent"}[tc.stream]}}
				c.Request.URL.Path = "/v1beta/models/claude-sonnet-5-6:" + map[bool]string{true: "streamGenerateContent", false: "generateContent"}[tc.stream]
				routedGeminiV1BetaModels(func(c *gin.Context) { c.Status(http.StatusTeapot) }, func(c *gin.Context) {
					if tc.stream {
						c.Header("Content-Type", "text/event-stream")
						c.String(http.StatusOK, `data: {"id":"chat-1","model":"claude-sonnet-5-6","choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":null}]}

data: {"id":"chat-1","model":"claude-sonnet-5-6","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}

data: [DONE]

`)
						return
					}
					c.JSON(http.StatusOK, gin.H{"id": "chat-1", "model": "claude-sonnet-5-6", "choices": []any{gin.H{"index": 0, "message": gin.H{"role": "assistant", "content": "ok"}, "finish_reason": "stop"}}})
				}, func(c *gin.Context) {
					if tc.stream {
						c.Header("Content-Type", "text/event-stream")
						c.String(http.StatusOK, `data: {"id":"chat-1","model":"claude-sonnet-5-6","choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":null}]}

data: {"id":"chat-1","model":"claude-sonnet-5-6","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}

data: {"id":"chat-1","choices":[],"usage":{"prompt_tokens":11,"completion_tokens":3,"total_tokens":14}}

data: [DONE]

`)
						return
					}
					c.JSON(http.StatusOK, gin.H{"id": "chat-1", "model": "claude-sonnet-5-6", "choices": []any{gin.H{"index": 0, "message": gin.H{"role": "assistant", "content": "ok"}, "finish_reason": "stop"}}})
				}, 16, 1<<20)(c)
			})
			path := "/v1beta/models/claude-sonnet-5-6:" + map[bool]string{true: "streamGenerateContent", false: "generateContent"}[tc.stream]
			body := `{"contents":[{"role":"user","parts":[{"text":"hello"}]}]}`
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			r.ServeHTTP(w, req)
			require.Equal(t, http.StatusOK, w.Code)
			require.Contains(t, w.Body.String(), `"ok"`)
			require.Contains(t, w.Body.String(), `"chat-1"`)
			require.Equal(t, 1, strings.Count(w.Body.String(), `"finishReason":"STOP"`))
			require.NotContains(t, w.Body.String(), `"error"`)
			require.NotContains(t, w.Body.String(), `[DONE]`)
			if tc.stream {
				require.Contains(t, w.Body.String(), `"totalTokenCount":14`)
			}
		})
	}
}

func TestRoutedGeminiV1BetaModelsDoesNotPanicWithoutGroup(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/claude-sonnet-5-6:generateContent", strings.NewReader(`{"contents":[{"parts":[{"text":"hello"}]}]}`))
	c.Params = gin.Params{{Key: "modelAction", Value: "/claude-sonnet-5-6:generateContent"}}
	c.Set(string(servermiddleware.ContextKeyAPIKey), &service.APIKey{RouteRequestedModel: "gpt-6.3-astra"})
	routedGeminiV1BetaModels(func(c *gin.Context) { t.Fatal("native should not be called") }, nil, nil, 16, 1<<20)(c)
	require.Equal(t, http.StatusForbidden, w.Code)
}
