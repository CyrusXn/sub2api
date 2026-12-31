//go:build unit

package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/stretchr/testify/require"
)

type routingAccounts struct {
	AccountRepository
	pool []Account
}

func (r routingAccounts) ListSchedulable(context.Context) ([]Account, error) {
	var live []Account
	for _, a := range r.pool {
		if a.IsSchedulable() {
			live = append(live, a)
		}
	}
	return live, nil
}

func (r routingAccounts) ListActive(context.Context) ([]Account, error) {
	return append([]Account(nil), r.pool...), nil
}

type routingRates struct{ UserGroupRateRepository }

func (routingRates) GetByUserID(context.Context, int64) (map[int64]float64, error) {
	return map[int64]float64{2: 0}, nil
}

func routingFixture() (*APIKeyService, *visibilityGroupRepo, *routingAccounts) {
	groups := &visibilityGroupRepo{}
	accounts := &routingAccounts{}
	for i, rate := range []float64{.5, 1, 1.5, 0, 0, 0} {
		id := int64(i + 1)
		groups.groups = append(groups.groups, Group{ID: id, Status: StatusActive, Platform: PlatformOpenAI, RateMultiplier: rate})
		mapping := map[string]any{"demo-a": "demo-a"}
		if id == 2 {
			mapping["demo-b"] = "demo-b"
		}
		accounts.pool = append(accounts.pool, Account{ID: id, GroupIDs: []int64{id}, Platform: PlatformOpenAI, Status: StatusActive, Type: AccountTypeAPIKey, Schedulable: true, Concurrency: 1, Credentials: map[string]any{"api_key": "fixture", "model_mapping": mapping}})
	}
	groups.groups[3].IsExclusive = true
	groups.groups[4].SubscriptionType = SubscriptionTypeSubscription
	groups.groups[5].Status = "disabled"
	s := &APIKeyService{userRepo: &visibilityUserRepo{user: &User{ID: 1}}, userSubRepo: &visibilitySubRepo{}, groupRepo: groups}
	s.ConfigureRouting(accounts, nil, nil, nil, nil, nil)
	return s, groups, accounts
}

func TestKeyRoutingEmergencySwitch(t *testing.T) {
	ctx := context.Background()
	keys, groups, _ := routingFixture()
	repo := &panelRateLimitSettingRepo{}
	settings := NewSettingService(repo, nil)
	keys.routingSettings = settings
	key := &APIKey{UserID: 1, GroupID: &groups.groups[0].ID, Group: &groups.groups[0]}
	q := KeyRouteRequest{Model: "demo-a"}
	require.True(t, keys.KeyRoutingEnabled(ctx))
	require.NoError(t, settings.SetKeyRoutingEnabled(ctx, false))
	for _, p := range []*APIKeyRouting{{Mode: "manual", GroupIDs: []int64{1}}, {Mode: "smart", Preference: "economy", CrossModelFallback: true}} {
		key.Routing = p
		got, err := keys.ResolveKeyRoute(ctx, key, q)
		require.Nil(t, got)
		require.ErrorIs(t, err, ErrKeyRoutingPaused)
		_, err = keys.PreviewKeyRouting(ctx, 1, p)
		require.ErrorIs(t, err, ErrKeyRoutingPaused)
		_, err = keys.routeAnchor(ctx, 1, p)
		require.ErrorIs(t, err, ErrKeyRoutingPaused)
		require.Same(t, p, key.Routing)
	}
	require.NoError(t, settings.SetKeyRoutingEnabled(ctx, true))
	got, err := keys.ResolveKeyRoute(ctx, key, q)
	require.NoError(t, err)
	require.NotNil(t, got)
	repo.getValueErr = context.DeadlineExceeded
	keys.routingSettings = NewSettingService(repo, nil)
	require.False(t, keys.KeyRoutingEnabled(ctx))
	key.Routing = nil
	reads := repo.getValueCalls
	got, err = keys.ResolveKeyRoute(ctx, key, q)
	require.NoError(t, err)
	require.Same(t, key, got)
	require.Equal(t, reads, repo.getValueCalls)
}

func TestKeyRoutingSwitchRefreshAcrossInstances(t *testing.T) {
	ctx := context.Background()
	repo := &panelRateLimitSettingRepo{}
	admin := NewSettingService(repo, nil)
	keys := &APIKeyService{routingSettings: NewSettingService(repo, nil)}
	reload := func() bool {
		keys.routingSettings.keyRoutingSwitch.until = time.Time{}
		return keys.KeyRoutingEnabled(ctx)
	}
	require.True(t, reload())
	require.NoError(t, admin.SetKeyRoutingEnabled(ctx, false))
	require.False(t, reload())
	require.NoError(t, admin.SetKeyRoutingEnabled(ctx, true))
	require.True(t, reload())
	require.NoError(t, repo.Set(ctx, SettingKeyAPIKeyRoutingEnabled, "invalid"))
	require.False(t, reload())
}

