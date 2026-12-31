package handler

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
	"go.uber.org/zap"
)

const (
	geminiInteractionMaxResponse = 16 << 20
	geminiInteractionTimeout     = 10 * time.Minute
	geminiInteractionRevision    = "2026-05-20"
)

func (h *GatewayHandler) geminiInteractionsPreamble(c *gin.Context) (*service.APIKey, middleware.AuthSubject, bool) {
	key, ok := middleware.GetAPIKeyFromContext(c)
	if !ok || key == nil {
		googleError(c, http.StatusUnauthorized, "Invalid API key")
		return nil, middleware.AuthSubject{}, false
	}
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID != key.UserID || key.User == nil || key.User.ID != subject.UserID {
		googleError(c, http.StatusUnauthorized, "Invalid user context")
		return nil, middleware.AuthSubject{}, false
	}
	forcePlatform, forced := middleware.GetForcePlatformFromContext(c)
	if (forced && forcePlatform != service.PlatformGemini) || key.GroupID == nil || key.Group == nil || key.Group.ID != *key.GroupID ||
		(key.Group.Platform != service.PlatformGemini && key.Group.Platform != service.PlatformComposite) || effectiveAPIKeyPlatform(c, key) != service.PlatformGemini {
		googleError(c, http.StatusBadRequest, "Gemini Interactions requires a Gemini API key group")
		return nil, subject, false
	}
	if !validGeminiInteractionQuery(c.Request.Method, c.Request.URL.Query()) {
		googleError(c, http.StatusBadRequest, "Invalid Interactions query parameters")
		return nil, subject, false
	}
	if revision := c.GetHeader("Api-Revision"); revision != "" {
		if _, err := time.Parse("2006-01-02", revision); err != nil {
			googleError(c, http.StatusBadRequest, "Invalid Api-Revision")
			return nil, subject, false
		}
	}
	return key, subject, true
}

