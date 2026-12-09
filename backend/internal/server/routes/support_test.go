package routes

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/support"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

func TestPublicSupportRoutesAllowAnonymousStatusButRequireConversationCredential(t *testing.T) {
	rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	r := gin.New()
	RegisterPublicSupportRoutes(r.Group("/api/v1"), &support.Handler{}, rdb)
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{http.MethodGet, "/status", http.StatusOK},
		{http.MethodGet, "/conversation", http.StatusNotFound},
		{http.MethodPost, "/conversation/messages", http.StatusNotFound},
		{http.MethodPost, "/conversation/handoff", http.StatusNotFound},
	} {
		res := httptest.NewRecorder()
		r.ServeHTTP(res, httptest.NewRequest(tc.method, "/api/v1/support"+tc.path, nil))
		if res.Code != tc.status || res.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s %s: status=%d want=%d; cache=%q", tc.method, tc.path, res.Code, tc.status, res.Header().Get("Cache-Control"))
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
