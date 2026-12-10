package support

import (
	"fmt"
	"sort"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// 目录推荐只引用公开、当前有可调度文本模型的分组；倍率只用于比价，不代表质量或稳定性。
func recommendGroup(query string, groups []service.PlazaGroup, isText func(string) bool) string {
	q := strings.ToLower(query)
	platform := ""
	switch {
	case strings.Contains(q, "claude"):
		platform = "anthropic"
	case strings.Contains(q, "gpt") || strings.Contains(q, "openai"):
		platform = "openai"
	default:
		return ""
	}

	// 如果访客指定了具体模型版本，只推荐确实包含该模型的分组，避免张冠李戴。
	modelTerms := make([]string, 0, 1)
	for _, token := range strings.FieldsFunc(q, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '.')
	}) {
		if strings.Contains(token, "-") && (strings.HasPrefix(token, "gpt-") || strings.HasPrefix(token, "claude-")) {
			modelTerms = append(modelTerms, token)
		}
	}

	type candidate struct {
		name  string
		rate  float64
		model string
	}
	candidates := make([]candidate, 0)
	for _, group := range groups {
		if group.IsExclusive {
			continue
		}
		var selected string
		for _, model := range group.Models {
			modelPlatform := model.Platform
			if modelPlatform == "" {
				modelPlatform = group.Platform
			}
			if modelPlatform != platform || model.Availability != "schedulable" || model.Pricing != nil && model.Pricing.BillingMode != "" && model.Pricing.BillingMode != service.BillingModeToken || !isText(model.Name) {
				continue
			}
			if len(modelTerms) > 0 {
				matched := false
				for _, term := range modelTerms {
					if strings.Contains(strings.ToLower(model.Name), term) {
						matched = true
						break
					}
				}
				if !matched {
					continue
				}
			}
			selected = model.Name
			break
		}
		if selected != "" {
			candidates = append(candidates, candidate{name: group.Name, rate: group.RateMultiplier, model: selected})
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].rate != candidates[j].rate {
			return candidates[i].rate < candidates[j].rate
		}
		return candidates[i].name < candidates[j].name
	})
	label := "GPT"
	if platform == "anthropic" {
		label = "Claude"
	}
	if len(candidates) == 0 {
		return fmt.Sprintf("目前无法从公开目录确认有支持%s文字模型且可调度的分组。请在「模型广场」筛选平台、模型和状态；需要进一步协助可转人工。", label)
	}
	limit := min(2, len(candidates))
	var out strings.Builder
	fmt.Fprintf(&out, "%s 如果优先考虑低倍率，可以先比较：", label)
	for i, item := range candidates[:limit] {
		if i > 0 {
			out.WriteString("；")
		}
		fmt.Fprintf(&out, "「%s」（分组倍率 %.4g，目录匹配模型 %s）", item.name, item.rate, item.model)
	}
	out.WriteString("。这只是按当前公开目录和倍率给出的比价起点，不代表模型能力或稳定性排名；选定具体模型后，请在「模型广场」核对该组支持状态和站内实付价格。复杂选型可以转人工咨询。")
	return out.String()
}

func quickKnowledgeAnswer(query string, groups []service.PlazaGroup) (string, bool) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" || strings.ContainsAny(q, "\n\r") {
		return "", false
	}
	// 仅匹配简短的站内通用问题，有工单、报错、进度或其他个案信息的交给 AI 或人工。
	for _, marker := range []string{"错误", "报错", "失败", "不对", "进度", "核查", "退款", "账单", "已经", "401", "403", "429", "timeout", "error", "failed", "status"} {
		if strings.Contains(q, marker) {
			return "", false
		}
	}
	if len([]rune(q)) > 100 {
		return "", false
	}
	if needsGroupRecommendation(q) {
		answer := recommendGroup(q, groups, isPublicTextModel)
		return answer, answer != ""
	}
	switch {
	case strings.Contains(q, "价格") || strings.Contains(q, "倍率") || strings.Contains(q, "怎么扣费") || strings.Contains(q, "how is pricing"):
		return "请在「模型广场」查看公开分组、模型和站内价格。分组倍率会影响实际价格，表中站内价格已计入适用倍率；站内显示的 $、余额及用量扣费均按人民币金额理解，官方参考价仍为美元。", true
	case strings.Contains(q, "接入") || strings.Contains(q, "api密钥") || strings.Contains(q, "怎么调用") || strings.Contains(q, "使用手册") || strings.Contains(q, "how do i get started"):
		return "接入步骤请打开页面右上角「使用手册」，按对应 SDK 或 API 示例配置 Base URL、API Key 和模型名。公开模型及分组支持情况可在「模型广场」核对。", true
	case strings.Contains(q, "体验额度") || strings.Contains(q, "免费额度") || strings.Contains(q, "试用") || strings.Contains(q, "how do i apply for trial credit"):
		return "体验额度需要登录后通过「联系人工客服领取」单独申请，并填写可搜索到的 QQ 号或微信号供人工核实；每个符合条件的账号不需重复申请，额度由人工核验处理。", true
	}
	return "", false
}

func needsGroupRecommendation(query string) bool {
	q := strings.ToLower(query)
	return (strings.Contains(q, "推荐") || strings.Contains(q, "哪个组") || strings.Contains(q, "哪个分组") || strings.Contains(q, "怎么选") || strings.Contains(q, "recommend")) &&
		(strings.Contains(q, "gpt") || strings.Contains(q, "openai") || strings.Contains(q, "claude"))
}

func isPublicTextModel(name string) bool {
	lower := strings.ToLower(name)
	for _, marker := range []string{"image", "dall-e", "sora", "video", "audio", "tts", "whisper", "embedding", "rerank"} {
		if strings.Contains(lower, marker) {
			return false
		}
	}
	return true
}
