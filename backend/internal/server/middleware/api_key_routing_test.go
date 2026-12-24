//go:build unit

package middleware

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type routeTestUser struct {
	service.UserRepository
	user *service.User
}

func (r routeTestUser) GetByID(context.Context, int64) (*service.User, error) { return r.user, nil }

type routeTestGroups struct {
	service.GroupRepository
	groups []service.Group
}

func (r routeTestGroups) ListActive(context.Context) ([]service.Group, error) { return r.groups, nil }

type routeTestSubs struct {
	service.UserSubscriptionRepository
	active []service.UserSubscription
}

func (r routeTestSubs) ListActiveByUserID(context.Context, int64) ([]service.UserSubscription, error) {
	return r.active, nil
}

type routeTestAccounts struct {
	service.AccountRepository
	pool  []service.Account
	stale bool
}

func (r routeTestAccounts) ListSchedulable(context.Context) ([]service.Account, error) {
	return append([]service.Account(nil), r.pool...), nil
}
func (r routeTestAccounts) ListModelAvailabilityCandidates(_ context.Context, group *int64, _ []string, _ bool) ([]service.Account, error) {
	if r.stale && *group == 1 {
		return nil, nil
	}
	return r.pool, nil
}

type routeTestLoads struct {
	service.ConcurrencyCache
	busy bool
}

func (r routeTestLoads) GetAccountsLoadBatch(context.Context, []service.AccountWithConcurrency) (map[int64]*service.AccountLoadInfo, error) {
	if r.busy {
		return map[int64]*service.AccountLoadInfo{1: {CurrentConcurrency: 1, LoadRate: 100}}, nil
	}
	return nil, nil
}