func validGeminiInteractionQuery(method string, query url.Values) bool {
	for key, values := range query {
		if len(values) != 1 {
			return false
		}
		value := values[0]
		switch key {
		case "alt":
			if value != "sse" {
				return false
			}
		case "stream", "include_input":
			if method != http.MethodGet || value != "true" && value != "false" {
				return false
			}
		case "last_event_id":
			if method != http.MethodGet || query.Get("stream") != "true" || value == "" || len(value) > 4096 || strings.ContainsAny(value, "\r\n\x00") {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func geminiInteractionModelAllowed(c *gin.Context, key *service.APIKey, model string) bool {
	if !key.Group.ModelAllowlist.Allows(model) {
		googleError(c, http.StatusForbidden, "Model is not allowed for this API key group")
		return false
	}
	return true
}

// GeminiV1BetaInteractions 是唯一创建入口，共用准入与选号，避免同一次生成进入两套计费。
func (h *GatewayHandler) GeminiV1BetaInteractions(c *gin.Context) {
	apiKey, authSubject, ok := h.geminiInteractionsPreamble(c)
	if !ok {
		return
	}
	body, ok := readGeminiCachedContentBody(c)
	if !ok {
		return
	}
	request := gjson.ParseBytes(body)
	if !gjson.ValidBytes(body) || !request.IsObject() {
		googleError(c, http.StatusBadRequest, "Invalid Interactions JSON body")
		return
	}
	modelValue := request.Get("model")
	model := strings.TrimSpace(modelValue.String())
	input := request.Get("input")
	modelName := strings.TrimSpace(strings.TrimPrefix(model, "models/"))
	valid := modelValue.Type == gjson.String && service.IsSafeGeminiModelPathSegment(modelName) && (input.Type == gjson.String || input.IsArray() || input.IsObject())
	// 不同 JSON 解码器对重复键取首值或末值不同，不能让准入与上游执行对象分歧。
	seen := make(map[string]struct{})
	request.ForEach(func(key, _ gjson.Result) bool {
		if _, duplicate := seen[key.Str]; duplicate {
			valid = false
			return false
		}
		seen[key.Str] = struct{}{}
		return true
	})
	for _, field := range []string{"stream", "background", "store"} {
		if v := request.Get(field); v.Exists() && v.Type != gjson.True && v.Type != gjson.False {
			valid = false
		}
	}
	if v := request.Get("generation_config"); v.Exists() && !v.IsObject() {
		valid = false
	}
	previousValue := request.Get("previous_interaction_id")
	previousID := previousValue.String()
	if previousValue.Exists() && (previousValue.Type != gjson.String || strings.TrimSpace(previousID) == "" || previousID != strings.TrimSpace(previousID)) {
		valid = false
	}
	// 恢复结算必须能读取资源；禁用上游存储会使断连后的费用无法追踪。
	if request.Get("store").Type == gjson.False {
		valid = false
	}
	if !valid {
		googleError(c, http.StatusBadRequest, "Interactions requires a billable model, input and valid native options; store=false is not supported")
		return
	}
	if !geminiInteractionModelAllowed(c, apiKey, model) {
		return
	}
	// 直通响应的原生 ID 仅接受本 Key 和分组已绑定的会话；托管 ID 永不降级为直通。
	var previous *service.GeminiInteraction
	var nativeAccountID int64
	if previousID != "" {
		if !strings.HasPrefix(previousID, "i_") {
			nativeAccountID, _ = h.gatewayService.GetCachedSessionAccountID(c.Request.Context(), apiKey.GroupID, geminiInteractionStickyKey(apiKey.ID, previousID))
		}
		if nativeAccountID <= 0 {
			if h.geminiInteractionService == nil || apiKey.Group.Platform != service.PlatformGemini {
				googleError(c, http.StatusNotFound, "Interaction not found")
				return
			}
			previous, ok = h.ownedGeminiInteraction(c, apiKey, authSubject, previousID)
			if !ok {
				return
			}
			if previous.UpstreamID == "" {
				googleError(c, http.StatusConflict, "Previous interaction is not yet available")
				return
			}
		}
	}
	// 后台任务必须可轮询和恢复，不能静默改走仅在当前请求计费的直通通道。
	requireManaged := previous != nil || request.Get("background").Bool() || c.GetHeader("Api-Revision") != "" || c.Query("alt") == "sse" || request.Get("store").Bool()
	if requireManaged && (nativeAccountID > 0 || apiKey.Group.Platform != service.PlatformGemini || h.geminiInteractionService == nil) {
		googleError(c, http.StatusBadRequest, "Stored interactions require a managed Gemini API key account")
		return
	}
	reqLog := requestLogger(
		c,
		"handler.gemini_v1beta.interactions",
		zap.Int64("user_id", authSubject.UserID),
		zap.Int64("api_key_id", apiKey.ID),
		zap.Any("group_id", apiKey.GroupID),
	)

	urlModel := modelName
	if resolvedModel, ok := service.ResolvedUpstreamModelFromContext(c.Request.Context()); ok && strings.TrimSpace(resolvedModel) != "" {
		modelName = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(resolvedModel), "models/"))
	}

	stream := request.Get("stream").Bool()
	reqLog = reqLog.With(zap.String("model", modelName), zap.Bool("stream", stream))

	setOpsRequestContext(c, modelName, stream)
	setOpsEndpointContext(c, "", int16(service.RequestTypeFromLegacy(stream, false)))
	pricingCtx, pricingAt := service.WithGatewayTokenRequestPricing(context.WithValue(c.Request.Context(), ctxkey.UserID, authSubject.UserID))
	c.Request = c.Request.WithContext(pricingCtx)

	channelMapping, _ := h.gatewayService.ResolveChannelMappingAndRestrict(c.Request.Context(), apiKey.GroupID, modelName)
	reqModel := modelName
	if geminiImageGenerationRejected(c, apiKey, body, urlModel, reqModel, channelMapping.MappedModel) {
		googleError(c, http.StatusBadRequest, service.ImageGenerationPermissionMessage())
		return
	}

	if decision := h.checkSecurityAudit(c, reqLog, apiKey, authSubject, service.ContentModerationProtocolGemini, reqModel, geminiInteractionAuditBody(request)); decision != nil && !decision.AllowNextStage {
		googleSecurityAuditError(c, decision)
		return
	}

	if channelMapping.Mapped {
		modelName = channelMapping.MappedModel
	}

	subscription, _ := middleware.GetSubscriptionFromContext(c)
	geminiConcurrency := NewConcurrencyHelper(h.concurrencyHelper.concurrencyService, SSEPingFormatNone, 0)
	streamStarted := false
	if h.errorPassthroughService != nil {
		service.BindErrorPassthroughService(c, h.errorPassthroughService)
	}
	userReleaseFunc, err := geminiConcurrency.AcquireUserSlotWithWait(c, authSubject.UserID, authSubject.Concurrency, stream, &streamStarted)
	if err != nil {
		reqLog.Warn("gemini.interactions.user_slot_acquire_failed", zap.Error(err))
		googleConcurrencyError(c, err, "user")
		return
	}
	if userReleaseFunc != nil {
		defer userReleaseFunc()
	}

	if !h.checkGeminiCachedContentBilling(c, reqLog, apiKey, subscription) {
		return
	}
	inflightRelease, err := reserveInflightBalance(c, h.billingCacheService, h.gatewayService, apiKey, subscription, tokenInflightEstimate(modelName, body))
	if err != nil {
		writeGeminiCachedContentBillingError(c, err)
		return
	}
	defer inflightRelease()

	sessionKey := buildGeminiInteractionSessionKey(apiKey.ID, reqModel, body)
	sessionBoundAccountID := nativeAccountID
	if requireManaged {
		// 托管续写由持久化账号绑定决定，不能被短期粘性缓存覆盖。
		sessionKey = ""
	} else if sessionBoundAccountID == 0 {
		sessionBoundAccountID, _ = h.gatewayService.GetCachedSessionAccountID(c.Request.Context(), apiKey.GroupID, sessionKey)
	}
	if sessionBoundAccountID > 0 {
		ctx := service.WithPrefetchedStickySession(c.Request.Context(), sessionBoundAccountID, *apiKey.GroupID, h.metadataBridgeEnabled())
		c.Request = c.Request.WithContext(ctx)
	}

	hasBoundSession := sessionKey != "" && sessionBoundAccountID > 0
	maxAccountSwitches := h.maxAccountSwitchesGemini
	fs := NewFailoverState(maxAccountSwitches, hasBoundSession)
	fs.SetBoundAccountID(sessionBoundAccountID)
	if requireManaged {
		var boundID int64
		if previous != nil {
			boundID = previous.AccountID
		}
		fs.FailedAccountIDs, err = h.gatewayService.ExcludedGeminiInteractionAccounts(c.Request.Context(), apiKey.GroupID, boundID)
		if err != nil {
			googleError(c, http.StatusServiceUnavailable, "No available Gemini Interactions accounts")
			return
		}
	}
	stickyGuard := newStickySessionRollbackGuard(h.gatewayService, sessionKey)
	defer func() {
		stickyGuard.RollbackIfUnserved(c.Request.Context(), reqLog)
	}()
	skippedIncompatible := false

	for {
		selection, err := h.gatewayService.SelectAccountWithLoadAwareness(c.Request.Context(), apiKey.GroupID, sessionKey, modelName, fs.FailedAccountIDs, "", int64(0))
		if err != nil {
			if failoverClientGone(c) {
				reqLog.Info("gemini.interactions.account_select_aborted_client_disconnected", zap.Error(err))
				return
			}
			if requireManaged || nativeAccountID > 0 {
				googleError(c, http.StatusServiceUnavailable, "No available Gemini Interactions accounts")
				return
			}
			if len(fs.FailedAccountIDs) == 0 {
				cls := classifyNoAccountSelectionErrorFromGin(c, h.gatewayService, apiKey, modelName, modelName, service.PlatformGemini, err)
				if !cls.ModelNotFound {
					markOpsRoutingCapacityLimitedIfNoAvailable(c, err)
				}
				cls = customizeCompositeNoAccountResponse(c, apiKey, err, cls)
				googleError(c, cls.Status, cls.Message)
				return
			}
			if fs.LastFailoverErr == nil && skippedIncompatible {
				googleError(c, http.StatusBadRequest, "No compatible Gemini accounts available for Interactions API")
				return
			}
			action := fs.HandleSelectionExhausted(c.Request.Context())
			switch action {
			case FailoverContinue:
				ctx := service.WithSingleAccountRetry(c.Request.Context(), true, h.metadataBridgeEnabled())
				c.Request = c.Request.WithContext(ctx)
				continue
			case FailoverCanceled:
				failoverClientGone(c)
				return
			default:
				h.handleGeminiFailoverExhausted(c, fs.LastFailoverErr)
				return
			}
		}

		account := selection.Account
		stickyGuard.RecordSelection(apiKey.GroupID, selection)
		if account == nil || previous != nil && account.ID != previous.AccountID || nativeAccountID > 0 && account.ID != nativeAccountID || requireManaged && !service.IsGeminiInteractionAccount(account) {
			if release := selectionReleaseFunc(selection); release != nil {
				release()
			}
			googleError(c, http.StatusServiceUnavailable, "The bound Gemini Interactions account is unavailable")
			return
		}
		if !service.IsGeminiInteractionsSupportedAccount(account) {
			if selection.Acquired && selection.ReleaseFunc != nil {
				selection.ReleaseFunc()
			}
			stickyGuard.MarkAccountCleared(apiKey.GroupID, account.ID)
			fs.FailedAccountIDs[account.ID] = struct{}{}
			skippedIncompatible = true
			continue
		}
		if rejectSelectedAccountIfModerated(c, account.ID, selectionReleaseFunc(selection), googleSecurityAuditError) {
			return
		}
		setOpsSelectedAccount(c, account.ID, account.Platform)

		accountReleaseFunc := selection.ReleaseFunc
		if !selection.Acquired {
			if selection.WaitPlan == nil {
				markOpsRoutingCapacityLimited(c)
				googleError(c, http.StatusServiceUnavailable, "No available Gemini accounts")
				return
			}
			accountWaitCounted := false
			canWait, err := geminiConcurrency.IncrementAccountWaitCount(c.Request.Context(), account.ID, selection.WaitPlan.MaxWaiting)
			if err != nil {
				reqLog.Warn("gemini.interactions.account_wait_counter_increment_failed", zap.Int64("account_id", account.ID), zap.Error(err))
			} else if !canWait {
				googleError(c, http.StatusTooManyRequests, "Too many pending requests, please retry later")
				return
			}
			if err == nil && canWait {
				accountWaitCounted = true
			}
			defer func() {
				if accountWaitCounted {
					geminiConcurrency.DecrementAccountWaitCount(c.Request.Context(), account.ID)
				}
			}()

			accountReleaseFunc, err = geminiConcurrency.AcquireAccountSlotWithWaitTimeout(
				c,
				account.ID,
				selection.WaitPlan.MaxConcurrency,
				selection.WaitPlan.Timeout,
				stream,
				&streamStarted,
			)
			if err != nil {
				reqLog.Warn("gemini.interactions.account_slot_acquire_failed", zap.Int64("account_id", account.ID), zap.Error(err))
				googleConcurrencyError(c, err, "account")
				return
			}
			if accountWaitCounted {
				geminiConcurrency.DecrementAccountWaitCount(c.Request.Context(), account.ID)
				accountWaitCounted = false
			}
		}

		admissionCtx := service.ContextWithSelectionProfitGate(c.Request.Context(), selection)
		latest, vetoed, reason := h.gatewayService.GatewayProfitControlVetoLatest(admissionCtx, account)
		if vetoed {
			if accountReleaseFunc != nil {
				accountReleaseFunc()
			}
			reqLog.Debug("gemini.interactions.account_slot_profit_vetoed", zap.Int64("account_id", account.ID), zap.String("reason", reason))
			if fs.RecordProfitVeto(account.ID) == FailoverExhausted {
				markOpsRoutingCapacityLimited(c)
				googleError(c, http.StatusServiceUnavailable, profitVetoExhaustedMessage)
				return
			}
			continue
		}
		account = latest
		if !service.IsGeminiInteractionsSupportedAccount(account) || requireManaged && !service.IsGeminiInteractionAccount(account) {
			if accountReleaseFunc != nil {
				accountReleaseFunc()
			}
			googleError(c, http.StatusServiceUnavailable, "Gemini Interactions account admission rejected")
			return
		}
		upstreamModel := account.GetMappedModel(modelName)
		if geminiImageGenerationRejected(c, apiKey, body, upstreamModel) {
			if accountReleaseFunc != nil {
				accountReleaseFunc()
			}
			googleError(c, http.StatusBadRequest, service.ImageGenerationPermissionMessage())
			return
		}
		// 复用生图门禁的模型和原生参数识别规则；直通结果才包含实际图片张数和尺寸。
		image := service.GeminiImageGenerationDenied(&service.Group{Platform: service.PlatformGemini}, body, urlModel, reqModel, modelName, upstreamModel)
		preferManaged := nativeAccountID == 0 && !image && fs.LastFailoverErr == nil &&
			apiKey.Group.Platform == service.PlatformGemini && service.IsGeminiInteractionAccount(account) && h.geminiInteractionService != nil
		if requireManaged || preferManaged {
			if accountReleaseFunc != nil {
				defer accountReleaseFunc()
			}
			if c.Request.Context().Err() != nil {
				return
			}
			h.createManagedGeminiInteraction(c, apiKey, authSubject, account, previous, body, model, modelName, upstreamModel, channelMapping, pricingAt)
			return
		}
		if h.geminiCompatService == nil {
			if accountReleaseFunc != nil {
				accountReleaseFunc()
			}
			googleError(c, http.StatusServiceUnavailable, "Gemini Interactions forwarding is unavailable")
			return
		}
		selection.Account = latest
		if selection.ProfitGateActive() || !selection.Acquired {
			bound, err := h.gatewayService.BindStickySessionAfterProfitAdmissionStatus(admissionCtx, apiKey.GroupID, sessionKey, account.ID)
			if err != nil {
				reqLog.Warn("gemini.interactions.bind_sticky_session_failed", zap.Int64("account_id", account.ID), zap.Error(err))
			} else {
				stickyGuard.RecordPostAdmissionBind(apiKey.GroupID, bound, account.ID)
			}
		}
		accountReleaseFunc = wrapReleaseOnDone(c.Request.Context(), accountReleaseFunc)

		requestCtx := c.Request.Context()
		if fs.SwitchCount > 0 {
			requestCtx = service.WithAccountSwitchCount(requestCtx, fs.SwitchCount, h.metadataBridgeEnabled())
		}
		result, interactionID, err := h.geminiCompatService.ForwardInteractions(requestCtx, c, account, modelName, stream, body)
		if accountReleaseFunc != nil {
			accountReleaseFunc()
		}
		if err != nil {
			var failoverErr *service.UpstreamFailoverError
			if errors.As(err, &failoverErr) {
				if nativeAccountID > 0 {
					h.handleGeminiFailoverExhausted(c, failoverErr)
					return
				}
				failoverAction := fs.HandleFailoverError(c.Request.Context(), h.gatewayService, account.ID, account.Platform, account.GetPoolModeRetryCount(), failoverErr)
				switch failoverAction {
				case FailoverContinue:
					if h.gatewayService.ShouldClearStickyAccount(account, modelName) {
						stickyGuard.MarkAccountCleared(apiKey.GroupID, account.ID)
					}
					continue
				case FailoverExhausted:
					h.handleGeminiFailoverExhausted(c, fs.LastFailoverErr)
					return
				case FailoverCanceled:
					failoverClientGone(c)
					return
				}
			}
			failoverClientGone(c)
			reqLog.Error("gemini.interactions.forward_failed", zap.Int64("account_id", account.ID))
			return
		}

		userAgent := c.GetHeader("User-Agent")
		clientIP := ip.GetClientIP(c)
		requestPayloadHash := service.HashUsageRequestPayload(body)
		inboundEndpoint := GetInboundEndpoint(c)
		upstreamEndpoint := GetUpstreamEndpoint(c, account.Platform)
		forceCacheBilling := fs.ForceCacheBillingFor(account.ID)
		quotaPlatform := service.QuotaPlatform(c.Request.Context(), apiKey)
		sessionID := service.ExtractClientSessionID(c)
		channelUsageFields := clientRequestedUsageFields(c, channelMapping, reqModel, result.UpstreamModel)
		h.submitUsageRecordTask(c.Request.Context(), func(ctx context.Context) {
			if err := h.gatewayService.RecordUsage(ctx, &service.RecordUsageInput{
				Result:             result,
				QuotaPlatform:      quotaPlatform,
				APIKey:             apiKey,
				User:               apiKey.User,
				Account:            account,
				Subscription:       subscription,
				PricingAt:          pricingAt,
				InboundEndpoint:    inboundEndpoint,
				UpstreamEndpoint:   upstreamEndpoint,
				UserAgent:          userAgent,
				IPAddress:          clientIP,
				RequestPayloadHash: requestPayloadHash,
				ForceCacheBilling:  forceCacheBilling,
				APIKeyService:      h.apiKeyService,
				SessionID:          sessionID,
				ChannelUsageFields: channelUsageFields,
			}); err != nil {
				logger.L().With(
					zap.String("component", "handler.gemini_v1beta.interactions"),
					zap.Int64("user_id", authSubject.UserID),
					zap.Int64("api_key_id", apiKey.ID),
					zap.Any("group_id", apiKey.GroupID),
					zap.String("model", modelName),
					zap.Int64("account_id", account.ID),
				).Error("gemini.interactions.record_usage_failed", zap.Error(err))
			}
		})
		stickyGuard.MarkServed()
		if sessionKey != "" && (stickyGuard.ShouldRefreshOnSuccess(apiKey.GroupID, account.ID) || skippedIncompatible) {
			bindCtx, cancelBind := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 5*time.Second)
			replaceable := stickyGuard.ReplaceableAccountIDs(apiKey.GroupID, account.ID, nil)
			if sessionBoundAccountID > 0 && skippedIncompatible && sessionBoundAccountID != account.ID {
				replaceable = append(replaceable, sessionBoundAccountID)
			}
			_ = h.gatewayService.BindStickySessionUnlessRebound(bindCtx, apiKey.GroupID, sessionKey, account.ID, replaceable)
			cancelBind()
		}
		if interactionID != "" {
			nextKey := geminiInteractionStickyKey(apiKey.ID, interactionID)
			bindCtx, cancelBind := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 5*time.Second)
			_ = h.gatewayService.BindStickySession(bindCtx, apiKey.GroupID, nextKey, account.ID)
			cancelBind()
		}
		return
	}
}

