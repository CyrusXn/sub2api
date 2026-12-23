//go:build unit

package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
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
		accounts.pool = append(accounts.pool, Account{ID: id, GroupIDs: []int64{id}, Platform: PlatformOpenAI, Status: StatusActive, Type: AccountTypeAPIKey, Schedulable: true, Concurrency: 1, Credentials: map[string]any{"model_mapping": mapping}})
	}
	groups.groups[3].IsExclusive = true
	groups.groups[4].SubscriptionType = SubscriptionTypeSubscription
	groups.groups[5].Status = "disabled"
	s := &APIKeyService{userRepo: &visibilityUserRepo{user: &User{ID: 1}}, userSubRepo: &visibilitySubRepo{}, groupRepo: groups}
	s.ConfigureRouting(accounts, nil, nil, nil, nil, nil)
	return s, groups, accounts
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
	accounts.pool[0].Credentials = map[string]any{"model_mapping": map[string]any{"demo-*": "demo-*"}}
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
	r.rank(context.Background(), list, &APIKeyRouting{Preference: "economy"}, nil)
	require.Same(t, b, list[0])
	for _, unit := range []BillingMode{"", BillingModePerRequest} {
		a.cost, b.cost, b.priceUnit = 2, 1, unit
		r.rank(context.Background(), list, &APIKeyRouting{Preference: "economy"}, nil)
		require.Same(t, a, list[0])
	}
	loads := map[int64]*AccountLoadInfo{1: {CurrentConcurrency: 1, LoadRate: 100}}
	r.rank(context.Background(), list, &APIKeyRouting{Preference: "fast"}, loads)
	require.Same(t, b, list[0])
	require.False(t, routeHasCapacity(a.accounts, loads))
	require.True(t, routeHasCapacity(append(a.accounts, b.accounts...), loads))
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
