package middleware

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func resolveAPIKeyRoute(c *gin.Context, s *service.APIKeyService, key *service.APIKey) (*service.APIKey, bool) {
	if socket := socketHistory(c); socket != nil && !socket.accepts(key) {
		AbortWithError(c, http.StatusForbidden, "ROUTING_CHANGED", "密钥路由已变更，请重新连接")
		return nil, false
	}
	if key.Routing == nil {
		return key, true
	}
	path := c.Request.URL.Path
	// 已创建的资源按密钥归属读取，不因当前账号池变化而阻断轮询或用量查询。
	if path == "/v1/usage" || path == "/v1/sub2api/billing" || isAsyncImageTaskRead(c.Request.Method, path) || isStagedFilesUploadRoute(c) || c.Request.Method == http.MethodDelete {
		return key, true
	}
	if !s.KeyRoutingEnabled(c.Request.Context()) {
		groupModelAllowlistErrorWriter(c)(c, http.StatusServiceUnavailable, service.ErrKeyRoutingPaused.Message)
		c.Abort()
		return nil, false
	}
	model := groupModelAllowlistModelFromParams(c)
	validator := service.NewClaudeCodeValidator()
	var bodyMap map[string]any
	var raw []byte
	if model == "" && c.Request.Method == http.MethodPost {
		models, body, ok := groupModelAllowlistModelsFromBody(c)
		raw = body
		if !ok {
			return nil, false
		}
		if strings.Contains(path, "messages") && validator.ValidateUserAgent(c.Request.UserAgent()) {
			_ = json.Unmarshal(body, &bodyMap)
		}
		for _, m := range models {
			if m == "" {
				continue
			}
			if model != "" && m != model {
				groupModelAllowlistErrorWriter(c)(c, 400, "请求中存在冲突的模型名称")
				c.Abort()
				return nil, false
			}
			model = m
		}
	}
	if model == "" && strings.HasSuffix(path, "/realtime") {
		model = strings.TrimSpace(c.Query("model"))
	}
	if model == "" && c.Request.Method == http.MethodPost && (strings.HasSuffix(path, "/responses") || strings.HasSuffix(path, "/messages") || strings.HasSuffix(path, "/chat/completions")) {
		groupModelAllowlistErrorWriter(c)(c, 400, "请指定请求模型")
		c.Abort()
		return nil, false
	}
	force, _ := GetForcePlatformFromContext(c)
	q := service.KeyRouteRequest{Model: model, Path: path, ForcePlatform: force, ClaudeCode: validator.Validate(c.Request, bodyMap), WebSocket: isResponsesWebSocketRoute(c)}
	// 桥接模式的握手只验证可用组，真实模型与计费资格由每轮 POST 重新检查。
	if q.WebSocket && key.Routing.CrossModelFallbackEnabled() && force == "" && CrossModelSocketEnabled(c) {
		q.WebSocket = false
	}
	body, ok := prepareCrossModel(c, key, &q, raw)
	if !ok {
		return nil, false
	}
	selected, err := s.ResolveKeyRoute(c.Request.Context(), key, q)
	if err != nil {
		status := http.StatusServiceUnavailable
		if budget, ok := c.Request.Context().Value(routeRetryContextKey{}).(crossRetryBudget); ok && budget.status != 0 {
			status = budget.status
		}
		groupModelAllowlistErrorWriter(c)(c, status, "当前没有符合密钥路由条件的可调度分组")
		c.Abort()
		return nil, false
	}
	if !applyCrossModel(c, selected, body) {
		writeGatewayInvalidRequest(c, 400, "无法安全转换请求模型")
		c.Abort()
		return nil, false
	}
	c.Request = c.Request.WithContext(selected.WithRouteScheduling(c.Request.Context()))
	SetOpsFallbackAPIKey(c, selected)
	return selected, true
}

const responsesRouteKey = "api_key.responses_route"

// 握手阶段只确定可用协议；首帧才有真实模型，订阅和余额必须按最终分组验证。
func prepareResponsesRoute(c *gin.Context, s *service.APIKeyService, key *service.APIKey, subscriptions *service.SubscriptionService, cfg *config.Config, notifier insufficientBalanceNotifier) {
	c.Set(responsesRouteKey, func(model string) (*service.APIKey, error) {
		ctx := c.Request.Context()
		force, _ := GetForcePlatformFromContext(c)
		selected, err := s.ResolveKeyRoute(ctx, key, service.KeyRouteRequest{Model: model, Path: c.Request.URL.Path, WebSocket: true, ForcePlatform: force, ClaudeCode: service.NewClaudeCodeValidator().Validate(c.Request, nil)})
		if err != nil {
			return nil, err
		}
		if _, _, ok := validateAPIKeyGroupAvailable(selected); !ok || !validateAPIKeyGroupAllowed(selected) {
			return nil, errors.New("分组不可用")
		}
		if cfg.RunMode != config.RunModeSimple {
			if selected.Group.IsSubscriptionType() && subscriptions != nil {
				sub, err := subscriptions.GetActiveSubscription(ctx, selected.UserID, selected.Group.ID)
				if err != nil || sub == nil {
					return nil, errors.New("订阅不可用")
				}
				sub, err = validateRouteSubscription(ctx, subscriptions, sub, selected.Group)
				if err != nil {
					return nil, err
				}
				c.Set(string(ContextKeySubscription), sub)
			} else if apiKeyBalanceBelowAuthThreshold(selected.User.Balance, cfg) {
				notifyUserInsufficientBalance(ctx, notifier, selected.User)
				return nil, errors.New("余额不足")
			}
		}
		c.Set(string(ContextKeyAPIKey), selected)
		SetOpsFallbackAPIKey(c, selected)
		ctx = service.WithHeaderOverrideRequestScope(ctx, selected.UserID, selected.ID, selected.GroupID)
		c.Request = c.Request.WithContext(context.WithValue(ctx, ctxkey.Group, selected.Group))
		return selected, nil
	})
}

func ResolveResponsesKeyRoute(c *gin.Context, model string) (*service.APIKey, error) {
	v, _ := c.Get(responsesRouteKey)
	resolve, ok := v.(func(string) (*service.APIKey, error))
	if !ok || model == "" {
		return nil, errors.New("缺少首帧路由上下文")
	}
	return resolve(model)
}