func buildGeminiInteractionSessionKey(apiKeyID int64, model string, body []byte) string {
	prevID := strings.TrimSpace(gjson.GetBytes(body, "previous_interaction_id").String())
	if prevID != "" {
		return geminiInteractionStickyKey(apiKeyID, prevID)
	}
	inputRaw := strings.TrimSpace(gjson.GetBytes(body, "input").Raw)
	if inputRaw == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(strconv.FormatInt(apiKeyID, 10) + ":" + model + ":" + inputRaw))
	// 输入只用于选号，不能作为原生续写 ID 的归属凭据。
	return "gemini:interaction:input:" + hex.EncodeToString(sum[:16])
}

func geminiInteractionStickyKey(apiKeyID int64, interactionID string) string {
	sum := sha256.Sum256([]byte(strconv.FormatInt(apiKeyID, 10) + ":" + strings.TrimSpace(interactionID)))
	return "gemini:interaction:id:" + hex.EncodeToString(sum[:16])
}

// createManagedGeminiInteraction 仅在首次发出 POST 前进入，失败或断连也不能转入透传重试。
func (h *GatewayHandler) createManagedGeminiInteraction(c *gin.Context, key *service.APIKey, subject middleware.AuthSubject,
	account *service.Account, previous *service.GeminiInteraction, body []byte, model, routingModel, upstreamModel string,
	mapping service.ChannelMappingResult, pricingAt time.Time,
) {
	clientCtx := c.Request.Context()
	opCtx, cancel := context.WithTimeout(context.WithoutCancel(clientCtx), geminiInteractionTimeout)
	defer cancel()
	subscription, _ := middleware.GetSubscriptionFromContext(c)
	payloadHash := service.HashUsageRequestPayload(body)
	stream := gjson.GetBytes(body, "stream").Bool()
	background := gjson.GetBytes(body, "background").Bool()
	if previous != nil {
		var err error
		body, err = sjson.SetBytes(body, "previous_interaction_id", previous.UpstreamID)
		if err != nil {
			googleError(c, http.StatusBadRequest, "Invalid previous interaction")
			return
		}
	}
	if !service.IsSafeGeminiModelPathSegment(strings.TrimPrefix(upstreamModel, "models/")) {
		googleError(c, http.StatusServiceUnavailable, "Invalid upstream model configuration")
		return
	}
	body, err := sjson.SetBytes(body, "model", upstreamModel)
	if err != nil {
		googleError(c, http.StatusBadRequest, "Invalid Interactions model")
		return
	}
	id, err := service.GeminiInteractionPublicID()
	if err != nil {
		googleError(c, http.StatusInternalServerError, "Failed to allocate interaction ID")
		return
	}
	revision := c.GetHeader("Api-Revision")
	if revision == "" {
		revision = geminiInteractionRevision
	}
	r := &service.GeminiInteraction{PublicID: id, UserID: subject.UserID, APIKeyID: key.ID, GroupID: *key.GroupID, AccountID: account.ID,
		Model: model, UpstreamModel: upstreamModel, PayloadHash: payloadHash, Revision: revision, PricingAt: pricingAt,
		BillingGroup: key.Group, ChannelUsage: clientRequestedUsageFields(c, mapping, model, upstreamModel), Status: "pending", Stream: stream, Background: background,
		UserConcurrency: subject.Concurrency, AccountConcurrency: account.Concurrency}
	if subscription != nil {
		r.SubscriptionID = subscription.ID
	}
	if previous != nil {
		r.PreviousPublicID, r.PreviousUpstreamID = previous.PublicID, previous.UpstreamID
	}
	if r.Background && subscription == nil && (h.cfg == nil || h.cfg.RunMode != config.RunModeSimple) {
		hold, priced := h.gatewayService.EstimateInflightReservation(opCtx, key, tokenInflightEstimate(routingModel, body))
		if !priced || hold <= 0 || math.IsNaN(hold) || math.IsInf(hold, 0) {
			googleError(c, http.StatusServiceUnavailable, "Background interaction pricing is unavailable")
			return
		}
		r.BalanceHold = hold
	}
	if err = h.geminiInteractionService.Save(opCtx, r); err != nil {
		if errors.Is(err, service.ErrGeminiInteractionBusy) {
			googleError(c, http.StatusServiceUnavailable, "Interactions dependencies are being updated; retry later")
			return
		}
		if errors.Is(err, service.ErrInsufficientBalance) {
			writeGeminiCachedContentBillingError(c, err)
			return
		}
		if errors.Is(err, service.ErrGeminiInteractionConcurrency) {
			googleError(c, http.StatusTooManyRequests, "Too many pending Interactions")
			return
		}
		googleError(c, http.StatusInternalServerError, "Failed to persist interaction")
		return
	}
	// POST 结束仍未拿到资源 ID 时不可重发或退款，持久化待核对以释放执行并发。
	defer func() {
		if r.Settled || r.UpstreamID != "" {
			return
		}
		reviewCtx, reviewCancel := context.WithTimeout(context.WithoutCancel(opCtx), 5*time.Second)
		defer reviewCancel()
		if err := h.geminiInteractionService.RequireReview(reviewCtx, r, "create_result_unknown"); err != nil {
			slog.Warn("Gemini Interactions 待核对标记保存失败，将后台恢复", "interaction_id", r.PublicID)
		}
	}()
	resp, err := h.geminiInteractionService.Forward(opCtx, account, http.MethodPost, "", "", c.Request.URL.Query(), revision, body)
	if err != nil {
		if errors.Is(err, service.ErrGeminiInteractionRequestNotSent) {
			if failureErr := h.geminiInteractionService.Failed(opCtx, r); failureErr != nil {
				slog.Warn("Gemini Interactions 未发送结果持久化失败", "interaction_id", r.PublicID)
			}
		} else {
			slog.Warn("Gemini Interactions 创建结果不确定，保留待恢复任务", "interaction_id", r.PublicID)
		}
		googleError(c, http.StatusBadGateway, "Gemini Interactions upstream request failed")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// 明确的请求拒绝不会执行模型；5xx/超时结果不确定，保留待恢复现场。
		if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != http.StatusRequestTimeout {
			if err := h.geminiInteractionService.Failed(opCtx, r); err != nil {
				slog.Warn("Gemini Interactions 拒绝结果持久化失败", "interaction_id", r.PublicID)
			}
		} else {
			slog.Warn("Gemini Interactions 上游结果不确定，保留待恢复任务", "interaction_id", r.PublicID)
		}
		writeGeminiInteractionUpstreamError(c, resp.StatusCode)
		return
	}
	h.writeGeminiInteractionResponse(c, clientCtx, opCtx, r, resp, true)
}

