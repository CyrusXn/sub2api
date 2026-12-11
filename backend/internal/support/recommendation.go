package support

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

var modelGenerationPattern = regexp.MustCompile(`^(gpt|claude|gemini|grok|deepseek|qwen|kimi|glm|doubao|minimax|mistral|llama)[-_]?(?:(?:opus|sonnet|haiku|fable|seed)[-_])?[vkm]?([0-9]{1,2})(?:[._-]([0-9]{1,2}))?(?:[._-]([0-9]{1,2}))?(?:$|[-_])`)

func familyModelPrefix(platform string) string {
	switch platform {
	case "openai":
		return "gpt"
	case "anthropic":
		return "claude"
	default:
		return platform
	}
}

func isDomesticModel(name string) bool {
	for _, family := range []string{"deepseek", "qwen", "kimi", "glm", "doubao", "minimax"} {
		if strings.HasPrefix(name, family) {
			return true
		}
	}
	return false
}

func recommendationIntent(q string) bool {
	q = strings.ToLower(q)
	return catalogIntent(q) && !privateOrCaseIntent(q) && !modelTerm.MatchString(q) &&
		mentions(q, "推荐", "怎么选", "哪个", "性价比", "预算优先", "能力优先", "最便宜", "recommend", "which", "budget", "capability first") &&
		!mentions(q, "生图", "视频", "音频", "image", "video", "audio")
}

func modelGeneration(model string) (string, []int) {
	name := strings.ToLower(model)
	if !service.IsModelQualityTextModel(name) || mentions(name, "review", "moderation", "sora", "realtime") {
		return "", nil
	}
	parts := modelGenerationPattern.FindStringSubmatch(name)
	if parts == nil {
		return "", nil // 无法从站内型号确认代际，不能把它猜成最新。
	}
	generation := make([]int, 3)
	for i, part := range parts[2:] {
		generation[i], _ = strconv.Atoi(part)
	}
	return parts[1], generation
}

func recommendationReply(query string, facts []catalogFact) string {
	type family struct {
		generation []int
		models     []catalogFact
	}
	type groupFamily struct{ name, platform string }
	groups := map[groupFamily]*family{}
	for _, item := range facts {
		if item.Availability != "schedulable" {
			continue
		}
		platform, generation := modelGeneration(item.Model)
		if platform == "" {
			continue
		}
		key := groupFamily{item.Group, platform}
		current := groups[key]
		if current == nil || slices.Compare(generation, current.generation) > 0 {
			current = &family{generation: generation}
			groups[key] = current
		}
		if slices.Equal(current.generation, generation) {
			current.models = append(current.models, item)
		}
	}
	var lines []string
	keys := make([]groupFamily, 0, len(groups))
	for key := range groups {
		keys = append(keys, key)
	}
	q := strings.ToLower(query)
	budget := mentions(q, "预算优先", "最便宜", "budget")
	power := mentions(q, "能力优先", "capability first")
	compare := mentions(q, "都", "对比", "compare")
	budgetOnly, powerOnly := budget && !power && !compare, power && !budget && !compare
	sort.Slice(keys, func(i, j int) bool {
		left, right := groups[keys[i]], groups[keys[j]]
		if order := slices.Compare(left.generation, right.generation); keys[i].platform == keys[j].platform && order != 0 {
			return order > 0
		}
		if keys[i].platform != keys[j].platform {
			return keys[i].platform < keys[j].platform
		}
		if left.models[0].Rate != right.models[0].Rate {
			return left.models[0].Rate < right.models[0].Rate
		}
		return keys[i].name < keys[j].name
	})
	for _, key := range keys {
		items := groups[key].models
		validPrice := func(p *float64) bool { return p != nil && *p >= 0 && !math.IsInf(*p, 0) && !math.IsNaN(*p) }
		var priced []catalogFact
		seen := map[string]bool{}
		for _, item := range items {
			name := strings.ToLower(item.Model)
			if (item.Mode == "" || item.Mode == string(service.BillingModeToken)) && validPrice(item.Input) && validPrice(item.Output) {
				if seen[name] {
					continue
				}
				seen[name] = true
				priced = append(priced, item)
			} else {
				priced = nil
				break
			}
		}
		if len(items) == 1 && len(priced) == 0 {
			lines = append(lines, fmt.Sprintf("「%s」\n当前最新可用：%s（暂无可核实的标准单价）", key.name, items[0].Model))
			if len(lines) == 4 {
				break
			}
			continue
		}
		// 缺少同代型号的可比报价时，不以不完整价格断言“最贵”或“第二贵”。
		if len(priced) == 0 {
			continue
		}
		sort.Slice(priced, func(i, j int) bool {
			a, b := priced[i], priced[j]
			if *a.Output != *b.Output {
				return *a.Output > *b.Output
			}
			if *a.Input != *b.Input {
				return *a.Input > *b.Input
			}
			return a.Model < b.Model
		})
		line := "「" + key.name + "」"
		format := func(label string, m catalogFact) string {
			return fmt.Sprintf("\n%s：%s（输入 %.5g / 输出 %.5g 元/百万 Token）", label, m.Model, *m.Input, *m.Output)
		}
		if len(priced) == 1 {
			line += format("当前最新可用", priced[0])
		} else {
			if !powerOnly {
				line += format("预算优先", priced[1])
			}
			if !budgetOnly {
				line += format("能力优先", priced[0])
			}
		}
		lines = append(lines, line)
		if len(lines) == 4 {
			break
		}
	}
	if len(lines) == 0 {
		return "目前无法从公开目录核实最新可用模型或比较它们的报价。请在「模型广场」核对，或点击「转人工」继续咨询。"
	}
	return strings.Join(lines, "\n\n") + "\n\n按分组内最新可调度型号比较：能力档取输出单价最高，预算档取第二高；输出同价则比较输入单价。能力档按价格定位，并非能力实测。所列价格是标准时段站内价，已计入分组倍率。其他分组和最新状态请查看「模型广场」。"
}