func TestKeyRoutingGatewayRequests(t *testing.T) {
	gin.SetMode(gin.TestMode)
	manual := service.APIKeyRouting{Mode: "manual", GroupIDs: []int64{1, 2, 3}}
	smart := func(pref string) service.APIKeyRouting { return service.APIKeyRouting{Mode: "smart", Preference: pref} }
	fallback := int64(2)
	last := smart("economy")
	last.FallbackGroupID = &fallback
	blocked := smart("fast")
	blocked.ExcludedGroupIDs = []int64{2}
	bounded := smart("economy")
	two := 2.
	bounded.MinRate, bounded.MaxRate = &two, &two
	required := smart("fast")
	required.RequiredModels = []string{"shared", "second"}
	const chat = "/v1/chat/completions"
	const body = `{"model":"shared","messages":[]}`
	for _, tc := range []struct {
		name, path, body string
		policy           service.APIKeyRouting
		want             int64
		status           int
	}{
		{"first", chat, body, manual, 1, 200},
		{"reordered", chat, body, service.APIKeyRouting{Mode: "manual", GroupIDs: []int64{2, 1}}, 2, 200},
		{"missing_model", chat, `{"model":"second"}`, manual, 2, 200},
		{"disabled", chat, body, manual, 2, 200},
		{"missing_upstream_key", chat, body, manual, 2, 200},
		{"no_upstream_key", chat, body, service.APIKeyRouting{Mode: "manual", GroupIDs: []int64{1}}, 0, 503},
		{"busy", chat, body, manual, 2, 200},
		{"busy_with_spare", chat, body, manual, 1, 200},
		{"all_busy", chat, body, service.APIKeyRouting{Mode: "manual", GroupIDs: []int64{1}}, 0, 503},
		{"stale_snapshot", chat, body, manual, 2, 200},
		{"economy", chat, body, smart("economy"), 2, 200},
		{"balanced", "/v1/responses", body, smart("balanced"), 2, 200},
		{"fast", chat, body, smart("fast"), 2, 200},
		{"excluded", chat, body, blocked, 1, 200},
		{"range_inclusive", chat, body, bounded, 1, 200},
		{"range_no_match", chat, `{"model":"second"}`, bounded, 0, 503},
		{"required_models", chat, body, required, 2, 200},
		{"excluded_only_match", chat, `{"model":"second"}`, blocked, 0, 503},
		{"fallback_last", chat, body, last, 1, 200},
		{"fallback_only", chat, `{"model":"second"}`, last, 2, 200},
		{"no_match", chat, `{"model":"absent"}`, manual, 0, 503},
		{"ambiguous", chat, `{"model":"shared","model":"second"}`, manual, 0, 400},
		{"missing", chat, `{}`, manual, 0, 400},
		{"messages", "/v1/messages", body, manual, 1, 200},
		{"gemini", "/v1beta/models/shared:generateContent", `{"contents":[]}`, manual, 3, 200},
		{"catalog", "/v1/models", "", manual, 1, 200},
		{"catalog_ignores_empty_upstream_key", "/v1/models", "", manual, 1, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{RunMode: config.RunModeStandard}
			cfg.Gateway.Scheduling.DbFallbackEnabled = true
			user := &service.User{ID: 7, Role: service.RoleUser, Status: service.StatusActive, Balance: 10}
			groups := routeTestGroups{}
			accounts := routeTestAccounts{stale: tc.name == "stale_snapshot"}
			for i, platform := range []string{service.PlatformAnthropic, service.PlatformOpenAI, service.PlatformGemini} {
				id := int64(i + 1)
				groups.groups = append(groups.groups, service.Group{ID: id, Platform: platform, Hydrated: true, Status: service.StatusActive, RateMultiplier: []float64{2, 1, 3}[i]})
				mapping := map[string]any{"shared": "shared"}
				if id == 2 {
					mapping["second"] = "second"
				}
				credentials := map[string]any{"api_key": "fixture", "model_mapping": mapping}
				if id == 1 && (tc.name == "missing_upstream_key" || tc.name == "no_upstream_key") || id == 2 && tc.name == "catalog_ignores_empty_upstream_key" {
					delete(credentials, "api_key")
				}
				accounts.pool = append(accounts.pool, service.Account{ID: id, GroupIDs: []int64{id}, Status: service.StatusActive, Platform: platform, Type: service.AccountTypeAPIKey, Schedulable: id != 1 || tc.name != "disabled", Concurrency: 1, Credentials: credentials})
			}
			if tc.name == "busy_with_spare" {
				spare := accounts.pool[0]
				spare.ID = 4
				accounts.pool = append(accounts.pool, spare)
			}
			repo := &stubApiKeyRepo{getByKey: func(context.Context, string) (*service.APIKey, error) {
				return &service.APIKey{ID: 8, User: user, UserID: user.ID, Status: service.StatusActive, Group: &groups.groups[0], GroupID: &groups.groups[0].ID, Routing: &tc.policy}, nil
			}}
			svc := service.NewAPIKeyService(repo, routeTestUser{user: user}, groups, routeTestSubs{}, nil, nil, cfg)
			svc.SetConcurrencyService(service.NewConcurrencyService(routeTestLoads{busy: tc.name == "busy" || tc.name == "busy_with_spare" || tc.name == "all_busy"}))
			svc.ConfigureRouting(accounts, nil, nil, nil, nil, service.NewSchedulerSnapshotService(nil, nil, accounts, groups, cfg))
			r := gin.New()
			calls := 0
			endpoint := func(c *gin.Context) {
				calls++
				key, ok := GetAPIKeyFromContext(c)
				require.True(t, ok)
				require.Equal(t, tc.want, *key.GroupID)
				require.Equal(t, tc.want, key.Group.ID)
				if tc.name == "catalog" {
					require.Equal(t, []string{"second", "shared"}, key.RouteModels)
				}
				if tc.name == "catalog_ignores_empty_upstream_key" {
					require.Equal(t, []string{"shared"}, key.RouteModels)
				}
				raw, e := io.ReadAll(c.Request.Body)
				require.NoError(t, e)
				require.Equal(t, tc.body, string(raw))
				c.String(200, "ok")
			}
			auth := gin.HandlerFunc(NewAPIKeyAuthMiddleware(svc, nil, cfg))
			path := tc.path
			method := "POST"
			if tc.name == "gemini" {
				path = "/v1beta/models/*modelAction"
				auth = APIKeyAuthWithSubscriptionGoogle(svc, nil, cfg)
			}
			if tc.body == "" {
				method = "GET"
			}
			r.Handle(method, path, auth, GroupModelAllowlist(), RejectConflictingRequestFields(), endpoint)
			w := httptest.NewRecorder()
			req := httptest.NewRequest(method, tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("x-api-key", "fixture")
			req.Header.Set("x-goog-api-key", "fixture")
			r.ServeHTTP(w, req)
			require.Equal(t, tc.status, w.Code, w.Body.String())
			if tc.status == http.StatusOK {
				require.Equal(t, 1, calls)
			} else {
				require.Zero(t, calls)
			}
		})
	}
}

