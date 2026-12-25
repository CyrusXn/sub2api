//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCrossModelFallbackMatrix(t *testing.T) {
	ctx := context.Background()
	platforms := []string{PlatformOpenAI, PlatformAnthropic, PlatformGemini, PlatformGrok, PlatformDeepseek, PlatformKimi, PlatformZhipu, PlatformMiniMax}
	models := []string{"gpt-6.3-astra", "claude-sonnet-5-6", "gemini-4-neon", "grok-4.7", "deepseek-chat", "kimi-k2", "glm-4.5", "MiniMax-M2"}
	for i, from := range platforms {
		for j, to := range platforms {
			if i == j {
				continue
			}
			for _, path := range []string{"/v1/responses", "/v1/messages", "/v1/chat/completions", "/v1beta/models/" + models[i] + ":streamGenerateContent"} {
				t.Run(from+"-"+to+path, func(t *testing.T) {
					s, groups, repo := routingFixture()
					groups.groups = groups.groups[:2]
					repo.pool = repo.pool[:2]
					for n, idx := range []int{i, j} {
						groups.groups[n].Platform = platforms[idx]
						groups.groups[n].AllowMessagesDispatch = true
						repo.pool[n].Platform = platforms[idx]
						repo.pool[n].Credentials["model_mapping"] = map[string]any{models[idx]: models[idx]}
					}
					repo.pool[0].Schedulable = false
					p := &APIKeyRouting{Mode: "smart", Preference: "economy", RequiredModels: []string{models[i], models[j]}}
					key := &APIKey{UserID: 1, Routing: p}
					q := KeyRouteRequest{Path: path, Model: models[i], Cross: &CrossModelRequirements{InputBytes: 130}}
					_, err := s.ResolveKeyRoute(ctx, key, q)
					require.ErrorIs(t, err, errRouteEmpty)
					p.CrossModelFallback = true
					selected, err := s.ResolveKeyRoute(ctx, key, q)
					require.NoError(t, err)
					require.Equal(t, int64(2), *selected.GroupID)
					require.Equal(t, models[i], selected.RouteRequestedModel)
					require.Equal(t, models[j], selected.RouteTargetModel)
					require.Nil(t, key.Group)
					p.ExcludedGroupIDs = []int64{2}
					_, err = s.ResolveKeyRoute(ctx, key, q)
					require.ErrorIs(t, err, errRouteEmpty)
					p.ExcludedGroupIDs = nil
					p.RequiredModels = []string{models[i]}
					_, err = s.ResolveKeyRoute(ctx, key, q)
					require.ErrorIs(t, err, errRouteEmpty)
					p.RequiredModels = []string{models[j]}
					_, err = s.ResolveKeyRoute(ctx, key, q)
					require.ErrorIs(t, err, errRouteEmpty)
				})
			}
		}
	}
}
func TestCrossModelPriorityAndGuard(t *testing.T) {
	s, _, repo := routingFixture()
	ctx := context.Background()
	p := &APIKeyRouting{Mode: "manual", GroupIDs: []int64{3, 1, 2}, CrossModelFallback: true}
	key := &APIKey{UserID: 1, Routing: p}
	q := KeyRouteRequest{Model: "demo-b", Path: "/v1/responses", Cross: &CrossModelRequirements{InputBytes: 100}}
	check := func(id int64) {
		t.Helper()
		got, err := s.ResolveKeyRoute(ctx, key, q)
		if id == 0 {
			require.ErrorIs(t, err, errRouteEmpty)
			return
		}
		require.NoError(t, err)
		require.Equal(t, id, *got.GroupID)
	}
	check(2)
	q.SkipGroups = []int64{2}
	check(3)
	q.SkipGroups = []int64{2, 3}
	check(1)
	q.WebSocket = true
	check(0)
	q.WebSocket = false
	q.Cross.MaxOutput = 200000
	check(0)
	q.Cross.MaxOutput = 0
	q.Model = "absent"
	check(0)
	q.Model = "demo-b"
	q.SkipGroups = nil
	repo.pool[1].Schedulable = false
	s.router.until = time.Time{}
	check(3)
	repo.pool[1].Schedulable = true
	s.router.until = time.Time{}
	check(2)
}

func TestCrossModelAlternativeSkipsOnlyAccountsThatDoNotFit(t *testing.T) {
	s, groups, repo := routingFixture()
	groups.groups = groups.groups[:2]
	repo.pool = repo.pool[:3]
	groups.groups[0].Platform = PlatformOpenAI
	groups.groups[1].Platform = PlatformAnthropic
	repo.pool[0].Platform = PlatformOpenAI
	repo.pool[1].Platform = PlatformAnthropic
	repo.pool[2].Platform = PlatformAnthropic
	repo.pool[1].GroupIDs = []int64{2}
	repo.pool[2].GroupIDs = []int64{2}
	repo.pool[0].Credentials["model_mapping"] = map[string]any{"gpt-6.3-astra": "gpt-6.3-astra"}
	repo.pool[1].Credentials["model_mapping"] = map[string]any{"claude-sonnet-5-6": "claude-sonnet-5-6"}
	repo.pool[2].Credentials["model_mapping"] = map[string]any{"claude-sonnet-5-6": "claude-sonnet-5-6"}
	// 第一个候选的上下文窗口不足，第二个候选足够；不能因前一个不匹配就放弃整组扫描。
	repo.pool[0].SetUpstreamModelMetadataSnapshot(UpstreamModelMetadataSnapshot{
		Source: "test",
		Models: map[string]UpstreamModelMetadata{
			"gpt-6.3-astra": {ID: "gpt-6.3-astra", ContextWindow: 100},
		},
	})
	repo.pool[1].SetUpstreamModelMetadataSnapshot(UpstreamModelMetadataSnapshot{
		Source: "test",
		Models: map[string]UpstreamModelMetadata{
			"claude-sonnet-5-6": {ID: "claude-sonnet-5-6", ContextWindow: 100},
		},
	})
	repo.pool[2].SetUpstreamModelMetadataSnapshot(UpstreamModelMetadataSnapshot{
		Source: "test",
		Models: map[string]UpstreamModelMetadata{
			"claude-sonnet-5-6": {ID: "claude-sonnet-5-6", ContextWindow: 256 * 1024},
		},
	})
	repo.pool[0].Schedulable = false
	p := &APIKeyRouting{Mode: "smart", Preference: "balanced", CrossModelFallback: true, RequiredModels: []string{"gpt-6.3-astra", "claude-sonnet-5-6"}}
	key := &APIKey{UserID: 1, Routing: p}
	q := KeyRouteRequest{Path: "/v1/responses", Model: "gpt-6.3-astra", Cross: &CrossModelRequirements{InputBytes: 130}}
	got, err := s.ResolveKeyRoute(context.Background(), key, q)
	require.NoError(t, err)
	require.Equal(t, int64(2), *got.GroupID)
	ctx := got.WithRouteScheduling(t.Context())
	require.False(t, repo.pool[1].IsSchedulableForModelWithContext(ctx, got.RouteTargetModel))
	require.True(t, repo.pool[2].IsSchedulableForModelWithContext(ctx, got.RouteTargetModel))
	require.True(t, repo.pool[1].IsSchedulableForModelWithContext(key.WithRouteScheduling(t.Context()), got.RouteTargetModel))
}
