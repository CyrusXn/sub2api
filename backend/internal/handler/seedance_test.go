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

	"github.com/Wei-Shaw/sub2api/internal/config"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type seedanceWallet struct {
	service.UsageBillingRepository
	charges []float64
}

func (w *seedanceWallet) Apply(_ context.Context, cmd *service.UsageBillingCommand) (*service.UsageBillingApplyResult, error) {
	w.charges = append(w.charges, cmd.BalanceCost)
	return &service.UsageBillingApplyResult{}, nil
}

func TestSeedancePerSecondBilling(t *testing.T) {
	mini, high := "doubao-seedance-2-0-mini", "doubao-seedance-2-5"
	p480, p720, p1080, p4k := 0.39, 0.82, 6.13, 9.88
	high480, high720 := 1.10, 2.48
	for _, tc := range []struct {
		model, request, actual, resolution string
		seconds                            int
		amount                             float64
	}{
		{mini, `"resolution":"480p","duration":4`, ``, "480p", 4, 1.56},
		{mini, `"resolution":"480p","duration":4`, `,"duration":5,"usage":{"completion_tokens":5000}`, "480p", 5, 1.95},
		{mini, `"resolution":"720p","duration":-1`, `,"resolution":"480P","duration":10`, "480p", 10, 3.90},
		{mini, `"resolution":"720p","duration":4`, ``, "720p", 4, 3.28},
		{high, `"resolution":"480p","duration":4`, ``, "480p", 4, 4.40},
		{high, `"resolution":"720p","duration":4`, ``, "720p", 4, 9.92},
		{high, `"resolution":"1080p","duration":5`, ``, "1080p", 5, 30.65},
		{high, `"resolution":"4K","duration":20`, ``, "4k", 20, 197.60},
	} {
		t.Run(fmt.Sprintf("%s/%s/%ds", tc.model, tc.resolution, tc.seconds), func(t *testing.T) {
			cfg := &config.Config{}
			logs := &openAIWSUsageHandlerUsageLogRepoStub{created: make(chan *service.UsageLog, 2)}
			wallet := &seedanceWallet{}
			bindings := &grokMediaSlotBindings{}
			billing := service.NewBillingService(cfg, nil)
			upstream := &grokMediaSlotUpstream{}
			response := `{"id":"task-1"}`
			upstream.call = func(req *http.Request, id int64) (*http.Response, error) {
				return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(response))}, nil
			}
			gateway := service.NewOpenAIGatewayService(nil, logs, wallet, nil, nil, nil, bindings, cfg, nil, nil,
				billing, nil, nil, upstream, &service.DeferredService{}, nil, nil, service.NewModelPricingResolver(nil, billing), nil, nil, nil, nil)
			h := &OpenAIGatewayHandler{gatewayService: gateway}
			c, _ := grokMediaSlotContext(t.Context(), true)
			key, _ := middleware.GetAPIKeyFromContext(c)
			key.Group.Platform, key.Group.RateMultiplier = service.PlatformOpenAI, 1
			key.Group.ModelPricing = []service.ChannelModelPricing{
				{Models: []string{mini}, BillingMode: service.BillingModeVideo, PerRequestPrice: &p720, Intervals: []service.PricingInterval{{TierLabel: "480p", PerRequestPrice: &p480}, {TierLabel: "720p", PerRequestPrice: &p720}}},
				{Models: []string{high}, BillingMode: service.BillingModeVideo, PerRequestPrice: &p4k, Intervals: []service.PricingInterval{
					{TierLabel: "480p", PerRequestPrice: &high480}, {TierLabel: "720p", PerRequestPrice: &high720},
					{TierLabel: "1080p", PerRequestPrice: &p1080}, {TierLabel: "4K", PerRequestPrice: &p4k},
				}},
			}
			subject, _ := middleware.GetAuthSubjectFromContext(c)
			account := &service.Account{ID: 1, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Credentials: map[string]any{
				"base_url": "https://example.com/seedance/v1", "api_key": "test", "openai_capabilities": []string{"seedance"}, "model_mapping": map[string]any{tc.model: "ep-video"},
			}}
			body := []byte(fmt.Sprintf(`{"model":%q,"content":[{"type":"text","text":"waves"}],%s}`, tc.model, tc.request))
			create, err := gateway.ForwardSeedance(t.Context(), c, account, service.SeedanceEndpointCreate, "", body, nil)
			require.NoError(t, err)
			id := create.ResponseID
			require.NoError(t, gateway.StoreGrokVideoPendingBilling(t.Context(), id, subject.UserID, key.ID, service.GrokVideoPendingBilling{
				Model: create.Model, BillingModel: create.BillingModel, UpstreamModel: create.UpstreamModel, VideoDurationSeconds: create.VideoDurationSeconds, VideoResolution: create.VideoResolution,
			}))
			for _, status := range []string{"running", "failed", "succeeded", "succeeded"} {
				response = `{"id":"task-1","status":"` + status + `"` + tc.actual + `}`
				poll, _ := grokMediaSlotContext(t.Context(), false)
				var bill *service.OpenAIForwardResult
				_, err := gateway.ForwardSeedance(t.Context(), poll, account, service.SeedanceEndpointStatus, id, nil, func(result *service.OpenAIForwardResult) error {
					var err error
					bill, err = prepareSeedanceCompletionBilling(t.Context(), h, key, subject, id, result)
					return err
				})
				require.NoError(t, err)
				if status != "succeeded" || len(wallet.charges) > 0 {
					require.Nil(t, bill)
					continue
				}
				require.NotNil(t, bill)
				require.NoError(t, gateway.RecordUsage(t.Context(), &service.OpenAIRecordUsageInput{Result: bill, APIKey: key, User: key.User, Account: account}))
				require.Len(t, wallet.charges, 1)
			}
			require.Len(t, logs.created, 1)
			log := <-logs.created
			require.InDelta(t, tc.amount, log.ActualCost, 1e-9)
			require.InDelta(t, tc.amount, wallet.charges[0], 1e-9)
			require.Equal(t, service.StableGrokVideoBillingRequestID(id), log.RequestID)
			require.Equal(t, 1, log.VideoCount)
			require.Equal(t, tc.seconds, *log.VideoDurationSeconds)
			require.Equal(t, tc.resolution, *log.VideoResolution)
			require.Equal(t, string(service.BillingModeVideo), *log.BillingMode)
			t.Logf("模拟账单 %.2f，钱包扣款 %.2f", log.ActualCost, wallet.charges[0])
		})
	}
}