func (h *GatewayHandler) ownedGeminiInteraction(c *gin.Context, key *service.APIKey, subject middleware.AuthSubject, id string) (*service.GeminiInteraction, bool) {
	r, err := h.geminiInteractionService.GetOwned(c.Request.Context(), key.ID, subject.UserID, *key.GroupID, id)
	if err != nil {
		if errors.Is(err, service.ErrGeminiInteractionNotFound) {
			googleError(c, http.StatusNotFound, "Interaction not found")
		} else {
			googleError(c, http.StatusInternalServerError, "Failed to read interaction")
		}
		return nil, false
	}
	if !geminiInteractionModelAllowed(c, key, r.Model) {
		return nil, false
	}
	return r, true
}

func (h *GatewayHandler) GeminiInteractionsGet(c *gin.Context) {
	h.geminiInteractionResource(c, http.MethodGet, "")
}
func (h *GatewayHandler) GeminiInteractionsCancel(c *gin.Context) {
	h.geminiInteractionResource(c, http.MethodPost, "cancel")
}
func (h *GatewayHandler) GeminiInteractionsDelete(c *gin.Context) {
	h.geminiInteractionResource(c, http.MethodDelete, "")
}

func (h *GatewayHandler) geminiInteractionResource(c *gin.Context, method, action string) {
	key, subject, ok := h.geminiInteractionsPreamble(c)
	if !ok {
		return
	}
	if h.geminiInteractionService == nil || key.Group.Platform != service.PlatformGemini {
		googleError(c, http.StatusNotFound, "Interaction not found")
		return
	}
	r, ok := h.ownedGeminiInteraction(c, key, subject, c.Param("interactionID"))
	if !ok {
		return
	}
	if revision := c.GetHeader("Api-Revision"); revision != "" && revision != r.Revision {
		googleError(c, http.StatusBadRequest, "Api-Revision does not match the interaction")
		return
	}
	if r.UpstreamID == "" {
		googleError(c, http.StatusConflict, "Interaction is not yet available")
		return
	}
	clientCtx := c.Request.Context()
	opCtx, cancel := context.WithTimeout(context.WithoutCancel(clientCtx), geminiInteractionTimeout)
	defer cancel()
	account, err := h.geminiInteractionService.Account(opCtx, r.AccountID)
	if err != nil || !service.IsGeminiInteractionAccount(account) {
		googleError(c, http.StatusServiceUnavailable, "The bound Gemini Interactions account is unavailable")
		return
	}
	if method == http.MethodDelete {
		// 删除前读取最新用量，避免后台刚完成而本地尚未结算时删除恢复入口。
		current, err := h.geminiInteractionService.Forward(opCtx, account, http.MethodGet, r.UpstreamID, "", nil, r.Revision, nil)
		if err != nil {
			googleError(c, http.StatusBadGateway, "Failed to refresh interaction before deletion")
			return
		}
		if current.StatusCode < 200 || current.StatusCode >= 300 {
			current.Body.Close()
			writeGeminiInteractionUpstreamError(c, current.StatusCode)
			return
		}
		out, err := h.observeGeminiInteractionJSON(opCtx, r, current)
		current.Body.Close()
		if err != nil {
			googleError(c, http.StatusBadGateway, "Invalid Gemini Interactions response")
			return
		}
		if !service.GeminiInteractionTerminal(gjson.GetBytes(out, "status").String()) {
			googleError(c, http.StatusConflict, "Cancel the active interaction before deleting it")
			return
		}
		if r.Usage == nil {
			googleError(c, http.StatusConflict, "Interaction usage is not yet available")
			return
		}
		if err := h.geminiInteractionService.Settle(opCtx, r); err != nil || !r.Settled {
			googleError(c, http.StatusConflict, "Interaction settlement is pending")
			return
		}
	}
	resp, err := h.geminiInteractionService.Forward(opCtx, account, method, r.UpstreamID, action, c.Request.URL.Query(), r.Revision, nil)
	if err != nil {
		googleError(c, http.StatusBadGateway, "Gemini Interactions upstream request failed")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		writeGeminiInteractionUpstreamError(c, resp.StatusCode)
		return
	}
	if method == http.MethodDelete {
		if err := h.geminiInteractionService.Delete(opCtx, r); err != nil {
			googleError(c, http.StatusInternalServerError, "Failed to delete interaction")
			return
		}
		c.Status(http.StatusNoContent)
		c.Writer.WriteHeaderNow()
		return
	}
	h.writeGeminiInteractionResponse(c, clientCtx, opCtx, r, resp, false)
}

