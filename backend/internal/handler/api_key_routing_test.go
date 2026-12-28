//go:build unit

package handler

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type routeKeyRepo struct{ *wsGroupPricingAPIKeyRepoStub }

func (routeKeyRepo) UpdateLastUsed(context.Context, int64, time.Time) error { return nil }

type routeGroupsRepo struct {
	service.GroupRepository
	groups []service.Group
}

func (r routeGroupsRepo) ListActive(context.Context) ([]service.Group, error) { return r.groups, nil }

func (r routeGroupsRepo) GetByIDLite(_ context.Context, id int64) (*service.Group, error) {
	for i := range r.groups {
		if r.groups[i].ID == id {
			return &r.groups[i], nil
		}
	}
	return nil, service.ErrGroupNotFound
}

func TestKeyRoutingWSTurnPrice(t *testing.T) {
	first, selected := int64(1), int64(2)
	group := service.Group{ID: selected, Platform: service.PlatformOpenAI, Status: service.StatusActive, RateMultiplier: 3}
	conn := &service.APIKey{GroupID: &selected, Group: &group, Routing: &service.APIKeyRouting{Mode: "manual", GroupIDs: []int64{first, selected}}}
	repo := routeGroupsRepo{groups: []service.Group{{ID: first, RateMultiplier: 10}, group}}
	keys := service.NewAPIKeyService(nil, nil, repo, nil, nil, nil, &config.Config{})
	var turns openAIWSTurnBillingAPIKeys
	turns.begin(context.Background(), keys, 1, conn)
	repo.groups[1].RateMultiplier = .5
	repo.groups[1].FallbackGroupID = &first
	turns.begin(context.Background(), keys, 2, conn)
	require.Equal(t, 3., turns.forTurn(1, conn).Group.RateMultiplier)
	latest := turns.forTurn(2, conn)
	require.Equal(t, selected, *latest.GroupID)
	require.Equal(t, .5, latest.Group.RateMultiplier)
	require.Nil(t, latest.Group.FallbackGroupID)
	require.NotNil(t, repo.groups[1].FallbackGroupID)
	repo.groups[1].Platform = service.PlatformAnthropic
	turns.begin(context.Background(), keys, 3, conn)
	require.Same(t, conn, turns.forTurn(3, conn))
}

type routeAccountsRepo struct {
	service.AccountRepository
	accounts []service.Account
}

func (r routeAccountsRepo) ListSchedulable(context.Context) ([]service.Account, error) {
	return r.accounts, nil
}

func (r routeAccountsRepo) ListActive(context.Context) ([]service.Account, error) {
	return r.accounts, nil
}

type routedBillingRates struct {
	service.UserGroupRateRepository
	overrides map[int64]float64
}

func (r routedBillingRates) GetByUserID(context.Context, int64) (map[int64]float64, error) {
	return r.overrides, nil
}

func (r routedBillingRates) GetByUserAndGroup(_ context.Context, _, groupID int64) (*float64, error) {
	rate, ok := r.overrides[groupID]
	if !ok {
		return nil, nil
	}
	return &rate, nil
}