func TestSeedanceHandlerLifecycleAndOwnership(t *testing.T) {
	h, slots, bindings, upstream := newGrokMediaSlotHandler(t, false, false, service.PlatformOpenAI)
	var owner int64
	upstream.call = func(req *http.Request, id int64) (*http.Response, error) {
		body := `{"id":"task-ark","status":"queued"}`
		if req.Method == http.MethodPost {
			owner = id
		} else {
			require.Equal(t, owner, id)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
	newContext := func(method string) (*gin.Context, *httptest.ResponseRecorder) {
		c, w := grokMediaSlotContext(context.Background(), method == http.MethodPost)
		key, _ := middleware.GetAPIKeyFromContext(c)
		key.Group.Platform = service.PlatformOpenAI
		body := ""
		if method == http.MethodPost {
			body = `{"model":"doubao-seedance","content":[{"type":"text","text":"waves"}]}`
		}
		c.Request = httptest.NewRequest(method, "/api/v3/contents/generations/tasks", strings.NewReader(body))
		c.Params = gin.Params{{Key: "task_id", Value: "task-ark"}}
		return c, w
	}
	c, w := newContext(http.MethodPost)
	h.SeedanceTasks(c)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Positive(t, owner)
	require.Len(t, bindings.pending, 1)
	slots.assertReleased(t)
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		c, w = newContext(method)
		h.SeedanceTasks(c)
		require.Equal(t, 200, w.Code, w.Body.String())
		slots.assertReleased(t)
	}
	for _, other := range []string{"user", "key", "group", "task", "provider"} {
		c, w = newContext(http.MethodGet)
		key, _ := middleware.GetAPIKeyFromContext(c)
		switch other {
		case "user":
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 11, Concurrency: 5})
		case "key":
			key.ID = 21
		case "group":
			group := int64(25)
			key.GroupID = &group
		case "task":
			c.Params = gin.Params{{Key: "task_id", Value: "other"}}
		case "provider":
			c.Params = gin.Params{{Key: "request_id", Value: "task-ark"}}
		}
		before := upstream.calls
		if other == "provider" {
			h.GrokVideoStatus(c)
		} else {
			h.SeedanceTasks(c)
		}
		require.Equal(t, 404, w.Code, other+": "+w.Body.String())
		require.Equal(t, before, upstream.calls)
		slots.assertReleased(t)
	}
	c, _ = newContext(http.MethodGet)
	key, _ := middleware.GetAPIKeyFromContext(c)
	subject, _ := middleware.GetAuthSubjectFromContext(c)
	result := &service.OpenAIForwardResult{Usage: service.OpenAIUsage{OutputTokens: 12345}, ResponseID: "seedance:task-ark"}
	for i := range 20 {
		billed, err := prepareSeedanceCompletionBilling(context.Background(), h, key, subject, result.ResponseID, result)
		require.NoError(t, err)
		if i == 0 {
			require.NotNil(t, billed)
			require.Equal(t, "doubao-seedance", billed.BillingModel)
			require.Equal(t, 12345, billed.Usage.OutputTokens)
			require.Zero(t, billed.VideoCount)
		} else {
			require.Nil(t, billed)
		}
	}
	require.Len(t, bindings.billed, 1)
}