func TestKeyRoutingSelectedGroupUsesOneBillingRecord(t *testing.T) {
	router, groups, accounts := routingFixture()
	const model = "gpt-5.1"
	groups.groups[0].RateMultiplier = 0.25
	groups.groups[1].RateMultiplier = 2.5
	accounts.pool[1].Credentials["model_mapping"] = map[string]any{model: model}

	key := &APIKey{
		ID: 700, UserID: 1, GroupID: i64p(1), Group: &groups.groups[0],
		Routing: &APIKeyRouting{Mode: "manual", GroupIDs: []int64{1, 2}},
	}
	routed, err := router.ResolveKeyRoute(context.Background(), key, KeyRouteRequest{
		Model: model, Path: "/v1/chat/completions",
	})
	require.NoError(t, err)
	require.Equal(t, int64(2), *routed.GroupID, "首选组缺少请求型号时应选第二组")
	require.Equal(t, 2.5, routed.Group.RateMultiplier)

	usageRepo := &openAIRecordUsageLogRepoStub{inserted: true}
	billingRepo := &openAIRecordUsageBillingRepoStub{result: &UsageBillingApplyResult{Applied: true}}
	userRepo := &openAIRecordUsageUserRepoStub{}
	subRepo := &openAIRecordUsageSubRepoStub{}
	billing := newOpenAIRecordUsageServiceWithBillingRepoForTest(usageRepo, billingRepo, userRepo, subRepo, nil)
	usage := OpenAIUsage{InputTokens: 120, OutputTokens: 30}
	err = billing.RecordUsage(context.Background(), &OpenAIRecordUsageInput{
		Result: &OpenAIForwardResult{RequestID: "key-route-billing-once", Model: model, Usage: usage},
		APIKey: routed,
		User:   &User{ID: 1, Balance: 100},
		Account: &Account{
			ID: accounts.pool[1].ID, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		},
	})
	require.NoError(t, err)
	require.Equal(t, 1, usageRepo.calls)
	require.Equal(t, 1, billingRepo.calls)
	require.NotNil(t, usageRepo.lastLog)
	require.Equal(t, int64(2), *usageRepo.lastLog.GroupID)
	require.Equal(t, 2.5, usageRepo.lastLog.RateMultiplier)
	require.NotNil(t, billingRepo.lastCmd)
	require.Equal(t, int64(2), billingRepo.lastCmd.AccountID)
	require.Equal(t, model, billingRepo.lastCmd.Model)
	want := expectedOpenAICost(t, billing, model, usage, 2.5)
	require.Greater(t, want.ActualCost, 0.0)
	require.InDelta(t, want.ActualCost, usageRepo.lastLog.ActualCost, 1e-12)
	require.InDelta(t, want.ActualCost, billingRepo.lastCmd.BalanceCost, 1e-8)
}

func TestKeyRoutingFilters(t *testing.T) {
	zero, one, half := 0., 1., .5
	fallback, private := int64(1), int64(4)
	for _, tt := range []struct {
		name    string
		rule    APIKeyRouting
		ids     []int64
		invalid bool
	}{
		{"default", APIKeyRouting{}, []int64{1, 2, 3}, false},
		{"require_all", APIKeyRouting{RequiredModels: []string{"demo-a", "demo-b"}}, []int64{2}, false},
		{"missing_model", APIKeyRouting{RequiredModels: []string{"unknown"}}, []int64{}, false},
		{"exclude", APIKeyRouting{ExcludedGroupIDs: []int64{2}}, []int64{1, 3}, false},
		{"min", APIKeyRouting{MinRate: &one}, []int64{2, 3}, false},
		{"max", APIKeyRouting{MaxRate: &one}, []int64{1, 2}, false},
		{"inclusive", APIKeyRouting{MinRate: &one, MaxRate: &one}, []int64{2}, false},
		{"zero", APIKeyRouting{MaxRate: &zero}, []int64{}, false},
		{"fallback_last", APIKeyRouting{FallbackGroupID: &fallback}, []int64{2, 3, 1}, false},
		{"fallback_only", APIKeyRouting{FallbackGroupID: &fallback, ExcludedGroupIDs: []int64{2, 3}}, []int64{1}, false},
		{"fallback_filtered", APIKeyRouting{MinRate: &one, FallbackGroupID: &fallback}, []int64{2, 3}, false},
		{"private_fallback", APIKeyRouting{FallbackGroupID: &private}, nil, true},
		{"private_excluded", APIKeyRouting{ExcludedGroupIDs: []int64{4}}, nil, true},
		{"unknown_provider", APIKeyRouting{Providers: []string{"unknown"}}, nil, true},
		{"duplicate_provider", APIKeyRouting{Providers: []string{"other", "other"}}, nil, true},
		{"blocked_fallback", APIKeyRouting{ExcludedGroupIDs: []int64{1}, FallbackGroupID: &fallback}, nil, true},
		{"range", APIKeyRouting{MinRate: &one, MaxRate: &half}, nil, true},
		{"wildcard", APIKeyRouting{RequiredModels: []string{"*"}}, nil, true},
		{"duplicate", APIKeyRouting{RequiredModels: []string{"demo-a", "demo-a"}}, nil, true},
		{"mixed", APIKeyRouting{GroupIDs: []int64{1}}, nil, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, _, _ := routingFixture()
			p := tt.rule
			p.Mode = "smart"
			p.Preference = "balanced"
			got, err := s.PreviewKeyRouting(context.Background(), 1, &p)
			if tt.invalid {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.ids, got.GroupIDs)
			require.Equal(t, []string{"demo-a", "demo-b"}, got.Models)
			id, err := s.routeAnchor(context.Background(), 1, &p)
			if len(tt.ids) == 0 {
				require.ErrorIs(t, err, errRouteEmpty)
			} else {
				require.NoError(t, err)
				require.Equal(t, tt.ids[0], *id)
			}
		})
	}
}

