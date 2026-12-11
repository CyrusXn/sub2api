package routes

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/config"
	ratelimit "github.com/Wei-Shaw/sub2api/internal/middleware"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/support"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

func TestPublicSupportRoutesAllowAnonymousStatusButRequireConversationCredential(t *testing.T) {
	rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	r := gin.New()
	RegisterSupportRoutes(r.Group("/api/v1"), &support.Handler{}, rdb, middleware.NewJWTAuthMiddleware(nil, nil, nil, nil))
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{http.MethodGet, "/status", http.StatusOK},
		{http.MethodGet, "/conversation", http.StatusNotFound},
		{http.MethodPost, "/conversation/read", http.StatusNotFound},
		{http.MethodPost, "/conversation/messages", http.StatusNotFound},
		{http.MethodPost, "/conversation/messages/1/recall", http.StatusNotFound},
		{http.MethodPost, "/conversation/handoff", http.StatusNotFound},
	} {
		res := httptest.NewRecorder()
		r.ServeHTTP(res, httptest.NewRequest(tc.method, "/api/v1/support"+tc.path, nil))
		if res.Code != tc.status || res.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s %s: status=%d want=%d; cache=%q", tc.method, tc.path, res.Code, tc.status, res.Header().Get("Cache-Control"))
		}
	}
}

type supportUsers struct {
	service.UserRepository
	user *service.User
}

func (s supportUsers) GetByID(_ context.Context, id int64) (*service.User, error) {
	if id == s.user.ID {
		return s.user, nil
	}
	return nil, service.ErrUserNotFound
}

func (s supportUsers) GetUserAvatar(context.Context, int64) (*service.UserAvatar, error) {
	return nil, nil
}

func (s supportUsers) UpdateUserLastActiveAt(context.Context, int64, time.Time) error {
	return nil
}

func TestSupportAuthenticatedRoutesRequireValidUserJWT(t *testing.T) {
	rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	user := &service.User{ID: 42, Status: service.StatusActive, TokenVersionResolved: true}
	cfg := &config.Config{}
	cfg.JWT.Secret, cfg.JWT.AccessTokenExpireMinutes = "test-only-support-jwt-secret", 60
	users := supportUsers{user: user}
	auth := service.NewAuthService(nil, users, nil, nil, cfg, nil, nil, nil, nil, nil, nil, nil, nil)
	jwtAuth := middleware.NewJWTAuthMiddleware(auth, service.NewUserService(users, nil, nil, nil), nil, nil)
	token, err := auth.GenerateToken(context.Background(), user)
	if err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	RegisterSupportRoutes(r.Group("/api/v1"), support.NewHandler(db, nil, cfg), rdb, jwtAuth)
	request := func(path, header, body string) *httptest.ResponseRecorder {
		res := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/support"+path, strings.NewReader(body))
		req.Header.Set("Authorization", header)
		r.ServeHTTP(res, req)
		return res
	}
	for _, path := range []string{"/conversations/authenticated", "/trial"} {
		for _, header := range []string{"", "Support " + token, "Bearer not-a-jwt"} {
			if res := request(path, header, ""); res.Code != http.StatusUnauthorized || res.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("%s: wanted no-cache 401, got %d", path, res.Code)
			}
		}
	}
	for _, header := range []string{"", "Support " + token, "Bearer not-a-jwt"} {
		res := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/support/trial/eligibility?user_id=99", nil)
		req.Header.Set("Authorization", header)
		r.ServeHTTP(res, req)
		if res.Code != http.StatusUnauthorized || res.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("trial eligibility: wanted no-cache 401, got %d", res.Code)
		}
	}
	mock.ExpectExec(`DELETE FROM support_conversations WHERE id IN (
  SELECT id FROM support_conversations WHERE updated_at < NOW() - INTERVAL '30 days'
  ORDER BY updated_at LIMIT 20 FOR UPDATE SKIP LOCKED) AND updated_at < NOW() - INTERVAL '30 days'`).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(`INSERT INTO support_conversations (credential_hash, user_id) VALUES ($1, NULLIF($2, 0))`).
		WithArgs(sqlmock.AnyArg(), int64(42)).WillReturnResult(sqlmock.NewResult(0, 1))
	if res := request("/conversations/authenticated", "Bearer "+token, `{"user_id":99}`); res.Code != http.StatusCreated || !strings.Contains(res.Body.String(), `"token":`) {
		t.Fatalf("verified JWT create failed: %d %s", res.Code, res.Body)
	}
	if res := request("/trial", "Bearer "+token, `{"contact_type":"qq","contact":"012345"}`); res.Code != http.StatusBadRequest {
		t.Fatalf("verified JWT trial did not reach validation: %d %s", res.Code, res.Body)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestSupportAdminUnreadAndMarkReadRoutesKeepStaffJWTBoundary(t *testing.T) {
	r := gin.New()
	admin := r.Group("/api/v1/admin", func(c *gin.Context) {
		c.Set("auth_method", "admin_api_key")
	})
	registerAdminSupportRoutes(admin, &support.Handler{})
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/unread"}, {http.MethodPost, "/7/read"},
	} {
		res := httptest.NewRecorder()
		r.ServeHTTP(res, httptest.NewRequest(route.method, "/api/v1/admin/support/conversations"+route.path, nil))
		if res.Code != http.StatusForbidden || res.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: wanted no-cache 403, got %d", route.path, res.Code)
		}
	}
}