func TestKeyRoutingBillingGroup(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, ws := range []bool{false, true} {
		for _, scenario := range []string{"subscription", "exact_limit", "limit", "balance", "revoked"} {
			method := http.MethodPost
			if ws {
				method = http.MethodGet
			}
			t.Run(method+"_"+scenario, func(t *testing.T) {
				cfg := &config.Config{RunMode: config.RunModeStandard}
				user := &service.User{ID: 7, Role: service.RoleUser, Status: service.StatusActive}
				groups := routeTestGroups{}
				accounts := routeTestAccounts{}
				for i, model := range []string{"first", "target", "target"} {
					id := int64(i + 1)
					groups.groups = append(groups.groups, service.Group{ID: id, Platform: service.PlatformOpenAI, Hydrated: true, Status: service.StatusActive})
					accounts.pool = append(accounts.pool, service.Account{ID: id, GroupIDs: []int64{id}, Status: service.StatusActive, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Schedulable: true, Credentials: map[string]any{"api_key": "fixture", "model_mapping": map[string]any{model: model}}})
				}
				now := time.Now()
				limit := 1.
				groups.groups[1].SubscriptionType = service.SubscriptionTypeSubscription
				groups.groups[1].DailyLimitUSD = &limit
				sub := service.UserSubscription{ID: 25, UserID: 7, GroupID: 2, Status: service.SubscriptionStatusActive, ExpiresAt: now.Add(time.Hour), DailyWindowStart: &now, WeeklyWindowStart: &now, MonthlyWindowStart: &now}
				if scenario == "exact_limit" {
					sub.DailyUsageUSD = limit
				} else if scenario == "limit" {
					sub.DailyUsageUSD = limit + 0.01
					user.Balance = 10
				}
				available := routeTestSubs{active: []service.UserSubscription{sub}}
				if scenario == "revoked" || scenario == "balance" {
					available.active = nil
				}
				if scenario == "revoked" {
					user.Balance = 10
				}
				subs := service.NewSubscriptionService(nil, &stubUserSubscriptionRepo{getActive: func(_ context.Context, uid, gid int64) (*service.UserSubscription, error) {
					require.Equal(t, user.ID, uid)
					require.Equal(t, sub.GroupID, gid)
					return &sub, nil
				}}, nil, nil, cfg)
				t.Cleanup(subs.Stop)
				repo := &stubApiKeyRepo{getByKey: func(context.Context, string) (*service.APIKey, error) {
					return &service.APIKey{ID: 8, User: user, UserID: user.ID, Status: service.StatusActive, Group: &groups.groups[0], GroupID: &groups.groups[0].ID, Routing: &service.APIKeyRouting{Mode: "manual", GroupIDs: []int64{1, 2, 3}}}, nil
				}}
				keys := service.NewAPIKeyService(repo, routeTestUser{user: user}, groups, available, nil, nil, cfg)
				keys.ConfigureRouting(accounts, nil, nil, nil, nil, nil)
				r := gin.New()
				r.Handle(method, "/v1/responses", gin.HandlerFunc(NewAPIKeyAuthMiddleware(keys, subs, cfg)), func(c *gin.Context) {
					if ws {
						if _, err := ResolveResponsesKeyRoute(c, "target"); err != nil {
							c.Status(403)
							return
						}
					}
					key, _ := GetAPIKeyFromContext(c)
					current, ok := GetSubscriptionFromContext(c)
					if scenario == "revoked" {
						require.Equal(t, int64(3), *key.GroupID)
						require.False(t, ok)
					} else {
						require.True(t, ok)
						require.Equal(t, sub.GroupID, *key.GroupID)
						require.Equal(t, sub.ID, current.ID)
					}
					c.Status(200)
				})
				w := httptest.NewRecorder()
				req := httptest.NewRequest(method, "/v1/responses", strings.NewReader(`{"model":"target"}`))
				req.Header.Set("x-api-key", "fixture")
				r.ServeHTTP(w, req)
				want := 200
				if scenario == "balance" || scenario == "limit" {
					want = 403
				}
				if !ws && scenario == "limit" {
					want = 429
				}
				require.Equal(t, want, w.Code)
			})
		}
	}
}