func TestKeyRoutingIndependentPlatforms(t *testing.T) {
	platforms := append(domain.ConcretePlatformIDs(), PlatformComposite)
	for _, platform := range platforms {
		t.Run(platform, func(t *testing.T) {
			s, groups, accounts := routingFixture()
			groups.groups[0].Platform = platform
			accounts.pool[0].Platform = platform
			if platform == PlatformComposite {
				accounts.pool[0].Platform = PlatformOpenAI
			}
			// 同类平台放在一起，防止仅通过旧的国产 / 其他归类筛选。
			peer := PlatformMiniMax
			if platform == peer {
				peer = PlatformDeepseek
			}
			groups.groups[1].Platform, accounts.pool[1].Platform = peer, peer
			p := &APIKeyRouting{Mode: "smart", Preference: "balanced", Providers: []string{platform}}
			preview, err := s.PreviewKeyRouting(t.Context(), 1, p)
			require.NoError(t, err)
			want := []int64{1}
			if platform == PlatformOpenAI {
				want = append(want, 3)
			}
			require.Equal(t, want, preview.GroupIDs)
			key := &APIKey{UserID: 1, Routing: p}
			selected, err := s.ResolveKeyRoute(t.Context(), key, KeyRouteRequest{Model: "demo-a", Path: "/v1/chat/completions"})
			require.NoError(t, err)
			require.Equal(t, int64(1), *selected.GroupID)
			p.Providers = []string{platform, platform}
			require.ErrorIs(t, validateKeyRoute(p), errRouteInvalid)
		})
	}
}

func TestKeyRoutingLegacyPlatformFilters(t *testing.T) {
	for _, provider := range []string{"domestic", "other"} {
		t.Run(provider, func(t *testing.T) {
			s, groups, accounts := routingFixture()
			platforms := []string{PlatformDeepseek, PlatformMiniMax, PlatformOpenAI}
			if provider == "other" {
				platforms = []string{PlatformGemini, PlatformGrok, PlatformOpenAI}
			}
			for i, platform := range platforms {
				groups.groups[i].Platform, accounts.pool[i].Platform = platform, platform
			}
			p := &APIKeyRouting{Mode: "smart", Preference: "balanced", Providers: []string{provider}}
			preview, err := s.PreviewKeyRouting(t.Context(), 1, p)
			require.NoError(t, err)
			require.Equal(t, []int64{1, 2}, preview.GroupIDs)
		})
	}
}

func TestKeyRoutingCrossModelPlatformFilters(t *testing.T) {
	s, groups, accounts := routingFixture()
	groups.groups[0].Platform, accounts.pool[0].Platform = PlatformDeepseek, PlatformDeepseek
	groups.groups[1].Platform, accounts.pool[1].Platform = PlatformMiniMax, PlatformMiniMax
	accounts.pool[0].Credentials["model_mapping"] = map[string]any{"deepseek-chat": "deepseek-chat"}
	accounts.pool[1].Credentials["model_mapping"] = map[string]any{"MiniMax-M2": "MiniMax-M2"}
	accounts.pool[0].Schedulable = false
	p := &APIKeyRouting{Mode: "smart", Preference: "balanced", Providers: []string{PlatformDeepseek}, CrossModelFallback: true}
	key := &APIKey{UserID: 1, Routing: p}
	q := KeyRouteRequest{Model: "deepseek-chat", Path: "/v1/chat/completions", Cross: &CrossModelRequirements{InputBytes: 100}}
	_, err := s.ResolveKeyRoute(t.Context(), key, q)
	require.ErrorIs(t, err, errRouteEmpty)
	p.Providers = []string{PlatformDeepseek, PlatformMiniMax}
	selected, err := s.ResolveKeyRoute(t.Context(), key, q)
	require.NoError(t, err)
	require.Equal(t, int64(2), *selected.GroupID)
	require.Equal(t, "MiniMax-M2", selected.RouteTargetModel)
	// 原模型未在所选平台声明时，不因其他平台存在同名模型而触发扣费。
	p.Providers = []string{PlatformMiniMax}
	_, err = s.ResolveKeyRoute(t.Context(), key, q)
	require.ErrorIs(t, err, errRouteEmpty)
}

