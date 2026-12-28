package middleware

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// 只在处理器明确报告可重试失败并已释放本组并发槽后，才从入口重新鉴权。
// 标记不来自客户端。重用请求关联 ID，但不能继承前一组的订阅、映射或账号上下文。
type routeRetryContextKey struct{}
type crossRetryBudget struct {
	started time.Time
	skipped []int64
	status  int
}
type crossRouteAttempt struct {
	crossRetryBudget
	original *http.Request
	body     []byte
	next     bool
	hosted   bool
}

const crossAttemptKey = "sub2api.cross_route_attempt"

// 空组、无权限和不兼容的组由选路器一次跳过，不消耗真实转发预算。
// 限制网关重新入站的深度和启动下一次尝试的时限，不截断已开始的输出。
const maxCrossRouteAttempts = 5

func CrossModelRetry(engine http.Handler) gin.HandlerFunc {
	return func(c *gin.Context) {
		if isResponsesWebSocketRoute(c) {
			c.Set(crossSocketEngine, engine)
		}
		if c.Request.Method != http.MethodPost || !crossModelEndpoint(c.Request.URL.Path) {
			c.Next()
			return
		}
		budget, ok := c.Request.Context().Value(routeRetryContextKey{}).(crossRetryBudget)
		if !ok {
			budget.started = time.Now()
		}
		w := c.Writer
		headers := w.Header().Clone()
		attempt := &crossRouteAttempt{original: c.Request.Clone(c.Request.Context()), crossRetryBudget: budget}
		c.Set(crossAttemptKey, attempt)
		c.Next()
		placeholderOnly := service.TextStreamPlaceholderOnly(c)
		if !attempt.next || w.Written() && !placeholderOnly || service.IsResponseCommitted(c) || attempt.original.Context().Err() != nil {
			return
		}
		clear(w.Header())
		for name, values := range headers {
			w.Header()[name] = values
		}
		if observer, ok := c.Writer.(*crossHistoryWriter); ok {
			observer.stop()
		}
		ctx := context.WithValue(attempt.original.Context(), routeRetryContextKey{}, attempt.crossRetryBudget)
		if placeholderOnly {
			ctx = service.WithTextStreamContinuation(ctx, c)
		}
		req := attempt.original.WithContext(ctx)
		requestmodel.ResetRequestBody(req, attempt.body)
		if placeholderOnly {
			continuation := &continuedStream{ResponseWriter: w, header: headers}
			engine.ServeHTTP(continuation, req)
			if !continuation.sent && ctx.Err() == nil {
				service.EndFailedTextStream(c, w)
			}
			return
		}
		engine.ServeHTTP(w, req)
	}
}

func bindCrossAttempt(c *gin.Context, q *service.KeyRouteRequest, body []byte) {
	budget, _ := c.Request.Context().Value(routeRetryContextKey{}).(crossRetryBudget)
	q.SkipGroups = budget.skipped
	v, _ := c.Get(crossAttemptKey)
	a, _ := v.(*crossRouteAttempt)
	if a == nil || q.Cross == nil || len(body) > 2<<20 {
		return
	}
	// 仅允许当前跨模型入口能够做无损降级的声明类型。这里看到的是“声明”，
	// 不是已经执行的工具调用；真正的重放仍要求上游在写出任何语义字节前
	// 明确返回可切换的 429/5xx。未知工具（尤其是可能产生副作用的托管
	// 工具、MCP、computer、代码执行）直接放弃跨组重放。
	for _, tool := range gjson.GetBytes(body, "tools").Array() {
		typ := tool.Get("type").String()
		switch typ {
		case "web_search", "web_search_preview", "tool_search":
			a.hosted = true
		case "function", "custom", "namespace":
			// 这些类型由现有 Responses↔Messages 适配层处理；失败发生在
			// 首个下游字节之前时，尚无客户端工具结果可被重复交付。
		case "":
			if !tool.Get("name").Exists() && !tool.Get("functionDeclarations").Exists() {
				return
			}
		default:
			return
		}
	}
	a.body = slices.Clone(body)
}

// 转换器不得在已选定重试时把空响应补成错误终帧。
func CrossModelRetryPending(c *gin.Context) bool {
	v, _ := c.Get(crossAttemptKey)
	a, _ := v.(*crossRouteAttempt)
	return a != nil && a.next
}

// RetryCrossModel 必须在写错误响应前调用；正常返回、已开始的流和普通 HTTP 错误不触发。
func RetryCrossModel(c *gin.Context, failure *service.UpstreamFailoverError) bool {
	placeholderOnly := c != nil && service.TextStreamPlaceholderOnly(c)
	if c == nil || c.Request == nil || c.Writer == nil || c.Writer.Written() && !placeholderOnly || c.IsAborted() || service.IsResponseCommitted(c) || service.IsForceCacheBilling(c.Request.Context()) || service.ResponsesTextRecoveryActive(c) {
		return false
	}
	v, _ := c.Get(crossAttemptKey)
	a, _ := v.(*crossRouteAttempt)
	if a == nil || len(a.body) == 0 || a.next || a.original.Context().Err() != nil || len(a.skipped)+1 >= maxCrossRouteAttempts || time.Since(a.started) >= 45*time.Second {
		return false
	}
	key, ok := GetAPIKeyFromContext(c)
	if !ok || key == nil || key.Routing == nil || !key.Routing.CrossModelFallbackEnabled() || key.GroupID == nil || slices.Contains(a.skipped, *key.GroupID) {
		return false
	}
	if failure != nil {
		status := failure.StatusCode
		// 有托管工具且无法确认上游未受理时，不用第二个供应商再执行一次。
		if a.hosted && status != 429 && status != 503 && status != 529 {
			return false
		}
		if failure.ConnectionResetBeforeOutput || !failure.ShouldRetryNextAccount() || failure.BoundUpstreamPassthrough || failure.ForceCacheBilling || failure.IsCredentialFailure() || failure.Stage == service.GatewayFailureStageRequestCompatibility || failure.StreamFailedFrame != nil || (status != 429 && status != 500 && status != 502 && status != 503 && status != 504 && status != 529) {
			return false
		}
		a.status = status
	}
	a.skipped = append(slices.Clone(a.skipped), *key.GroupID)
	a.next = true
	return true
}

// 原 SSE 的 HTTP 头已提交。内层重新鉴权、选号失败时只允许原协议收尾，不拼接 JSON 错误。
type continuedStream struct {
	http.ResponseWriter
	header       http.Header
	sent, failed bool
}

func (w *continuedStream) Header() http.Header { return w.header }
func (w *continuedStream) WriteHeader(status int) {
	if status >= 400 {
		w.failed = true
	}
}
func (w *continuedStream) Write(p []byte) (int, error) {
	if w.failed || !strings.HasPrefix(w.header.Get("Content-Type"), "text/event-stream") {
		return len(p), nil
	}
	if len(p) > 0 {
		w.sent = true
	}
	return w.ResponseWriter.Write(p)
}
func (w *continuedStream) Flush() {
	if w.sent {
		if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
			flusher.Flush()
		}
	}
}
func (w *continuedStream) CloseNotify() <-chan bool {
	if notifier, ok := w.ResponseWriter.(http.CloseNotifier); ok {
		return notifier.CloseNotify()
	}
	closed := make(chan bool)
	return closed
}
