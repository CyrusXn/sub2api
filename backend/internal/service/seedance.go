package service

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	SeedanceEndpointCreate           GrokMediaEndpoint        = "seedance_create"
	SeedanceEndpointStatus           GrokMediaEndpoint        = "seedance_status"
	SeedanceEndpointDelete           GrokMediaEndpoint        = "seedance_delete"
	OpenAIEndpointCapabilitySeedance OpenAIEndpointCapability = "seedance"
)

func (e GrokMediaEndpoint) IsSeedance() bool {
	return e == SeedanceEndpointCreate || e == SeedanceEndpointStatus || e == SeedanceEndpointDelete
}

const seedancePrefix = "seedance:"

// SeedanceTaskKey 隔离不同供应商的任务归属和扣费记录。
func SeedanceTaskKey(id string) string { return seedancePrefix + strings.TrimSpace(id) }

// 0 仅表示未传；无效值不能被当作字段缺失而按创建时的较低规格结算。
func seedanceDuration(value gjson.Result) int {
	if !value.Exists() {
		return 0
	}
	seconds, err := strconv.ParseInt(value.Raw, 10, 32)
	if err != nil || seconds == 0 {
		return -2
	}
	return int(seconds)
}

func ParseSeedanceRequest(body []byte) (GrokMediaRequestInfo, error) {
	var info GrokMediaRequestInfo
	if !gjson.ValidBytes(body) || !gjson.ParseBytes(body).IsObject() {
		return info, fmt.Errorf("request body must be a JSON object")
	}
	model := gjson.GetBytes(body, "model")
	if model.Type != gjson.String || strings.TrimSpace(model.String()) == "" {
		return info, fmt.Errorf("model is required")
	}
	content := gjson.GetBytes(body, "content")
	if !content.IsArray() || len(content.Array()) == 0 {
		return info, fmt.Errorf("content must be a non-empty array")
	}
	info.Model = strings.TrimSpace(model.String())
	info.Resolution = strings.ToLower(strings.TrimSpace(gjson.GetBytes(body, "resolution").String()))
	info.DurationSeconds = seedanceDuration(gjson.GetBytes(body, "duration"))
	var texts []string
	for _, item := range content.Array() {
		switch item.Get("type").String() {
		case "text":
			texts = append(texts, item.Get("text").String())
		case "image_url":
			info.InputImageURLs = append(info.InputImageURLs, item.Get("image_url.url").String())
		}
	}
	info.Prompt = strings.Join(texts, "\n")
	return info, nil
}

// 按秒卡有分档时必须明确命中正价，不能用默认价或其他分辨率兜底。
func seedancePriceTier(card *ChannelModelPricing, resolution string) (string, error) {
	switch resolution {
	case "480p", "720p", "1080p", "4k":
	default:
		return "", fmt.Errorf("missing or unsupported Seedance resolution")
	}
	if len(card.Intervals) == 0 && card.PerRequestPrice != nil && validCost(*card.PerRequestPrice) {
		return resolution, nil
	}
	if tier := card.GetTierByLabel(resolution); tier != nil && tier.PerRequestPrice != nil && validCost(*tier.PerRequestPrice) {
		return tier.TierLabel, nil
	}
	return "", fmt.Errorf("no Seedance price for this resolution")
}

// SeedanceBillingEstimate 在提交前校验分组价卡，并选择与结算一致的预估方式。
func SeedanceBillingEstimate(group *Group, info GrokMediaRequestInfo, body []byte) (InflightEstimateKind, error) {
	card := matchGroupModelPricing(group, info.Model)
	if card == nil || card.BillingMode != BillingModeVideo {
		return InflightEstimateVideo, nil
	}
	if gjson.GetBytes(body, "frames").Exists() {
		return 0, fmt.Errorf("Seedance per-second pricing requires duration instead of frames")
	}
	if info.DurationSeconds <= 0 && info.DurationSeconds != -1 {
		return 0, fmt.Errorf("Seedance duration must be a positive integer or -1")
	}
	if _, err := seedancePriceTier(card, info.Resolution); err != nil {
		return 0, err
	}
	// 回调可绕过查询结算；参考视频的计价与纯生成不同，当前价卡未覆盖。
	if gjson.GetBytes(body, "callback_url").String() != "" {
		return 0, fmt.Errorf("Seedance per-second billing requires polling instead of callback_url")
	}
	for _, item := range gjson.GetBytes(body, "content").Array() {
		if item.Get("type").String() == "video_url" || item.Get("video_url").Exists() || item.Get("role").String() == "reference_video" {
			return 0, fmt.Errorf("reference video is not supported by Seedance per-second pricing")
		}
	}
	return InflightEstimateSeedance, nil
}

// 仅对明确配置的分组视频价卡按秒计费，原生 Token 计费不推算用量。
func (r *OpenAIForwardResult) ApplySeedanceBilling(group *Group, pending *GrokVideoPendingBilling) error {
	card := matchGroupModelPricing(group, r.BillingModel)
	if card == nil || card.BillingMode != BillingModeVideo {
		if pending.SeedancePerSecond {
			return fmt.Errorf("missing Seedance per-second pricing for pending task")
		}
		return nil
	}
	if r.VideoDurationSeconds == 0 {
		r.VideoDurationSeconds = pending.VideoDurationSeconds
	}
	if r.VideoDurationSeconds <= 0 {
		return fmt.Errorf("missing valid Seedance completion duration")
	}
	if r.VideoResolution == "" {
		r.VideoResolution = pending.VideoResolution
	}
	if _, err := seedancePriceTier(card, r.VideoResolution); err != nil {
		return err
	}
	r.VideoCount = 1
	return nil
}