func TestKeyRoutingMissingUpstreamCredentials(t *testing.T) {
	ctx := context.Background()
	for _, pref := range []string{"economy", "balanced", "fast"} {
		t.Run(pref, func(t *testing.T) {
			s, _, accounts := routingFixture()
			delete(accounts.pool[0].Credentials, "api_key")
			accounts.pool[1].Credentials["api_key"] = " \t"
			policy := &APIKeyRouting{Mode: "smart", Preference: pref}
			key := &APIKey{UserID: 1, Routing: policy}
			q := KeyRouteRequest{Model: "demo-a", Path: "/v1/chat/completions"}
			got, err := s.ResolveKeyRoute(ctx, key, q)
			require.NoError(t, err)
			require.Equal(t, int64(3), *got.GroupID)
			policy.RequiredModels = []string{"demo-b"}
			preview, err := s.PreviewKeyRouting(ctx, 1, policy)
			require.NoError(t, err)
			require.True(t, preview.DirectoryOnly)
			require.Contains(t, preview.Models, "demo-b")
			_, err = s.ResolveKeyRoute(ctx, key, q)
			require.ErrorIs(t, err, errRouteEmpty)
		})
	}
}

func TestKeyRoutingOpenAISchedulerCredentialAdmission(t *testing.T) {
	ctx := context.Background()
	routed := WithKeyRouteScheduling(ctx)
	parentID := int64(10)
	for _, tc := range []struct {
		name   string
		kind   string
		parent *int64
		secret string
		want   bool
	}{
		{name: "empty", kind: AccountTypeAPIKey},
		{name: "whitespace", kind: AccountTypeAPIKey, secret: " \t"},
		{name: "configured", kind: AccountTypeAPIKey, secret: "fixture", want: true},
		{name: "oauth", kind: AccountTypeOAuth, want: true},
		{name: "shadow", kind: AccountTypeOAuth, parent: &parentID, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &Account{ID: 11, Platform: PlatformOpenAI, Type: tc.kind, Status: StatusActive, Schedulable: true, ParentAccountID: tc.parent, Credentials: map[string]any{"api_key": tc.secret}}
			const model = "gpt-5.4"
			require.True(t, a.IsSchedulableForModelWithContext(ctx, model), "旧版密钥不受空凭据选路准入影响")
			require.Equal(t, tc.want, a.IsSchedulableForModelWithContext(routed, model))
			if tc.parent != nil {
				return // 母账号健康由 OpenAI 调度器另行判断。
			}
			scheduler := defaultOpenAIAccountScheduler{}
			ok, reason := scheduler.isAccountRequestCompatibleReason(routed, a, OpenAIAccountScheduleRequest{RequestedModel: model})
			require.Equal(t, tc.want, ok)
			legacyReason := openAICompatibleAccountEligibilityFailureReasonBeforeProfit(routed, a, PlatformOpenAI, model, false, "")
			require.Equal(t, tc.want, legacyReason == "")
			if !tc.want {
				require.Equal(t, "missing_upstream_credential", reason)
				require.Equal(t, reason, legacyReason)
			}
		})
	}
}

func TestKeyRoutingOpenAIMixedPool(t *testing.T) {
	for _, mode := range []string{"legacy", "batch", "advanced"} {
		t.Run(mode, func(t *testing.T) {
			resetOpenAIAdvancedSchedulerSettingCacheForTest()
			t.Cleanup(resetOpenAIAdvancedSchedulerSettingCacheForTest)
			if mode == "advanced" {
				EnableOpenAIAdvancedSchedulerStickyWeightedForTest(t)
			}
			ctx := WithKeyRouteScheduling(context.Background())
			group := int64(1)
			const model = "gpt-6.3-astra"
			placeholder := Account{ID: 1, GroupIDs: []int64{group}, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 1, Credentials: map[string]any{"model_mapping": map[string]any{model: model}}}
			ready := placeholder
			ready.ID, ready.Priority = 2, 5
			ready.Credentials = map[string]any{"api_key": "fixture", "model_mapping": map[string]any{model: model}}
			cfg := newSchedulerTestSubscriptionPriorityConfig()
			cfg.Gateway.Scheduling.LoadBatchEnabled = mode != "legacy"
			svc := &OpenAIGatewayService{
				accountRepo: schedulerTestOpenAIAccountRepo{accounts: []Account{placeholder, ready}},
				cache:       &schedulerTestGatewayCache{}, cfg: cfg,
				concurrencyService: NewConcurrencyService(schedulerTestConcurrencyCache{}),
			}
			require.Equal(t, mode == "advanced", svc.isOpenAIAdvancedSchedulerEnabled(ctx))
			selected, _, err := svc.SelectAccountWithScheduler(ctx, &group, "", "", model, nil, OpenAIUpstreamTransportAny, false)
			require.NoError(t, err)
			require.Equal(t, ready.ID, selected.Account.ID)
			if selected.ReleaseFunc != nil {
				selected.ReleaseFunc()
			}
		})
	}
}

