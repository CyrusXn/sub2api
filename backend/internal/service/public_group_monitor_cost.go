package service

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// publicMonitorCostCapture 只暂存主动监控响应中的 token usage，不保留响应正文。
type publicMonitorCostCapture struct {
	tokens     UsageTokens
	rawInput   int
	totalInput bool
	inputSeen  bool
	outputSeen bool
	complete   bool
}

func (c *publicMonitorCostCapture) observe(frame string, terminal bool) {
	if c == nil || !json.Valid([]byte(frame)) {
		return
	}
	root := gjson.Parse(frame)
	usage := root.Get("usage")
	if !usage.IsObject() {
		usage = root.Get("message.usage")
	}
	if !usage.IsObject() {
		usage = root.Get("response.usage")
	}
	if !usage.IsObject() {
		usage = root.Get("usageMetadata")
	}
	if !usage.IsObject() {
		usage = root.Get("response.usageMetadata")
	}
	if !usage.IsObject() {
		return
	}
	read := func(paths ...string) (int, bool) {
		for _, path := range paths {
			v := usage.Get(path)
			if v.Exists() && v.Type == gjson.Number && v.Num >= 0 && v.Num <= math.MaxInt32 && math.Trunc(v.Num) == v.Num {
				return int(v.Num), true
			}
		}
		return 0, false
	}
	if value, ok := read("prompt_tokens", "input_tokens", "promptTokenCount"); ok {
		c.rawInput = value
		c.inputSeen = true
		_, c.totalInput = read("prompt_tokens", "promptTokenCount")
		c.totalInput = c.totalInput || root.Get("response.usage").IsObject()
	}
	if value, ok := read("completion_tokens", "output_tokens", "candidatesTokenCount"); ok {
		c.tokens.OutputTokens = value
		c.outputSeen = true
	}
	if value, ok := read("prompt_tokens_details.cached_tokens", "input_tokens_details.cached_tokens", "cache_read_input_tokens", "cachedContentTokenCount"); ok {
		c.tokens.CacheReadTokens = value
	}
	if value, ok := read("cache_creation_input_tokens"); ok {
		c.tokens.CacheCreationTokens = value
	}
	if usage.Get("promptTokenCount").Exists() {
		if thoughts, ok := read("thoughtsTokenCount"); ok {
			c.tokens.OutputTokens, _ = read("candidatesTokenCount")
			c.tokens.OutputTokens += thoughts
			c.outputSeen = true
		}
	}
	c.tokens.InputTokens = c.rawInput
	if c.totalInput {
		// Claude 的 input_tokens 已排除缓存；其他协议的总输入需减去缓存。
		c.tokens.InputTokens = max(c.rawInput-c.tokens.CacheReadTokens, 0)
	}
	if terminal && c.inputSeen && c.outputSeen {
		c.complete = true
	}
}

func captureRecoveryModelTestUsage(c *gin.Context, frame string, terminal bool) {
	if result := recoveryModelTest(c); result != nil && result.captureCost {
		result.cost.observe(frame, terminal)
	}
}

func estimatePublicMonitorCost(billing *BillingService, account *Account, model string, requestedAt time.Time, capture publicMonitorCostCapture) *float64 {
	if billing == nil || account == nil || !capture.complete || !billing.HasIdentifiedPositiveTokenPricing(model) {
		return nil
	}
	cost, err := billing.CalculateCost(model, capture.tokens, resolveUpstreamCostRateMultiplier(account, requestedAt))
	if err != nil || cost == nil || math.IsNaN(cost.ActualCost) || math.IsInf(cost.ActualCost, 0) || cost.ActualCost < 0 {
		return nil
	}
	value := cost.ActualCost
	return &value
}

func parsePublicMonitorCostSources(values []string) ([]string, bool) {
	allowed := map[string]bool{"probe": true, "quiz": true}
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if !allowed[value] {
			return nil, false
		}
		if !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	return out, len(out) > 0
}

type PublicGroupMonitorCostSource struct {
	Source         string   `json:"source"`
	Attempts       int64    `json:"attempts"`
	PricedAttempts int64    `json:"priced_attempts"`
	Unpriced       int64    `json:"unpriced_attempts"`
	EstimatedCost  *float64 `json:"estimated_cost"`
}

type PublicGroupMonitorCostSummary struct {
	Start   time.Time                      `json:"start"`
	End     time.Time                      `json:"end"`
	Sources []PublicGroupMonitorCostSource `json:"sources"`
	Total   *float64                       `json:"total_estimated_cost"`
}

func (s *ChannelMonitorV2Service) PublicGroupMonitorCost(ctx context.Context, start, end time.Time, values []string) (*PublicGroupMonitorCostSummary, error) {
	sources, ok := parsePublicMonitorCostSources(values)
	if !ok || start.IsZero() || !end.After(start) {
		return nil, ErrPublicGroupMonitorConfig
	}
	rows, err := s.repo.ReadPublicGroupMonitorCost(ctx, start, end, sources)
	if err != nil {
		return nil, err
	}
	bySource := make(map[string]PublicGroupMonitorCostSource, len(rows))
	for _, row := range rows {
		bySource[row.Source] = row
	}
	out := &PublicGroupMonitorCostSummary{Start: start, End: end}
	var total float64
	for _, source := range sources {
		row := bySource[source]
		row.Source = source
		row.Unpriced = row.Attempts - row.PricedAttempts
		if row.EstimatedCost != nil {
			total += *row.EstimatedCost
			out.Total = &total
		}
		out.Sources = append(out.Sources, row)
	}
	return out, nil
}