func writeGeminiInteractionUpstreamError(c *gin.Context, status int) {
	if status < 400 || status > 599 {
		status = http.StatusBadGateway
	}
	googleError(c, status, "Gemini Interactions upstream request failed")
}

func (h *GatewayHandler) writeGeminiInteractionResponse(c *gin.Context, clientCtx, opCtx context.Context, r *service.GeminiInteraction, resp *http.Response, creating bool) {
	if strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
		h.writeGeminiInteractionSSE(c, clientCtx, opCtx, r, resp, creating)
		return
	}
	out, err := h.observeGeminiInteractionJSON(opCtx, r, resp)
	if err != nil {
		if creating {
			h.cleanupGeminiInteractionCreate(opCtx, r)
		}
		googleError(c, http.StatusBadGateway, "Failed to persist Gemini Interactions response")
		return
	}
	if err = h.geminiInteractionService.Settle(opCtx, r); err != nil {
		googleError(c, http.StatusServiceUnavailable, "Interaction settlement is pending")
		return
	}
	if clientCtx.Err() == nil {
		c.Data(resp.StatusCode, "application/json", out)
	}
}

func (h *GatewayHandler) observeGeminiInteractionJSON(ctx context.Context, r *service.GeminiInteraction, resp *http.Response) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(resp.Body, geminiInteractionMaxResponse+1))
	if err != nil || len(body) > geminiInteractionMaxResponse {
		return nil, errors.New("invalid interaction response size")
	}
	if !gjson.ValidBytes(body) || !gjson.ParseBytes(body).IsObject() || gjson.GetBytes(body, "id").Type != gjson.String || gjson.GetBytes(body, "id").String() == "" {
		return nil, errors.New("invalid interaction response ID")
	}
	return h.geminiInteractionService.Observe(ctx, r, body)
}