func TestKeyRoutingDirectoryIsNotCapacity(t *testing.T) {
	ctx := context.Background()
	s, groups, accounts := routingFixture()
	for i := range accounts.pool {
		accounts.pool[i].Schedulable = false
	}
	groups.groups[0].Platform, accounts.pool[0].Platform = PlatformAnthropic, PlatformAnthropic
	groups.groups[1].ModelAllowlist = GroupModelAllowlist{Enabled: true, Models: []string{"demo-b"}}
	accounts.pool[3].Credentials = map[string]any{"model_mapping": map[string]any{"private-model": "private-model"}}
	p := &APIKeyRouting{Mode: "smart", Preference: "balanced", Providers: []string{"openai"}, RequiredModels: []string{"demo-b"}}
	got, err := s.PreviewKeyRouting(ctx, 1, p)
	require.NoError(t, err)
	require.True(t, got.DirectoryOnly)
	require.Equal(t, []int64{2}, got.GroupIDs)
	require.Equal(t, map[int64][]string{2: {"demo-b"}, 3: {"demo-a"}}, got.ModelsByGroup)
	id, err := s.routeAnchor(ctx, 1, p)
	require.NoError(t, err)
	require.Equal(t, int64(2), *id)
	key := &APIKey{UserID: 1, Routing: p}
	_, err = s.ResolveKeyRoute(ctx, key, KeyRouteRequest{Model: "demo-b"})
	require.ErrorIs(t, err, errRouteEmpty)
	p.RequiredModels = nil
	accounts.pool[0].Schedulable, accounts.pool[2].Schedulable = true, true
	s.router.until = time.Time{}
	got, err = s.PreviewKeyRouting(ctx, 1, p)
	require.NoError(t, err)
	require.False(t, got.DirectoryOnly)
	require.Equal(t, []int64{3}, got.GroupIDs)
	require.Equal(t, []string{"demo-a", "demo-b"}, got.Models)
	for _, providers := range [][]string{{"openai"}, {"openai", "anthropic"}, nil} {
		p.Providers = providers
		chosen, e := s.ResolveKeyRoute(ctx, key, KeyRouteRequest{Model: "demo-a"})
		require.NoError(t, e)
		if len(providers) == 1 {
			require.Equal(t, int64(3), *chosen.GroupID)
		} else {
			require.Equal(t, int64(1), *chosen.GroupID)
		}
	}
	p.Providers = []string{"openai"}
	p.FallbackGroupID = &groups.groups[0].ID
	_, err = s.routeAnchor(ctx, 1, p)
	require.ErrorIs(t, err, ErrGroupNotAllowed)
	p.FallbackGroupID = nil
	s.userRepo.(*visibilityUserRepo).user = &User{ID: 1, RestrictPublicGroups: true, AllowedGroups: []int64{4}}
	got, err = s.PreviewKeyRouting(ctx, 1, p)
	require.NoError(t, err)
	require.Equal(t, []string{"private-model"}, got.Models)
	require.Equal(t, []int64{4}, got.GroupIDs)
}

type routeLifecycleGroups struct{ *visibilityGroupRepo }

func (r routeLifecycleGroups) GetByID(_ context.Context, id int64) (*Group, error) {
	return &r.groups[id-1], nil
}