// 同一密钥、账号和模型轮流命中两个分组，共用倍率缓存，防止按密钥首组或账号统一计费。
func TestKeyRoutingEffectiveGroupCharge(t *testing.T) {
	const model = "gpt-5.2"
	for _, mode := range []string{"manual", "smart", "legacy"} {
		for _, override := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/override=%t", mode, override), func(t *testing.T) {
				ctx := context.Background()
				cfg := &config.Config{RunMode: config.RunModeStandard}
				cfg.Default.RateMultiplier = 9
				repo := routeKeyRepo{newWSGroupPricingAPIKeyRepoStub(.2)}
				key := &repo.apiKey
				key.Group = &repo.group
				key.User.Balance = 100
				second := repo.group
				second.ID++
				second.RateMultiplier = .8
				ids := []int64{repo.group.ID, second.ID}
				if mode == "manual" {
					key.Routing = &service.APIKeyRouting{Mode: mode, GroupIDs: ids}
				}
				if mode == "smart" {
					key.Routing = &service.APIKeyRouting{Mode: mode, Preference: "economy"}
				}
				account := service.Account{ID: 9912, GroupIDs: ids, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Concurrency: 1,
					Credentials: map[string]any{"api_key": "fixture", "model_mapping": map[string]any{model: model}}}
				rates := routedBillingRates{}
				wantSecond := .8
				if override {
					wantSecond = .55
					rates.overrides = map[int64]float64{second.ID: wantSecond}
				}
				keys := service.NewAPIKeyService(repo, &cachedBillingUserRepo{balance: 100}, routeGroupsRepo{groups: []service.Group{repo.group, second}}, &progressSnapshotRepo{}, rates, nil, cfg)
				keys.ConfigureRouting(routeAccountsRepo{accounts: []service.Account{account}}, nil, nil, nil, nil, nil)
				logs, charges := &cachedBillingUsageRepo{}, &compatStreamUsageBillingRepo{}
				gw := service.NewOpenAIGatewayService(nil, logs, charges, nil, nil, rates, nil, cfg, nil, nil, service.NewBillingService(cfg, nil), nil, nil, nil, &service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil)
				var base float64
				for i, index := range []int{0, 1, 0} {
					q := service.KeyRouteRequest{Path: "/v1/responses", Model: model}
					if index == 1 {
						q.SkipGroups = ids[:1]
					}
					if mode == "legacy" {
						index = 0
					}
					selected, err := keys.ResolveKeyRoute(ctx, key, q)
					require.NoError(t, err)
					require.Equal(t, ids[index], *selected.GroupID)
					require.Equal(t, ids[index], selected.Group.ID)
					require.Equal(t, ids[0], *key.GroupID)
					err = gw.RecordUsage(ctx, &service.OpenAIRecordUsageInput{APIKey: selected, User: key.User, Account: &account, Result: &service.OpenAIForwardResult{
						RequestID: fmt.Sprintf("route-%d", i), Model: model, Usage: service.OpenAIUsage{InputTokens: 1000, OutputTokens: 100}}})
					require.NoError(t, err)
					require.Len(t, logs.logs, i+1)
					require.Len(t, charges.commands, i+1)
					log, cmd := logs.logs[i], charges.commands[i]
					if i == 0 {
						base = log.TotalCost
						require.Positive(t, base)
					}
					want := []float64{.2, wantSecond}[index]
					require.Equal(t, key.ID, cmd.APIKeyID)
					require.Equal(t, account.ID, cmd.AccountID)
					require.Equal(t, ids[index], *log.GroupID)
					require.Equal(t, want, log.RateMultiplier)
					require.Equal(t, base, log.TotalCost)
					require.InDelta(t, base*want, log.ActualCost, 1e-10)
					require.InDelta(t, log.ActualCost, cmd.BalanceCost, 1e-10)
					t.Logf("group=%d base=%.8f rate=%.2f actual=%.8f debit=%.8f", *log.GroupID, base, want, log.ActualCost, cmd.BalanceCost)
				}
			})
		}
	}
}

