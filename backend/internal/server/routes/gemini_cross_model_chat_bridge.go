package routes

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// 桥只消费鉴权后已选好的目标，不自行选组，也不改变原生 Gemini 和强制平台入口。
func routedGeminiV1BetaModels(native, openAIChat, genericChat gin.HandlerFunc, minOutput int, maxBody int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		key, ok := middleware.GetAPIKeyFromContext(c)
		if !ok || key == nil || key.RouteRequestedModel == "" || middleware.HasForcePlatform(c) {
			native(c)
			return
		}
		platform := getGroupPlatform(c)
		if platform == service.PlatformGemini {
			native(c)
			return
		}
		model, action, _ := strings.Cut(strings.TrimPrefix(c.Param("modelAction"), "/"), ":")
		if key.Group == nil {
			middleware.GoogleErrorWriter(c, http.StatusForbidden, "未分配可用分组")
			return
		}
		if platform == service.PlatformAntigravity && key.Group.Platform == service.PlatformComposite {
			if detected, _ := service.DetectModelPlatform(model); detected == service.PlatformGemini {
				native(c)
				return
			}
		}
		if key.Group.ClaudeCodeOnly || !key.Group.ModelAllowlist.Allows(model) ||
			key.RouteTargetModel != "" && key.RouteTargetModel != model ||
			key.Routing != nil && (!key.Routing.CrossModelFallbackEnabled() || !key.Routing.AllowsRouteModel(model)) {
			middleware.GoogleErrorWriter(c, http.StatusForbidden, "不允许使用该跨平台目标")
			return
		}
		candidates, pool := compositePoolCandidatePlatforms(c)
		if !(platform == service.PlatformComposite && pool) && !isOpenAICompatibleGatewayFamilyPlatform(platform) && platform != service.PlatformAnthropic && platform != service.PlatformAntigravity {
			middleware.GoogleErrorWriter(c, http.StatusBadRequest, "目标平台不支持 Chat 桥接")
			return
		}
		stream := action == "streamGenerateContent"
		if !stream && action != "generateContent" || strings.TrimSpace(model) != model || !service.IsSafeGeminiModelPathSegment(model) ||
			!service.IsModelQualityTextModel(model) || !service.IsModelQualityTextModel(key.RouteRequestedModel) ||
			c.Request.URL.Path != "/v1beta/models/"+model+":"+action {
			middleware.GoogleErrorWriter(c, http.StatusBadRequest, "仅支持文本模型的 generateContent 和 streamGenerateContent")
			return
		}
		if alt := c.Query("alt"); alt != "" && !(stream && alt == "sse") && !(!stream && alt == "json") {
			middleware.GoogleErrorWriter(c, http.StatusBadRequest, "跨平台仅支持 JSON 或 SSE 输出")
			return
		}
		body, err := httputil.ReadRequestBodyWithPrealloc(c.Request)
		if err != nil {
			const component = "gateway.gemini_cross_model"
			if !middleware.RejectRequestBodyReadError(c, component, err) {
				middleware.AbortWithRequestBodyReadFailure(c, component, err)
			}
			return
		}
		requestmodel.ResetRequestBody(c.Request, body)
		if service.GeminiImageGenerationDenied(key.Group, body, key.RouteRequestedModel, model) {
			middleware.GoogleErrorWriter(c, http.StatusBadRequest, service.ImageGenerationPermissionMessage())
			return
		}
		req, err := geminiNativeRequestToChat(body, model, stream, minOutput)
		if err != nil {
			middleware.GoogleErrorWriter(c, http.StatusBadRequest, err.Error())
			return
		}
		if (platform == service.PlatformAnthropic || slices.Contains(candidates, service.PlatformAnthropic)) && (req.TopP != nil || req.Temperature != nil || len(req.ToolChoice) > 0) {
			// Claude 部分型号禁止强制选工具或采样，在进入计费调度前用原桥校验。
			probe, err := apicompat.ChatCompletionsToResponses(req)
			if err == nil {
				_, err = apicompat.ResponsesToAnthropicRequest(probe)
			}
			if err != nil {
				middleware.GoogleErrorWriter(c, http.StatusBadRequest, "目标型号不支持所请求的工具或采样配置")
				return
			}
		}
		converted, err := json.Marshal(req)
		if err != nil {
			middleware.GoogleErrorWriter(c, http.StatusBadRequest, "无法转换 Gemini 请求")
			return
		}
		if maxBody > 0 && int64(len(converted)) > maxBody {
			middleware.GoogleErrorWriter(c, http.StatusRequestEntityTooLarge, "转换后的请求体过大")
			return
		}
		runGeminiChat(c, req, converted, func(c *gin.Context) {
			dispatchOpenAICompatibleGateway(c, openAIChat, genericChat)
		})
	}
}