func TestKeyRoutingLifecycle(t *testing.T) {
	s, groups, _ := routingFixture()
	s.groupRepo = routeLifecycleGroups{groups}
	s.cfg = &config.Config{}
	repo, _ := newCreateLimitStubs()
	s.apiKeyRepo = repo
	ctx := context.Background()
	p := &APIKeyRouting{Mode: "manual", GroupIDs: []int64{3, 1}}
	key, err := s.Create(ctx, 1, CreateAPIKeyRequest{Name: "fixture", Routing: p})
	require.NoError(t, err)
	require.Len(t, repo.created, 1)
	require.Equal(t, p, repo.created[0].Routing)
	require.Equal(t, int64(3), *key.GroupID)
	updates := &updateFieldsAPIKeyRepoStub{key: key}
	s.apiKeyRepo = updates
	name := "renamed"
	key, err = s.Update(ctx, key.ID, 1, UpdateAPIKeyRequest{Name: &name})
	require.NoError(t, err)
	require.Equal(t, p, key.Routing)
	require.False(t, updates.updateFields[0].GroupID)
	p = &APIKeyRouting{Mode: "smart", Preference: "economy", RequiredModels: []string{"demo-b"}}
	key, err = s.Update(ctx, key.ID, 1, UpdateAPIKeyRequest{Routing: p})
	require.NoError(t, err)
	require.Equal(t, p, key.Routing)
	require.Equal(t, int64(2), *key.GroupID)
	require.True(t, updates.updateFields[1].GroupID)
	updates.key = key
	key, err = s.Update(ctx, key.ID, 1, UpdateAPIKeyRequest{GroupID: &groups.groups[0].ID})
	require.NoError(t, err)
	require.Nil(t, key.Routing)
	require.Equal(t, int64(1), *key.GroupID)
}

func TestKeyRoutingPausedLifecycle(t *testing.T) {
	s, groups, _ := routingFixture()
	s.groupRepo = routeLifecycleGroups{groups}
	s.cfg = &config.Config{}
	s.routingSettings = NewSettingService(&panelRateLimitSettingRepo{}, nil)
	repo, _ := newCreateLimitStubs()
	s.apiKeyRepo = repo
	ctx := context.Background()
	require.NoError(t, s.routingSettings.SetKeyRoutingEnabled(ctx, false))
	p := &APIKeyRouting{Mode: "manual", GroupIDs: []int64{1, 2}}
	_, err := s.Create(ctx, 1, CreateAPIKeyRequest{Name: "routed", Routing: p, GroupID: &groups.groups[0].ID})
	require.ErrorIs(t, err, ErrKeyRoutingPaused)
	require.Empty(t, repo.created)
	key, err := s.Create(ctx, 1, CreateAPIKeyRequest{Name: "single", GroupID: &groups.groups[0].ID})
	require.NoError(t, err)
	require.Nil(t, key.Routing)
	updates := &updateFieldsAPIKeyRepoStub{key: key}
	s.apiKeyRepo = updates
	_, err = s.Update(ctx, key.ID, 1, UpdateAPIKeyRequest{Routing: p})
	require.ErrorIs(t, err, ErrKeyRoutingPaused)
	require.Empty(t, updates.updateFields)
	key.Routing = p
	name := "renamed"
	updated, err := s.Update(ctx, key.ID, 1, UpdateAPIKeyRequest{Name: &name})
	require.NoError(t, err)
	require.Equal(t, p, updated.Routing)
	require.False(t, updates.updateFields[0].GroupID)
}

func TestKeyRoutingProtocolAndCatalog(t *testing.T) {
	s, groups, accounts := routingFixture()
	ctx := context.Background()
	key := &APIKey{UserID: 1, Routing: &APIKeyRouting{Mode: "manual", GroupIDs: []int64{1, 2}}}
	q := KeyRouteRequest{Model: "demo-a"}
	resolve := func(want int64) {
		t.Helper()
		selected, err := s.ResolveKeyRoute(ctx, key, q)
		require.NoError(t, err)
		require.Equal(t, want, *selected.GroupID)
	}
	g := &groups.groups[0]
	g.ClaudeCodeOnly = true
	resolve(2)
	q.ClaudeCode = true
	resolve(1)
	g.ClaudeCodeOnly = false
	q.Path = "/v1/messages"
	groups.groups[1].AllowMessagesDispatch = true
	resolve(2)
	q.Path = "/v1/images/generations"
	g.AllowImageGeneration = true
	g.ImageRateIndependent = true
	g.ImageRateMultiplier = 2
	groups.groups[1].AllowImageGeneration = true
	maxRate := 1.
	key.Routing = &APIKeyRouting{Mode: "smart", Preference: "economy", MaxRate: &maxRate}
	resolve(2)
	q.Path = "/v1/chat/completions"
	resolve(1)
	accounts.pool[0].Credentials = map[string]any{"api_key": "fixture", "model_mapping": map[string]any{"demo-*": "demo-*"}}
	s.router.until = time.Time{}
	resolve(2)
	g.ModelAllowlist = GroupModelAllowlist{Enabled: true, Models: []string{"demo-a"}}
	resolve(1)
	q.Model = "demo-unlisted"
	_, err := s.ResolveKeyRoute(ctx, key, q)
	require.ErrorIs(t, err, errRouteEmpty)
}