// 两次入站共用标准计费仓库，防止首组失败后仍按首组记账，或已输出后再次转发。
func TestKeyRoutingCrossModelBilling(t *testing.T) {
	const source, target = "gpt-5.2", "claude-sonnet-4.5"
	for _, tc := range []struct {
		name, tail string
		output     int
	}{
		{"complete", compatStreamUsageCompletion, 7}, {"partial", "", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{RunMode: config.RunModeStandard}
			keyRepo := routeKeyRepo{newWSGroupPricingAPIKeyRepoStub(.25)}
			keyRepo.apiKey.User.Balance = 100
			keyRepo.apiKey.Routing = &service.APIKeyRouting{Mode: "smart", Preference: "economy", CrossModelFallback: true, RequiredModels: []string{source, target}}
			backup := service.Group{ID: keyRepo.group.ID + 1, Platform: service.PlatformAnthropic, RateMultiplier: 2.5, Status: service.StatusActive, Hydrated: true}
			first := service.Account{ID: 9910, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Concurrency: 1, GroupIDs: []int64{keyRepo.group.ID},
				Credentials: map[string]any{"api_key": "fixture", "base_url": "https://provider.example/v1", "model_mapping": map[string]any{source: source}}}
			second := poolAnthropicAccount(9911, backup.ID, 1)
			second.GroupIDs = []int64{backup.ID}
			second.Credentials["model_mapping"] = map[string]any{target: target}
			keys := service.NewAPIKeyService(keyRepo, &cachedBillingUserRepo{balance: 100}, routeGroupsRepo{groups: []service.Group{keyRepo.group, backup}}, &progressSnapshotRepo{}, nil, nil, cfg)
			keys.ConfigureRouting(routeAccountsRepo{accounts: []service.Account{first, *second}}, nil, nil, nil, nil, nil)

			logs, charges := &cachedBillingUsageRepo{}, &compatStreamUsageBillingRepo{}
			cache := service.NewBillingCacheService(newHandlerInflightCache(100), nil, nil, nil, nil, nil, cfg, nil)
			t.Cleanup(cache.Stop)
			prices := service.NewBillingService(cfg, nil)
			repo := &requestErrorRoutingRepo{}
			repo.accounts = []service.Account{first}
			primary := &requestErrorRoutingUpstream{status: 503, allAccounts: true, body: `{"error":{"type":"upstream_error","message":"temporary upstream failure"}}`}
			oai := service.NewOpenAIGatewayService(repo, logs, charges, nil, nil, nil, nil, cfg, nil, nil, prices,
				service.NewRateLimitService(repo, nil, cfg, nil, nil), nil, primary, &service.DeferredService{},
				nil, nil, nil, nil, nil, nil, nil)
			concurrency := service.NewConcurrencyService(&fakeConcurrencyCache{})
			openAI := NewOpenAIGatewayHandler(oai, concurrency, cache, keys, nil, nil, nil, nil, cfg)
			upstream := &compatStreamUsageUpstream{response: &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(compatStreamUsagePartialStream + tc.tail))}}
			snapshot := service.NewSchedulerSnapshotService(&fakeSchedulerCache{accounts: []*service.Account{second}}, nil, nil, nil, nil)
			gw := service.NewGatewayService(compatStreamUsageAccountRepo{}, &fakeGroupRepo{group: &backup}, logs, charges,
				nil, nil, nil, nil, cfg, snapshot, nil, prices, nil, nil, nil, upstream, &service.DeferredService{},
				nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			claude := &GatewayHandler{gatewayService: gw, billingCacheService: cache, cfg: cfg, maxAccountSwitches: 1, concurrencyHelper: NewConcurrencyHelper(concurrency, SSEPingFormatClaude, 0)}
			r := gin.New()
			var attempts []int64
			r.POST("/v1/responses", middleware.ClientRequestID(), middleware.CrossModelRetry(r), gin.HandlerFunc(middleware.NewAPIKeyAuthMiddleware(keys, nil, cfg)), middleware.GroupModelAllowlist(), middleware.RejectConflictingRequestFields(), func(c *gin.Context) {
				key, _ := middleware.GetAPIKeyFromContext(c)
				attempts = append(attempts, *key.GroupID)
				if key.Group.Platform == service.PlatformOpenAI {
					openAI.Responses(c)
					return
				}
				claude.Responses(c)
			})
			req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt-5.2","input":"hello","stream":true,"store":false}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("x-api-key", wsGroupPricingKey)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			require.Equal(t, []int64{keyRepo.group.ID, backup.ID}, attempts, "HTTP %d, primary calls=%d", w.Code, len(primary.calls))
			require.Equal(t, []int64{first.ID}, primary.calls)
			require.Equal(t, 1, upstream.calls)
			require.Equal(t, 200, w.Code)
			require.Contains(t, w.Body.String(), "partial")
			success, failure := compatStreamUsageMarkers("responses")
			if tc.tail == "" {
				success, failure = failure, success
			}
			require.Equal(t, 1, strings.Count(w.Body.String(), success))
			require.NotContains(t, w.Body.String(), failure)
			require.Len(t, logs.totals(), 1)
			log := logs.first()
			require.Equal(t, keyRepo.apiKey.ID, log.APIKeyID)
			require.NotEmpty(t, w.Header().Get("X-Client-Request-ID"))
			require.Equal(t, "client:"+w.Header().Get("X-Client-Request-ID"), log.RequestID)
			require.Equal(t, &backup.ID, log.GroupID)
			require.Equal(t, backup.RateMultiplier, log.RateMultiplier)
			require.Equal(t, source, log.RequestedModel)
			require.Equal(t, target, log.Model)
			require.NotNil(t, log.ModelMappingChain)
			require.Contains(t, *log.ModelMappingChain, "cross_model_retry")
			charges.mu.Lock()
			defer charges.mu.Unlock()
			require.Len(t, charges.commands, 1)
			cmd := charges.commands[0]
			require.Equal(t, keyRepo.apiKey.ID, cmd.APIKeyID)
			require.Equal(t, log.RequestID, cmd.RequestID)
			require.Equal(t, second.ID, cmd.AccountID)
			require.Equal(t, target, cmd.Model)
			require.Equal(t, 12, cmd.InputTokens)
			require.Equal(t, tc.output, cmd.OutputTokens)
			require.Positive(t, cmd.BalanceCost)
			require.InDelta(t, log.TotalCost*backup.RateMultiplier, cmd.BalanceCost, 1e-8)
		})
	}
}

