//go:build unit

package handler

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
