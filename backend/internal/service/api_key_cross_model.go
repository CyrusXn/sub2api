package service

import (
	"context"
	"slices"
	"strings"
)

// CrossModelRequirements 不携带用户正文，只有入口确认可移植的请求才设置。
type CrossModelRequirements struct {
	InputBytes int64
	MaxOutput  int64
	Image      bool
	Reasoning  bool
}

// 账号归属来自配置目录；实际可用范围还要与密钥本轮复检通过的平台取交集。
// 不改变原有的声明等级，最终调度仍按账号 ID 复检。
func (k *APIKey) NarrowCrossModelDecision(d CompositeRouteDecision) (CompositeRouteDecision, bool) {
	if k == nil || k.Routing == nil || !d.Matched || k.Group == nil || k.Group.ID != d.GroupID || k.RouteTargetModel != d.PublicModel ||
		!k.Routing.CrossModelFallbackEnabled() || !k.Routing.AllowsRouteModel(d.PublicModel) {
		return CompositeRouteDecision{}, false
	}
	if d.TargetPlatform != "" {
		return d, slices.Contains(k.routePlatforms, d.TargetPlatform)
	}
	var eligible []string
	for _, p := range d.CandidatePlatforms {
		if slices.Contains(k.routePlatforms, p) {
			eligible = append(eligible, p)
		}
	}
	if len(eligible) == 0 {
		return CompositeRouteDecision{}, false
	}
	d.CandidatePlatforms = eligible
	if len(eligible) == 1 {
		d.Source, d.TargetPlatform, d.UpstreamModel = CompositeRouteSourceAccount, eligible[0], d.PublicModel
		d.CandidatePlatforms = nil
	}
	return d, true
}

func crossTextModel(m string) bool {
	if !IsModelQualityTextModel(m) || strings.ContainsAny(m, "*?\r\n\t :/#%") {
		return false
	}
	for _, s := range []string{"realtime", "transcri", "speech", "computer-use", "search", "research", "sora", "embed", "music", "ocr", "guard"} {
		if strings.Contains(strings.ToLower(m), s) {
			return false
		}
	}
	return true
}
func (q KeyRouteRequest) canCross() bool {
	return q.Cross != nil && !q.WebSocket && q.ForcePlatform == "" && q.tokenRequest() && !strings.HasSuffix(q.Path, "/systemone") && crossTextModel(q.Model)
}
func (r *CrossModelRequirements) fits(a *Account, model string) bool {
	meta, _ := a.GetUpstreamModelMetadata(a.GetMappedModel(model))
	if r.Image && !slices.Contains(meta.InputModalities, "image") {
		return false
	}
	if r.Reasoning && meta.Reasoning != nil && !*meta.Reasoning {
		return false
	}
	if meta.MaxOutputTokens > 0 && r.MaxOutput > meta.MaxOutputTokens {
		return false
	}
	// 按序列化字节保守估算，不截断用户历史。未同步窗口的账号只接受短上下文。
	limit := meta.ContextWindow
	if limit <= 0 {
		limit = meta.MaxContextWindow
	}
	if limit <= 0 {
		limit = 128 * 1024
	}
	return r.MaxOutput >= 0 && r.InputBytes > 0 && r.InputBytes <= limit && r.MaxOutput <= limit-r.InputBytes
}

func (s *APIKeyService) crossSourceDeclared(ctx context.Context, key *APIKey, groups []Group, q KeyRouteRequest) (bool, error) {
	p := key.Routing
	catalog, err := s.router.catalog(ctx, true)
	if err != nil {
		return false, err
	}
	for i := range groups {
		g := &groups[i]
		if !g.IsActive() || (g.ClaudeCodeOnly && !q.ClaudeCode) || (p.Mode == "manual" && !slices.Contains(p.GroupIDs, g.ID)) || (len(p.Providers) > 0 && !slices.Contains(p.Providers, routeProvider(g.Platform))) || slices.Contains(p.ExcludedGroupIDs, g.ID) {
			continue
		}
		if g.ModelAllowlist.Allows(q.Model) && slices.Contains(s.router.directoryModels(ctx, g, catalog[g.ID]), q.Model) {
			return true, nil
		}
	}
	return false, nil
}