func TestKeyRoutingGeminiPartialBilling(t *testing.T) {
	for _, endpoint := range []string{"messages", "chat/completions", "responses"} {
		for _, end := range []error{io.EOF, io.ErrUnexpectedEOF} {
			t.Run(endpoint+"/"+end.Error(), func(t *testing.T) {
				checkKeyRoutingGeminiPartialBilling(t, endpoint, end)
			})
		}
	}
}

func checkKeyRoutingGeminiPartialBilling(t *testing.T, endpoint string, end error) {
	const source, target = "gpt-5.2", "gemini-3.1-pro"
	cfg := &config.Config{RunMode: config.RunModeStandard}
	keyRepo := routeKeyRepo{newWSGroupPricingAPIKeyRepoStub(.25)}
	backup := &service.Group{ID: keyRepo.group.ID + 1, Platform: service.PlatformGemini, RateMultiplier: 2.5, Status: service.StatusActive, Hydrated: true}
	keyRepo.apiKey.User.Balance = 100
	keyRepo.apiKey.Routing = &service.APIKeyRouting{Mode: "manual", GroupIDs: []int64{keyRepo.group.ID, backup.ID}, CrossModelFallback: true}
	first := service.Account{ID: 9901, GroupIDs: []int64{keyRepo.group.ID}, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Status: service.StatusActive, Schedulable: false, Credentials: map[string]any{"api_key": "fixture", "model_mapping": map[string]any{source: source}}}
	second := &service.Account{ID: 9902, GroupIDs: []int64{backup.ID}, Platform: service.PlatformGemini, Type: service.AccountTypeAPIKey,
		Status: service.StatusActive, Schedulable: true, Concurrency: 1, AccountGroups: []service.AccountGroup{{AccountID: 9902, GroupID: backup.ID}},
		Credentials: map[string]any{"api_key": "fixture", "model_mapping": map[string]any{target: target}}}
	keys := service.NewAPIKeyService(keyRepo, &cachedBillingUserRepo{balance: 100}, routeGroupsRepo{groups: []service.Group{keyRepo.group, *backup}}, &progressSnapshotRepo{}, nil, nil, cfg)
	keys.ConfigureRouting(routeAccountsRepo{accounts: []service.Account{first, *second}}, nil, nil, nil, nil, nil)
	upstream := &geminiResponsesHandlerUpstreamStub{respond: func(_ int, _ *http.Request, _ []byte) *http.Response {
		data := `data: {"candidates":[{"content":{"parts":[{"text":"partial"}]}}],"usageMetadata":{"promptTokenCount":12,"candidatesTokenCount":2,"totalTokenCount":14}}` + "\n\n"
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(io.MultiReader(strings.NewReader(data), iotest.ErrReader(end)))}
	}}
	logs, charges := &cachedBillingUsageRepo{}, &compatStreamUsageBillingRepo{}
	cache := service.NewBillingCacheService(newHandlerInflightCache(100), nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(cache.Stop)
	groups := &fakeGroupRepo{group: backup}
	snapshot := service.NewSchedulerSnapshotService(&fakeSchedulerCache{accounts: []*service.Account{second}}, nil, nil, nil, nil)
	gw := service.NewGatewayService(compatStreamUsageAccountRepo{}, groups, logs, charges, nil, nil, nil, nil, cfg, snapshot,
		nil, service.NewBillingService(cfg, nil), nil, nil, nil, upstream, &service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	h := &GatewayHandler{gatewayService: gw, billingCacheService: cache, cfg: cfg, maxAccountSwitches: 1, maxAccountSwitchesGemini: 1,
		geminiCompatService: service.NewGeminiMessagesCompatService(nil, groups, nil, snapshot, nil, nil, upstream, nil, cfg),
		concurrencyHelper:   NewConcurrencyHelper(service.NewConcurrencyService(&fakeConcurrencyCache{}), SSEPingFormatClaude, 0)}
	body := `{"model":"gpt-5.2","stream":true,"max_tokens":32,"messages":[{"role":"user","content":"hello"}]}`
	forward, failure, success := h.Messages, "event: error", "event: message_stop"
	if endpoint == "responses" {
		body = `{"model":"gpt-5.2","stream":true,"input":"hello","store":false}`
		forward, failure, success = h.Responses, "event: response.failed", "event: response.completed"
	} else if endpoint == "chat/completions" {
		forward, failure, success = h.ChatCompletions, `"error":`, `"finish_reason":"stop"`
	}
	r := gin.New()
	r.POST("/v1/"+endpoint, middleware.ClientRequestID(), middleware.CrossModelRetry(r), gin.HandlerFunc(middleware.NewAPIKeyAuthMiddleware(keys, nil, cfg)), middleware.GroupModelAllowlist(), middleware.RejectConflictingRequestFields(), forward)
	req := httptest.NewRequest("POST", "/v1/"+endpoint, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", wsGroupPricingKey)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, 200, w.Code)
	require.Len(t, upstream.bodies, 1)
	require.Contains(t, w.Body.String(), "partial")
	require.Equal(t, 1, strings.Count(w.Body.String(), failure))
	require.NotContains(t, w.Body.String(), success)
	require.Len(t, logs.totals(), 1)
	log := logs.first()
	require.Equal(t, source, log.RequestedModel)
	require.Equal(t, target, log.Model)
	require.Equal(t, &backup.ID, log.GroupID)
	charges.mu.Lock()
	defer charges.mu.Unlock()
	require.Len(t, charges.commands, 1)
	cmd := charges.commands[0]
	require.Equal(t, log.RequestID, cmd.RequestID)
	require.Equal(t, 12, cmd.InputTokens)
	require.Equal(t, 2, cmd.OutputTokens)
	require.Positive(t, cmd.BalanceCost)
	require.InDelta(t, log.TotalCost*backup.RateMultiplier, cmd.BalanceCost, 1e-8)
}

func routingGatewayFixture(target *service.Account, groupID int64, policy *service.APIKeyRouting, firstModel string) *service.APIKeyService {
	repo := routeKeyRepo{newWSGroupPricingAPIKeyRepoStub(2)}
	firstID := groupID - 1
	repo.group.ID = firstID
	repo.apiKey.GroupID = &firstID
	repo.apiKey.Routing = policy
	groups := routeGroupsRepo{groups: []service.Group{repo.group, {ID: groupID, Platform: target.Platform, RateMultiplier: 1, Hydrated: true, Status: service.StatusActive}}}
	first := service.Account{ID: target.ID - 1, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, GroupIDs: []int64{firstID}, Credentials: map[string]any{"api_key": "fixture", "model_mapping": map[string]any{firstModel: firstModel}}}
	target.GroupIDs = []int64{groupID}
	keys := service.NewAPIKeyService(repo, &cachedBillingUserRepo{balance: 10}, groups, &progressSnapshotRepo{}, nil, nil, &config.Config{RunMode: config.RunModeSimple})
	keys.ConfigureRouting(routeAccountsRepo{accounts: []service.Account{first, *target}}, nil, nil, nil, nil, nil)
	return keys
}

func TestKeyRoutingChatUpstream(t *testing.T) {
	for _, pref := range []string{"manual", "economy", "balanced", "fast"} {
		t.Run(pref, func(t *testing.T) {
			policy := &service.APIKeyRouting{Mode: "smart", Preference: pref}
			firstModel := "my-model"
			if pref == "manual" {
				policy = &service.APIKeyRouting{Mode: "manual", GroupIDs: []int64{41010, 41011}}
				firstModel = "other-model"
			}
			account := poolAnthropicAccount(42501, 41011, 1)
			placeholder := poolAnthropicAccount(42500, 41011, 0)
			delete(placeholder.Credentials, "api_key")
			keys := routingGatewayFixture(account, 41011, policy, firstModel)
			h := newCompositePoolMessagesHarness(t, []*service.Account{placeholder, account})
			h.group.Platform = service.PlatformAnthropic
			h.gwUpstream.respond = func(compositePoolUpstreamCall, int) *http.Response {
				// 缓冲转换要先打开文本块，再接收分片；只返回 delta 的旧夹具仅能测试用量。
				resp := anthropicMessagesSSEStreamResponse()
				data, _ := io.ReadAll(resp.Body)
				text := strings.Replace(string(data), "event: content_block_delta", `event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

event: content_block_delta`, 1)
				text = strings.Replace(text, "event: message_delta", `event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta`, 1)
				resp.Body = io.NopCloser(strings.NewReader(text))
				return resp
			}
			r := gin.New()
			r.POST("/v1/chat/completions", gin.HandlerFunc(middleware.NewAPIKeyAuthMiddleware(keys, nil, h.handler.cfg)), middleware.GroupModelAllowlist(), middleware.RejectConflictingRequestFields(), h.handler.ChatCompletions)
			req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(poolChatCompletionsBody()))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("x-api-key", wsGroupPricingKey)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			require.Equal(t, 200, w.Code)
			require.Equal(t, "hi from anthropic", gjson.GetBytes(w.Body.Bytes(), "choices.0.message.content").String())
			require.Len(t, h.gwUpstream.snapshot(), 1)
			require.Empty(t, h.openAIUpstream.snapshot())
			logs := h.usageRepo.snapshot()
			require.Len(t, logs, 1)
			require.Equal(t, int64(41011), *logs[0].GroupID)
			require.Equal(t, account.ID, logs[0].AccountID)
		})
	}
}

func TestKeyRoutingResponsesWebSocket(t *testing.T) {
	t.Run("model_change_requires_reconnect", func(t *testing.T) {
		target := &service.Account{ID: 9901, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Credentials: map[string]any{"api_key": "fixture", "model_mapping": map[string]any{"gpt-5.6-sol": "gpt-5.6-sol"}}}
		keys := routingGatewayFixture(target, 4201, &service.APIKeyRouting{Mode: "manual", GroupIDs: []int64{4200, 4201}}, "first-model")
		runOpenAIResponsesWebSocketUsageLogCase(t, openAIResponsesWSUsageLogCase{firstPayload: wsGroupPricingFirst, apiKeyService: keys, apiKeyCredential: wsGroupPricingKey, secondPayload: `{"type":"response.create","model":"first-model"}`, secondTurnCloseExpected: true, closeReason: "model switch requires reconnect"})
	})
	for _, mode := range []string{"manual", "smart", "no_match"} {
		t.Run(mode, func(t *testing.T) {
			policy := &service.APIKeyRouting{Mode: "manual", GroupIDs: []int64{4200, 4201}}
			if mode == "smart" {
				policy = &service.APIKeyRouting{Mode: "smart", Preference: "balanced"}
			}
			model := "gpt-5.6-sol"
			if mode == "no_match" {
				model = "other-model"
			}
			target := &service.Account{ID: 9901, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Credentials: map[string]any{"api_key": "fixture", "model_mapping": map[string]any{model: model}}}
			keys := routingGatewayFixture(target, 4201, policy, "first-model")
			got := runOpenAIResponsesWebSocketUsageLogCase(t, openAIResponsesWSUsageLogCase{firstPayload: wsGroupPricingFirst, apiKeyService: keys, apiKeyCredential: wsGroupPricingKey, firstFrameCloseExpected: mode == "no_match", closeReason: "No eligible group"})
			if mode == "no_match" {
				require.Empty(t, got.upstreamPayloads)
				return
			}
			require.Len(t, got.clientEvents, 1)
			require.Len(t, got.upstreamPayloads, 1)
			require.Len(t, got.logs, 1)
			require.Equal(t, int64(4201), *got.logs[0].GroupID)
		})
	}
}