func TestKeyRoutingPriceAndAdmission(t *testing.T) {
	s, groups, accounts := routingFixture()
	s.router.pricing = NewModelPricingResolver(nil, NewBillingService(&config.Config{}, nil))
	s.router.openAI = &OpenAIGatewayService{cfg: &config.Config{}}
	ctx := context.Background()
	key := &APIKey{UserID: 1, Routing: &APIKeyRouting{Mode: "smart", Preference: "economy"}}
	q := KeyRouteRequest{Model: "demo-a", Path: "/v1/chat/completions"}
	for i, price := range []float64{10e-6, 1e-6, 5e-6} {
		groups.groups[i].ModelPricing = []ChannelModelPricing{{Models: []string{q.Model}, BillingMode: BillingModeToken, InputPrice: &price, OutputPrice: &price}}
	}
	resolve := func(want int64) {
		t.Helper()
		selected, err := s.ResolveKeyRoute(ctx, key, q)
		require.NoError(t, err)
		require.Equal(t, want, *selected.GroupID)
	}
	resolve(2)
	key.Routing = &APIKeyRouting{Mode: "manual", GroupIDs: []int64{1, 2}}
	resolve(1)
	groups.groups[0].ProfitControlEnabled = true
	resolve(2)
	upstream := .6
	accounts.pool[0].RateMultiplier = &upstream
	s.router.until = time.Time{}
	resolve(2)
	upstream = .5
	resolve(1)
	groups.groups[0].ProfitMinMargin = .1
	resolve(2)
}
func TestKeyRoutingManualAndPermissions(t *testing.T) {
	s, groups, accounts := routingFixture()
	ctx := context.Background()
	for _, p := range []APIKeyRouting{{Mode: "manual"}, {Mode: "manual", GroupIDs: []int64{1, 1}}, {Mode: "manual", GroupIDs: []int64{0}}, {Mode: "manual", GroupIDs: []int64{1, 4}}, {Mode: "manual", GroupIDs: []int64{5}}, {Mode: "manual", GroupIDs: []int64{6}}, {Mode: "smart", Preference: "unknown"}} {
		_, err := s.routeAnchor(ctx, 1, &p)
		require.Error(t, err)
	}
	p := &APIKeyRouting{Mode: "manual", GroupIDs: []int64{3, 2, 1}}
	id, err := s.routeAnchor(ctx, 1, p)
	require.NoError(t, err)
	require.Equal(t, int64(3), *id)
	key := &APIKey{GroupID: id, Group: &groups.groups[2], UserID: 1, Routing: p}
	resolve := func(model string) int64 {
		got, e := s.ResolveKeyRoute(ctx, key, KeyRouteRequest{Model: model})
		require.NoError(t, e)
		require.Equal(t, int64(3), *key.GroupID)
		require.Nil(t, got.Group.FallbackGroupID)
		return *got.GroupID
	}
	groups.groups[2].FallbackGroupID = &groups.groups[3].ID
	require.Equal(t, int64(3), resolve("demo-a"))
	require.Equal(t, int64(2), resolve("demo-b"))
	groups.groups[2].ModelAllowlist = GroupModelAllowlist{Enabled: true, Models: []string{"demo-b"}}
	require.Equal(t, int64(2), resolve("demo-a"))
	groups.groups[1].IsExclusive = true
	require.Equal(t, int64(1), resolve("demo-a"))
	until := time.Now().Add(time.Hour)
	accounts.pool[0].RateLimitResetAt = &until
	s.router.until = time.Time{}
	_, err = s.ResolveKeyRoute(ctx, key, KeyRouteRequest{Model: "demo-a"})
	require.ErrorIs(t, err, errRouteEmpty)
	key.Routing = nil
	legacy, err := s.ResolveKeyRoute(ctx, key, KeyRouteRequest{Model: "other"})
	require.NoError(t, err)
	require.Same(t, key, legacy)
}
func TestKeyRoutingHealthAndRanking(t *testing.T) {
	now := time.Now()
	health := PublicGroupMonitorPoint{CheckedAt: now, Status: MonitorStatusOperational, ResultText: "21"}
	quiz := []PublicGroupMonitorPoint{health}
	card := PublicGroupMonitorCard{Health: &health, Quiz: &quiz}
	require.Zero(t, routeHealth(card, now))
	quiz[0].ResultText = "wrong"
	require.Equal(t, 1., routeHealth(card, now))
	quiz[0].CheckedAt = now.Add(-25 * time.Hour)
	require.Zero(t, routeHealth(card, now))
	health.Status = MonitorStatusError
	require.Equal(t, 1., routeHealth(card, now))
	health.CheckedAt = now.Add(-16 * time.Minute)
	require.Equal(t, .35, routeHealth(card, now))
	s, _, _ := routingFixture()
	r := s.router
	r.monitor = &ChannelMonitorV2Service{}
	r.healthUntil = now.Add(time.Minute)
	r.health = map[int64]float64{1: 1, 2: .3, 3: 0}
	for pref, want := range map[string]int64{"economy": 1, "balanced": 2, "fast": 3} {
		t.Run(pref, func(t *testing.T) {
			got, e := s.ResolveKeyRoute(context.Background(), &APIKey{Routing: &APIKeyRouting{Mode: "smart", Preference: pref}, UserID: 1}, KeyRouteRequest{Model: "demo-a"})
			require.NoError(t, e)
			require.Equal(t, want, *got.GroupID)
		})
	}
	s.userGroupRateRepo = routingRates{}
	zero := 0.
	preview, e := s.PreviewKeyRouting(context.Background(), 1, &APIKeyRouting{Mode: "smart", Preference: "fast", MaxRate: &zero})
	require.NoError(t, e)
	require.Equal(t, []int64{2}, preview.GroupIDs)
	r.health = nil
	a := &routeCandidate{group: &Group{ID: 1}, accounts: []*Account{{ID: 1, Concurrency: 1}}, cost: 2, rate: 1, priceUnit: BillingModeToken}
	b := &routeCandidate{group: &Group{ID: 2}, accounts: []*Account{{ID: 2}}, cost: 1, rate: 2, priceUnit: BillingModeToken}
	list := []*routeCandidate{a, b}
	r.rank(context.Background(), list, &APIKeyRouting{Preference: "economy"}, nil, "demo-a")
	require.Same(t, b, list[0])
	for _, unit := range []BillingMode{"", BillingModePerRequest} {
		a.cost, b.cost, b.priceUnit = 2, 1, unit
		r.rank(context.Background(), list, &APIKeyRouting{Preference: "economy"}, nil, "demo-a")
		require.Same(t, a, list[0])
	}
	loads := map[int64]*AccountLoadInfo{1: {CurrentConcurrency: 1, LoadRate: 100}}
	r.rank(context.Background(), list, &APIKeyRouting{Preference: "fast"}, loads, "demo-a")
	require.Same(t, b, list[0])
	require.False(t, routeHasCapacity(a.accounts, loads))
	require.True(t, routeHasCapacity(append(a.accounts, b.accounts...), loads))
}