// SSE 按完整事件解析，多行 data 合并后再落库；断流的半个事件不能触发结算。
func (h *GatewayHandler) writeGeminiInteractionSSE(c *gin.Context, clientCtx, opCtx context.Context, r *service.GeminiInteraction, resp *http.Response, creating bool) {
	scanner := bufio.NewScanner(io.LimitReader(resp.Body, geminiInteractionMaxResponse+1))
	scanner.Buffer(make([]byte, 64<<10), geminiInteractionMaxResponse+1)
	var lines, data []string
	var pending bytes.Buffer
	total, started, failed, writable := 0, false, false, true
	write := func(payload []byte) {
		if !writable || clientCtx.Err() != nil {
			return
		}
		if !started {
			c.Header("Content-Type", "text/event-stream")
			c.Header("Cache-Control", "no-cache")
			c.Header("X-Accel-Buffering", "no")
			c.Status(resp.StatusCode)
			started = true
		}
		if _, err := c.Writer.Write(payload); err != nil {
			writable = false
			return
		}
		c.Writer.Flush()
	}
	for scanner.Scan() {
		line := scanner.Text()
		total += len(line) + 1
		if total > geminiInteractionMaxResponse {
			failed = true
			break
		}
		if line != "" {
			lines = append(lines, line)
			if strings.HasPrefix(line, "data:") {
				data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
			}
			continue
		}
		var frame bytes.Buffer
		if len(data) > 0 {
			payload := []byte(strings.Join(data, "\n"))
			out, err := h.geminiInteractionService.Observe(opCtx, r, payload)
			if err != nil {
				if creating {
					h.cleanupGeminiInteractionCreate(opCtx, r)
				}
				failed = true
				break
			}
			if err = h.geminiInteractionService.Settle(opCtx, r); err != nil {
				failed = true
				break
			}
			wroteData := false
			for _, original := range lines {
				if strings.HasPrefix(original, "data:") {
					if !wroteData {
						for _, part := range bytes.Split(out, []byte("\n")) {
							frame.WriteString("data: ")
							frame.Write(part)
							frame.WriteByte('\n')
						}
						wroteData = true
					}
				} else {
					frame.WriteString(original)
					frame.WriteByte('\n')
				}
			}
		} else {
			for _, original := range lines {
				frame.WriteString(original)
				frame.WriteByte('\n')
			}
		}
		frame.WriteByte('\n')
		pending.Write(frame.Bytes())
		if r.UpstreamID != "" {
			write(pending.Bytes())
			pending.Reset()
		}
		lines, data = nil, nil
	}
	if scanner.Err() != nil || len(lines) > 0 {
		failed = true
	}
	if r.UpstreamID == "" {
		failed = true
	}
	if failed && clientCtx.Err() == nil {
		if !started {
			googleError(c, http.StatusBadGateway, "Invalid Gemini Interactions event stream")
		} else {
			write([]byte("event: error\ndata: {\"error\":{\"code\":502,\"message\":\"Gemini Interactions stream interrupted\"}}\n\n"))
		}
	}
	if failed {
		slog.Warn("Gemini Interactions 流未完整读取，保留待恢复任务", "interaction_id", r.PublicID)
	}
}

