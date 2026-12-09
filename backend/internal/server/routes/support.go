package routes

import (
	"context"
	"net/http"
	"time"

	ratelimit "github.com/Wei-Shaw/sub2api/internal/middleware"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/support"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

func RegisterPublicSupportRoutes(v1 *gin.RouterGroup, h *support.Handler, redisClient *redis.Client) {
	if h == nil {
		return
	}
	limiter := ratelimit.NewRateLimiter(redisClient)
	options := ratelimit.RateLimitOptions{FailureMode: ratelimit.RateLimitFailClose, IPv6PrefixBits: 64}
	rate := func(key string, n int, d time.Duration) gin.HandlerFunc {
		return limiter.LimitWithOptions("support:"+key, n, d, options)
	}
	allowAI := func(ctx context.Context) bool {
		// 用全站共享预算限制匿名 AI 成本；限流或 Redis 故障改为公开帮助，不影响人工。
		short, err := limiter.Allow(ctx, "support:ai:minute", 12, time.Minute)
		if err != nil || !short.Allowed {
			return false
		}
		daily, err := limiter.Allow(ctx, "support:ai:day", 200, 24*time.Hour)
		return err == nil && daily.Allowed
	}
	api := v1.Group("/support", noSupportCache)
	api.GET("/status", rate("read", 120, time.Minute), h.Status)
	api.POST("/conversations", rate("create", 12, time.Hour), h.Create)
	api.GET("/conversation", rate("read", 120, time.Minute), h.VisitorDetail)
	api.POST("/conversation/messages", rate("message", 10, time.Minute), h.Send(allowAI))
	api.POST("/conversation/handoff", rate("handoff", 10, time.Hour), h.Handoff)
}

func noSupportCache(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Next()
}

func supportStaffOnly(c *gin.Context) {
	// 受限/全量管理员 API Key 都不能读取游客联系方式；只接受已登录的管理员。
	if c.GetString("auth_method") != "jwt" {
		response.Error(c, http.StatusForbidden, "请使用管理员账户登录客服工作台")
		c.Abort()
		return
	}
	c.Next()
}

func registerAdminSupportRoutes(admin *gin.RouterGroup, h *support.Handler) {
	if h == nil {
		return
	}
	api := admin.Group("/support/conversations", noSupportCache, supportStaffOnly)
	api.GET("", h.Inbox)
	api.GET("/:id", h.AdminDetail)
	api.POST("/:id/reply", h.Reply)
}
