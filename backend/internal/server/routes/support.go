package routes

import (
	"context"
	"net/http"
	"strconv"
	"time"

	ratelimit "github.com/Wei-Shaw/sub2api/internal/middleware"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/support"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

func RegisterSupportRoutes(v1 *gin.RouterGroup, h *support.Handler, redisClient *redis.Client, jwtAuth middleware.JWTAuthMiddleware) {
	if h == nil {
		return
	}
	limiter := ratelimit.NewRateLimiter(redisClient)
	options := ratelimit.RateLimitOptions{FailureMode: ratelimit.RateLimitFailClose, IPv6PrefixBits: 64}
	rate := func(key string, n int, d time.Duration) gin.HandlerFunc {
		return limiter.LimitWithOptions("support:"+key, n, d, options)
	}
	api := v1.Group("/support", noSupportCache)
	api.GET("/status", rate("read", 120, time.Minute), h.Status)
	api.POST("/conversations", rate("create", 12, time.Hour), h.Create)
	api.GET("/conversation", rate("read", 120, time.Minute), h.VisitorDetail)
	api.POST("/conversation/read", rate("visitor-read", 120, time.Minute), h.MarkVisitorRead)
	api.POST("/conversation/messages", rate("message", 10, time.Minute), h.Send(supportAIBudget(limiter.Allow)))
	api.POST("/conversation/messages/:message/recall", rate("recall", 30, time.Minute), h.Recall(false))
	api.POST("/conversation/images", rate("image", 10, time.Hour), h.SendImage(false))
	api.GET("/conversation/images/:message", rate("image-read", 90, time.Minute), h.Image(false))
	api.POST("/conversation/handoff", rate("handoff", 10, time.Hour), h.Handoff)
	api.POST("/conversations/authenticated", gin.HandlerFunc(jwtAuth), rate("create", 12, time.Hour), withSupportUser(h.CreateAuthenticated))
	api.GET("/trial/eligibility", gin.HandlerFunc(jwtAuth), rate("trial-read", 120, time.Minute), withSupportUser(h.TrialEligibility))
	api.POST("/trial", gin.HandlerFunc(jwtAuth), rate("trial", 10, time.Hour), withSupportUser(h.CreateTrial))
}

func supportAIBudget(allow func(context.Context, string, int, time.Duration) (ratelimit.AllowResult, error)) func(context.Context, int64) bool {
	return func(ctx context.Context, conversationID int64) bool {
		if conversationID <= 0 {
			return false
		}
		// 优先拦截刷单个会话的调用，避免其耗尽全站共享预算；Redis 故障时不调用模型。
		prefix := "support:ai:conversation:" + strconv.FormatInt(conversationID, 10)
		for _, bucket := range []struct {
			key    string
			limit  int
			window time.Duration
		}{
			{prefix + ":minute", 3, time.Minute},
			{prefix + ":day", 12, 24 * time.Hour},
			{"support:ai:minute", 12, time.Minute},
			{"support:ai:day", 200, 24 * time.Hour},
		} {
			if result, err := allow(ctx, bucket.key, bucket.limit, bucket.window); err != nil || !result.Allowed {
				return false
			}
		}
		return true
	}
}

func withSupportUser(handle func(*gin.Context, int64)) gin.HandlerFunc {
	return func(c *gin.Context) {
		subject, ok := middleware.GetAuthSubjectFromContext(c)
		if !ok || subject.UserID <= 0 {
			response.Unauthorized(c, "请登录后继续")
			return
		}
		handle(c, subject.UserID)
	}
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
	config := admin.Group("/support/ai-config", noSupportCache, supportStaffOnly)
	config.GET("", h.AIConfig)
	config.PUT("", h.UpdateAIConfig)
	quick := admin.Group("/support/quick-replies", noSupportCache, supportStaffOnly)
	quick.GET("", h.QuickReplies)
	quick.PUT("", h.SaveQuickReplies)
	api := admin.Group("/support/conversations", noSupportCache, supportStaffOnly)
	api.GET("", h.Inbox)
	api.GET("/unread", h.Unread)
	api.GET("/:id", h.AdminDetail)
	api.POST("/:id/read", h.MarkRead)
	api.POST("/:id/reply", h.Reply)
	api.POST("/:id/messages/:message/recall", h.Recall(true))
	api.POST("/:id/images", h.SendImage(true))
	api.GET("/:id/images/:message", h.Image(true))
}
