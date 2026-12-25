package domain

import "slices"

// APIKeyRouting 只保存用户意图。运行时命中的分组不写回密钥，避免并发请求互相覆盖。
type APIKeyRouting struct {
	// 新建路由由客户端默认提交 true，历史策略不能静默放宽模型和供应商范围。
	CrossModelFallback bool     `json:"cross_model_fallback,omitempty"`
	Mode               string   `json:"mode"`
	GroupIDs           []int64  `json:"group_ids,omitempty"`
	Preference         string   `json:"preference,omitempty"`
	Providers          []string `json:"providers,omitempty"`
	RequiredModels     []string `json:"required_models,omitempty"`
	ExcludedGroupIDs   []int64  `json:"excluded_group_ids,omitempty"`
	MinRate            *float64 `json:"min_rate,omitempty"`
	MaxRate            *float64 `json:"max_rate,omitempty"`
	FallbackGroupID    *int64   `json:"fallback_group_id,omitempty"`
}

func (p *APIKeyRouting) CrossModelFallbackEnabled() bool {
	return p != nil && p.CrossModelFallback
}

func (p *APIKeyRouting) AllowsRouteModel(m string) bool {
	return !p.CrossModelFallbackEnabled() || len(p.RequiredModels) == 0 || slices.Contains(p.RequiredModels, m)
}
func (p *APIKeyRouting) MatchesDirectory(models []string) bool {
	if p == nil {
		return true
	}
	if p.CrossModelFallbackEnabled() {
		return slices.ContainsFunc(models, p.AllowsRouteModel)
	}
	return !slices.ContainsFunc(p.RequiredModels, func(m string) bool { return !slices.Contains(models, m) })
}