type routeHistoryFixture struct {
	UsageLogRepository
	reads int
	err   error
}

func (h *routeHistoryFixture) RecentRoutePerformance(context.Context, time.Time) (map[RouteSampleKey]RoutePerformance, error) {
	h.reads++
	return map[RouteSampleKey]RoutePerformance{
		{1, "demo-a"}: {FirstTokenMS: 57393},
		{2, "demo-a"}: {FirstTokenMS: 3000},
		{3, "demo-a"}: {FirstTokenMS: 200, FailureRate: .8},
		{1, "demo-b"}: {FirstTokenMS: 100},
	}, h.err
}

func TestKeyRoutingFastRecentPerformance(t *testing.T) {
	s, _, _ := routingFixture()
	h := &routeHistoryFixture{}
	s.router.gateway = &GatewayService{usageLogRepo: h}
	choose := func(p *APIKeyRouting, want int64) {
		t.Helper()
		got, err := s.ResolveKeyRoute(context.Background(), &APIKey{Routing: p, UserID: 1}, KeyRouteRequest{Model: "demo-a"})
		require.NoError(t, err)
		require.Equal(t, want, *got.GroupID)
	}
	choose(&APIKeyRouting{Mode: "manual", GroupIDs: []int64{1, 2}}, 1)
	choose(&APIKeyRouting{Mode: "smart", Preference: "economy"}, 1)
	require.Zero(t, h.reads)
	choose(&APIKeyRouting{Mode: "smart", Preference: "fast"}, 2)
	choose(&APIKeyRouting{Mode: "smart", Preference: "fast", ExcludedGroupIDs: []int64{2}}, 3)
	require.Equal(t, 1, h.reads)
	s.router.historyUntil = time.Time{}
	h.err = context.DeadlineExceeded
	choose(&APIKeyRouting{Mode: "smart", Preference: "fast"}, 1)
	require.Equal(t, 2, h.reads)
}

func TestKeyRoutingAuthSnapshot(t *testing.T) {
	s, _, _ := routingFixture()
	key := &APIKey{ID: 1, User: &User{ID: 1}, Routing: &APIKeyRouting{Mode: "manual", GroupIDs: []int64{3, 1}}}
	snap := s.snapshotFromAPIKey(context.Background(), key)
	raw, e := json.Marshal(snap)
	require.NoError(t, e)
	var stored APIKeyAuthSnapshot
	require.NoError(t, json.Unmarshal(raw, &stored))
	require.Equal(t, key.Routing, s.snapshotToAPIKey("", &stored).Routing)
}
