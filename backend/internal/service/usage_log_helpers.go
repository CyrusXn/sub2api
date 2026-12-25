package service

import "strings"

// applyRouteModelAudit 只补写审计字段。OriginalModel 参与渠道定价，Model 参与扣费防重，
// 两者都必须沿用改写后正常转发的值，不能用客户端的原型号替换。
func applyRouteModelAudit(log *UsageLog, key *APIKey) {
	if log == nil || key == nil {
		return
	}
	requested := strings.TrimSpace(key.RouteRequestedModel)
	target := strings.TrimSpace(key.RouteTargetModel)
	if requested == "" || target == "" || requested == target {
		return
	}

	chain := optionalStringValue(log.ModelMappingChain)
	if chain == "" {
		chain = target
	} else if !strings.HasPrefix(chain, target+"→") && chain != target {
		chain = target + "→" + chain
	}
	log.RequestedModel = requested
	chain = requested + "→" + chain
	if reason := strings.TrimSpace(key.RouteReason); reason != "" {
		chain += " [" + reason + "]"
	}
	log.ModelMappingChain = optionalTrimmedStringPtr(trimRunes(chain, 500))
}

func optionalTrimmedStringPtr(raw string) *string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

func optionalStringValue(value *string) string {
	if value == nil {
		return ""
	}
	return strings.TrimSpace(*value)
}

// coalesceRequestedReasoningEffort prefers the client-requested value and falls
// back to the effective/forwarded effort for historical or unmapped rows.
func coalesceRequestedReasoningEffort(requested, forwarded *string) *string {
	if trimmed := optionalStringValue(requested); trimmed != "" {
		return &trimmed
	}
	if trimmed := optionalStringValue(forwarded); trimmed != "" {
		return &trimmed
	}
	return nil
}

func forwardResultBillingModel(requestedModel, upstreamModel string) string {
	if trimmed := strings.TrimSpace(requestedModel); trimmed != "" {
		return trimmed
	}
	return strings.TrimSpace(upstreamModel)
}

func optionalInt64Ptr(v int64) *int64 {
	if v == 0 {
		return nil
	}
	return &v
}