// 已知资源 ID 但不能持久化时尽力停止生成；不重建、不换号，也不假定取消等于已结算。
func (h *GatewayHandler) cleanupGeminiInteractionCreate(ctx context.Context, r *service.GeminiInteraction) {
	slog.Warn("Gemini Interactions 创建响应未持久化", "interaction_id", r.PublicID)
	if r.UpstreamID == "" {
		return
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	account, err := h.geminiInteractionService.Account(cleanupCtx, r.AccountID)
	if err != nil || !service.IsGeminiInteractionAccount(account) {
		return
	}
	resp, err := h.geminiInteractionService.Forward(cleanupCtx, account, http.MethodPost, r.UpstreamID, "cancel", nil, r.Revision, nil)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return
	}
	if _, err = h.observeGeminiInteractionJSON(cleanupCtx, r, resp); err != nil {
		return
	}
	if err = h.geminiInteractionService.Settle(cleanupCtx, r); err != nil {
		slog.Warn("Gemini Interactions 取消后的结算等待恢复", "interaction_id", r.PublicID)
	}
}

// 只构造审查视图，不将 Models 协议字段发往 Interactions 上游。
func geminiInteractionAuditBody(request gjson.Result) []byte {
	parts := make([]any, 0)
	var collect func(gjson.Result)
	collect = func(v gjson.Result) {
		if v.Type == gjson.String {
			parts = append(parts, map[string]any{"text": v.String()})
			return
		}
		if v.IsArray() {
			v.ForEach(func(_, child gjson.Result) bool { collect(child); return true })
			return
		}
		if !v.IsObject() {
			return
		}
		if text := v.Get("text"); text.Type == gjson.String {
			parts = append(parts, map[string]any{"text": text.String()})
		}
		if nativeParts := v.Get("parts"); nativeParts.IsArray() {
			collect(nativeParts)
		}
		if v.Get("inlineData").Exists() || v.Get("inline_data").Exists() || v.Get("fileData").Exists() || v.Get("file_data").Exists() {
			parts = append(parts, json.RawMessage(v.Raw))
		}
		if content := v.Get("content"); content.Exists() {
			collect(content)
		}
		mime, data, uri := v.Get("mime_type").String(), v.Get("data").String(), v.Get("uri").String()
		if mime != "" && data != "" {
			parts = append(parts, map[string]any{"inlineData": map[string]string{"mimeType": mime, "data": data}})
		}
		if uri != "" {
			parts = append(parts, map[string]any{"fileData": map[string]string{"mimeType": mime, "fileUri": uri}})
		}
	}
	input := request.Get("input")
	var contents []any
	conversation := false
	if input.IsArray() {
		input.ForEach(func(_, turn gjson.Result) bool {
			if turn.Get("role").Exists() {
				conversation = true
				return false
			}
			return true
		})
	}
	if conversation {
		// 保留轮次角色，让现有审查器仍只检查最新用户输入，而非把历史回答改成用户输入。
		input.ForEach(func(_, turn gjson.Result) bool {
			parts = nil
			collect(turn)
			role := turn.Get("role").String()
			if role == "" {
				role = "user"
			}
			if role == "assistant" {
				role = "model"
			}
			contents = append(contents, map[string]any{"role": role, "parts": parts})
			return true
		})
	} else {
		collect(input)
		contents = []any{map[string]any{"role": "user", "parts": parts}}
	}
	view := map[string]any{"contents": contents}
	if system := request.Get("system_instruction"); system.Type == gjson.String {
		view["systemInstruction"] = map[string]any{"parts": []any{map[string]string{"text": system.String()}}}
	}
	body, _ := json.Marshal(view)
	return body
}