func TestSupportStaffOnlyRequiresAdminJWTAndDisablesCache(t *testing.T) {
	for _, tc := range []struct {
		method string
		status int
	}{{"", http.StatusForbidden}, {"admin_api_key", http.StatusForbidden}, {"jwt", http.StatusNoContent}} {
		r := gin.New()
		r.Use(func(c *gin.Context) { c.Set("auth_method", tc.method); c.Next() })
		r.GET("/staff", noSupportCache, supportStaffOnly, func(c *gin.Context) { c.Status(http.StatusNoContent) })
		res := httptest.NewRecorder()
		r.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/staff", nil))
		if res.Code != tc.status || res.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%q: status=%d want=%d; cache=%q", tc.method, res.Code, tc.status, res.Header().Get("Cache-Control"))
		}
	}
}

func TestSupportAIConfigRequiresAdminJWTAndDisablesCache(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		for _, authMethod := range []string{"", "admin_api_key", "jwt"} {
			r := gin.New()
			admin := r.Group("/api/v1/admin", func(c *gin.Context) { c.Set("auth_method", authMethod) })
			registerAdminSupportRoutes(admin, &support.Handler{})
			res := httptest.NewRecorder()
			r.ServeHTTP(res, httptest.NewRequest(method, "/api/v1/admin/support/ai-config", nil))
			want := http.StatusForbidden
			if authMethod == "jwt" {
				want = http.StatusOK
				if method == http.MethodPut {
					want = http.StatusBadRequest // 已通过授权，到达请求体校验
				}
			}
			if res.Code != want || res.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("%s %q: status=%d want=%d; cache=%q", method, authMethod, res.Code, want, res.Header().Get("Cache-Control"))
			}
		}
	}
}

func TestSupportAIBudgetIsolatesConversationsAndLimitsGlobalSpend(t *testing.T) {
	counts := map[string]int{}
	budget := supportAIBudget(func(_ context.Context, key string, limit int, _ time.Duration) (ratelimit.AllowResult, error) {
		counts[key]++
		return ratelimit.AllowResult{Allowed: counts[key] <= limit}, nil
	})
	ctx := context.Background()
	for id := int64(1); id <= 4; id++ {
		for i := 0; i < 3; i++ {
			if !budget(ctx, id) {
				t.Fatalf("conversation %d unexpectedly denied", id)
			}
		}
		if budget(ctx, id) || counts["support:ai:minute"] != 3*int(id) {
			t.Fatalf("conversation %d should stop before consuming shared budget", id)
		}
	}
	if budget(ctx, 5) {
		t.Fatal("global limit should stop requests from new conversations")
	}
	counts["support:ai:minute"] = 0
	counts["support:ai:conversation:6:day"] = 12
	if budget(ctx, 6) || counts["support:ai:minute"] != 0 {
		t.Fatal("conversation day limit must not consume shared budget")
	}
	counts["support:ai:day"] = 200
	if budget(ctx, 7) {
		t.Fatal("global day limit should stop requests after minute reset")
	}
}

func TestSupportAIBudgetFailsClosed(t *testing.T) {
	calls := 0
	budget := supportAIBudget(func(context.Context, string, int, time.Duration) (ratelimit.AllowResult, error) {
		calls++
		return ratelimit.AllowResult{}, errors.New("redis unavailable")
	})
	if budget(context.Background(), 0) || calls != 0 || budget(context.Background(), 42) || calls != 1 {
		t.Fatal("invalid conversation ID or unavailable budget must not authorize the model call")
	}
}