func TestSeedancePerSecondGuards(t *testing.T) {
	h, slots, bindings, upstream := newGrokMediaSlotHandler(t, false, false, service.PlatformOpenAI)
	price := 0.39
	card := service.ChannelModelPricing{Models: []string{"mini"}, BillingMode: service.BillingModeVideo, PerRequestPrice: &price,
		Intervals: []service.PricingInterval{{TierLabel: "480p", PerRequestPrice: &price}}}
	request := func(method, body string) *httptest.ResponseRecorder {
		c, w := grokMediaSlotContext(t.Context(), method == http.MethodPost)
		key, _ := middleware.GetAPIKeyFromContext(c)
		key.Group.Platform = service.PlatformOpenAI
		key.Group.ModelPricing = []service.ChannelModelPricing{card}
		c.Request = httptest.NewRequest(method, "/v1/contents/generations/tasks", strings.NewReader(body))
		c.Params = gin.Params{{Key: "task_id", Value: "video"}}
		h.SeedanceTasks(c)
		slots.assertReleased(t)
		return w
	}
	for _, fields := range []string{
		`"duration":4`, `"resolution":"480p"`, `"resolution":"720p","duration":4`,
		`"resolution":"480p","duration":4.5`, `"resolution":"480p","duration":0`,
		`"resolution":"480p","duration":4,"frames":121`,
		`"resolution":"480p","duration":4,"callback_url":"https://example.com"`,
	} {
		w := request(http.MethodPost, `{"model":"mini","content":[{"type":"text","text":"waves"}],`+fields+`}`)
		require.Equal(t, http.StatusBadRequest, w.Code, fields)
	}
	w := request(http.MethodPost, `{"model":"mini","content":[{"type":"video_url"}],"duration":4,"resolution":"480p"}`)
	require.Equal(t, http.StatusBadRequest, w.Code)
	require.Zero(t, upstream.calls)
	response := `{"id":"video"}`
	upstream.call = func(*http.Request, int64) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(response))}, nil
	}
	w = request(http.MethodPost, `{"model":"mini","content":[{"type":"text","text":"waves"}],"duration":-1,"resolution":"480p"}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	for _, fields := range []string{``, `,"duration":0`, `,"duration":5,"resolution":"4K"`} {
		response = `{"status":"succeeded","content":{"video_url":"not-for-delivery"}` + fields + `}`
		w = request(http.MethodGet, "")
		require.Equal(t, http.StatusBadGateway, w.Code)
		require.NotContains(t, w.Body.String(), "not-for-delivery")
		require.Empty(t, bindings.billed)
	}
	id := service.SeedanceTaskKey("video")
	pending, err := h.gatewayService.LoadGrokVideoPendingBilling(t.Context(), id, 10, 20)
	require.NoError(t, err)
	require.NotNil(t, pending)
	require.Equal(t, -1, pending.VideoDurationSeconds)
	require.True(t, pending.SeedancePerSecond)
	require.Equal(t, "480p", pending.VideoResolution)
	c, _ := grokMediaSlotContext(t.Context(), false)
	key, _ := middleware.GetAPIKeyFromContext(c)
	subject, _ := middleware.GetAuthSubjectFromContext(c)
	_, err = prepareSeedanceCompletionBilling(t.Context(), h, key, subject, id, &service.OpenAIForwardResult{VideoDurationSeconds: 6, Usage: service.OpenAIUsage{OutputTokens: 42}})
	require.Error(t, err, "价卡移除后不能改为按 Token 收费")
	require.Empty(t, bindings.billed)
	key.Group.ModelPricing = []service.ChannelModelPricing{card}
	bill, err := prepareSeedanceCompletionBilling(t.Context(), h, key, subject, id, &service.OpenAIForwardResult{VideoDurationSeconds: 6})
	require.NoError(t, err)
	require.NotNil(t, bill)
	require.Len(t, bindings.billed, 1)
}
