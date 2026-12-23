package domain

// APIKeyRouting 只保存用户意图。运行时命中的分组不写回密钥，避免并发请求互相覆盖。
type APIKeyRouting struct {
	Mode             string   `json:"mode"`
	GroupIDs         []int64  `json:"group_ids,omitempty"`
	Preference       string   `json:"preference,omitempty"`
	Providers        []string `json:"providers,omitempty"`
	RequiredModels   []string `json:"required_models,omitempty"`
	ExcludedGroupIDs []int64  `json:"excluded_group_ids,omitempty"`
	MinRate          *float64 `json:"min_rate,omitempty"`
	MaxRate          *float64 `json:"max_rate,omitempty"`
	FallbackGroupID  *int64   `json:"fallback_group_id,omitempty"`
}