// 创建预估和实际扣费共用同一分档及秒数算法，不回落到 xAI 的价表。
func (s *BillingService) calculateSeedanceCost(input CostInput, resolution string, seconds int) (*CostBreakdown, error) {
	resolved := input.Resolved
	if resolved == nil || resolved.Source != PricingSourceGroup || resolved.Mode != BillingModeVideo || seconds <= 0 {
		return nil, fmt.Errorf("missing Seedance per-second pricing or duration")
	}
	tier, err := seedancePriceTier(resolved.channelPricing, resolution)
	if err != nil {
		return nil, err
	}
	input.UsageUnits = float64(seconds)
	input.SizeTier = tier
	return s.CalculateCostUnified(input)
}

func buildSeedanceURL(base string, endpoint GrokMediaEndpoint, taskID string) (string, error) {
	base = strings.TrimRight(base, "/")
	// Accept an origin, a proxy prefix, or the full Ark API base.
	if !strings.HasSuffix(base, "/v3") && !strings.HasSuffix(base, "/v1") {
		base += "/api/v3"
	}
	base += "/contents/generations/tasks"
	if endpoint != SeedanceEndpointCreate {
		if err := validateUpstreamPathSegment("Seedance task ID", taskID); err != nil || strings.TrimSpace(taskID) == "" {
			return "", fmt.Errorf("invalid Seedance task ID")
		}
		base += "/" + taskID
	}
	return base, nil
}

// ForwardSeedance preserves the Ark protocol, including multimodal content and
// future fields. Only model is rewritten using the account's configured mapping.
func (s *OpenAIGatewayService) ForwardSeedance(ctx context.Context, c *gin.Context, account *Account, endpoint GrokMediaEndpoint, taskID string, body []byte, onSucceeded func(*OpenAIForwardResult) error) (*OpenAIForwardResult, error) {
	if !account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilitySeedance) || !endpoint.IsSeedance() {
		return nil, fmt.Errorf("seedance requires an OpenAI API key account with a custom base URL")
	}
	base, err := s.validateUpstreamBaseURL(account.GetCredential("base_url"))
	if err != nil {
		return nil, err
	}
	target, err := buildSeedanceURL(base, endpoint, strings.TrimPrefix(taskID, seedancePrefix))
	if err != nil {
		return nil, err
	}
	model, upstreamModel := "", ""
	var info GrokMediaRequestInfo
	method := http.MethodGet
	switch endpoint {
	case SeedanceEndpointCreate:
		info, err = ParseSeedanceRequest(body)
		if err != nil {
			return nil, err
		}
		model = info.Model
		upstreamModel = account.GetMappedModel(model)
		body, err = sjson.SetBytes(body, "model", upstreamModel)
		if err != nil {
			return nil, err
		}
		method = http.MethodPost
	case SeedanceEndpointDelete:
		method = http.MethodDelete
	}
	token := strings.TrimSpace(account.GetCredential("api_key"))
	if token == "" {
		return nil, fmt.Errorf("seedance account missing api_key")
	}
	started := time.Now()
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	account.ApplyHeaderOverrides(req.Context(), req.Header)
	proxy := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxy = account.Proxy.URL()
	}
	resp, err := s.httpUpstream.Do(req, proxy, account.ID, account.Concurrency)
	SetOpsLatencyMs(c, OpsUpstreamLatencyMsKey, time.Since(started).Milliseconds())
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	responseBody, err := ReadUpstreamResponseBody(resp.Body, s.cfg, c, openAITooLargeError)
	if err != nil {
		return nil, err
	}
	// Do not retry ambiguous asynchronous creates: the upstream may already have
	// accepted a billable job. Preserve native error codes and response bodies.
	if resp.StatusCode >= 300 {
		writeGrokMediaResponse(c, resp, responseBody, s.responseHeaderFilter)
		return nil, fmt.Errorf("seedance upstream status %d", resp.StatusCode)
	}
	result := &OpenAIForwardResult{Model: model, BillingModel: model, UpstreamModel: upstreamModel, Duration: time.Since(started), ResponseHeaders: resp.Header.Clone()}
	if endpoint == SeedanceEndpointCreate {
		id := strings.TrimSpace(gjson.GetBytes(responseBody, "id").String())
		if id == "" {
			return nil, fmt.Errorf("seedance create response missing task ID")
		}
		result.ResponseID = SeedanceTaskKey(id)
		result.VideoResolution = info.Resolution
		result.VideoDurationSeconds = info.DurationSeconds
	}
	if endpoint == SeedanceEndpointStatus {
		result.ResponseID = taskID
		result.UpstreamModel = gjson.GetBytes(responseBody, "model").String()
		if gjson.GetBytes(responseBody, "status").String() == "succeeded" {
			result.Usage.OutputTokens = max(0, int(gjson.GetBytes(responseBody, "usage.completion_tokens").Int()))
			result.VideoDurationSeconds = seedanceDuration(gjson.GetBytes(responseBody, "duration"))
			result.VideoResolution = strings.ToLower(strings.TrimSpace(gjson.GetBytes(responseBody, "resolution").String()))
			// 在交付成片前校验结算条件，避免把不可定价的成功结果直接透传。
			if onSucceeded != nil {
				if err := onSucceeded(result); err != nil {
					return nil, err
				}
			}
		}
	}
	writeGrokMediaResponse(c, resp, responseBody, s.responseHeaderFilter)
	return result, nil
}
