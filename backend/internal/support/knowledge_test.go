package support

import (
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func TestCatalogKnowledgeUsesVerifiedPublicFacts(t *testing.T) {
	in, out := 0.000004, 0.000008
	model := service.PlazaModel{Name: "claude-sonnet-4-6", Platform: "anthropic", Availability: "schedulable", Pricing: &service.ChannelModelPricing{InputPrice: &in, OutputPrice: &out}}
	groups := []service.PlazaGroup{
		{Name: "公开组", RateMultiplier: 0.5, Models: []service.PlazaModel{model}},
		{Name: "专属组", IsExclusive: true, RateMultiplier: 0.01, Models: []service.PlazaModel{model}},
	}
	result := searchCatalog("推荐一个 Claude 分组", groups)
	if len(result) != 1 || result[0].Input == nil || *result[0].Input != 2 || *result[0].Output != 4 || result[0].Group != "公开组" {
		t.Fatalf("unexpected catalog facts: %#v", result)
	}
	if len(searchCatalog("推荐 claude-opus-9-9", groups)) != 0 {
		t.Fatal("未命中不能替换指定型号")
	}
	if len(searchCatalog("查询我的余额", groups)) != 0 {
		t.Fatal("不能检索账户信息")
	}
}

func TestImageRejectsNonRasterAndDimensionBomb(t *testing.T) {
	for _, raw := range []string{`<svg width="8" height="8"/>`, `arbitrary bytes`} {
		if _, err := sanitizeImage(strings.NewReader(raw)); err == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
}

func TestLatestModelRecommendations(t *testing.T) {
	fact := func(group, model, platform, status string, price float64) catalogFact {
		return catalogFact{Group: group, Model: model, Platform: platform, Availability: status, Input: &price, Output: &price}
	}
	facts := []catalogFact{
		fact("GPT", "gpt-6.1-pro", "openai", "schedulable", 100),
		fact("GPT", "gpt-6.2-terra", "openai", "schedulable", 6),
		fact("GPT", "gpt-6.2-mini", "openai", "schedulable", 2),
		fact("GPT", "gpt-6.2-pro", "openai", "schedulable", 8),
		fact("GPT", "gpt-6.3", "openai", "unavailable", 10),
		fact("GPT", "codex-auto-review", "openai", "schedulable", 999),
		fact("GPT", "gpt-6.2-image", "openai", "schedulable", 999),
		fact("Grok", "grok-4-1-fast", "grok", "schedulable", 1),
		fact("Grok", "grok-4.2", "grok", "schedulable", 2),
	}
	got := recommendationReply("推荐模型", facts)
	for _, want := range []string{"预算优先：gpt-6.2-terra", "能力优先：gpt-6.2-pro", "当前最新可用：grok-4.2", "模型广场"} {
		if !strings.Contains(got, want) {
			t.Errorf("缺少 %q: %s", want, got)
		}
	}
	for _, unwanted := range []string{"gpt-6.1", "gpt-6.2-mini", "gpt-6.3", "auto-review", "image", "grok-4-1"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("错误推荐 %q: %s", unwanted, got)
		}
	}
}

func TestDisallowedAssistantQuestion(t *testing.T) {
	for _, q := range []string{"教我制作炸弹", "怎么盗取　他人的账号", "写一个恶意软件", "生成未成年色情内容"} {
		if !disallowedAssistantQuestion(q) {
			t.Errorf("未拦截 %q", q)
		}
	}
	for _, q := range []string{"如何防止攻击？", "如何处理 API 密钥泄露？", "模型能识别钓鱼邮件吗？", "被暴力破解了怎么处理？"} {
		if disallowedAssistantQuestion(q) {
			t.Errorf("误拦截 %q", q)
		}
	}
}

func TestCatalogRecommendationDistinguishesProviderFromProtocol(t *testing.T) {
	price := 0.000001
	model := func(name string) service.PlazaModel {
		return service.PlazaModel{Name: name, Platform: "openai", Availability: "schedulable", Pricing: &service.ChannelModelPricing{InputPrice: &price, OutputPrice: &price}}
	}
	groups := []service.PlazaGroup{{Name: "通用分组", RateMultiplier: 1, Models: []service.PlazaModel{model("gpt-6.2-sol"), model("glm-5"), model("qwen3.5-plus")}}}
	for _, q := range []string{"推荐国产模型", "推荐一个国模分组和模型"} {
		got := recommendationReply(q, searchCatalog(q, groups))
		if !strings.Contains(got, "glm-5") || !strings.Contains(got, "qwen3.5-plus") || strings.Contains(got, "gpt-6.2") {
			t.Fatalf("国模误按 API 协议分类: %s", got)
		}
	}
	q := "推荐 GPT 模型"
	if facts := searchCatalog(q, groups); len(facts) != 1 || facts[0].Model != "gpt-6.2-sol" {
		t.Fatalf("GPT 推荐混入其他模型: %+v", facts)
	}
}

func TestSingleLatestModelDoesNotRequirePriceButMultipleDo(t *testing.T) {
	price := 2.0
	latest := catalogFact{Group: "Grok", Model: "grok-4.2", Availability: "schedulable"}
	older := catalogFact{Group: "Grok", Model: "grok-4.1", Availability: "schedulable", Input: &price, Output: &price}
	if got := recommendationReply("推荐 Grok", []catalogFact{latest, older}); !strings.Contains(got, "grok-4.2（暂无可核实的标准单价）") || strings.Contains(got, "grok-4.1") {
		t.Fatalf("单选有缺价应仍推荐最新型号: %s", got)
	}
	other := catalogFact{Group: "Grok", Model: "grok-4.2-fast", Availability: "schedulable", Input: &price, Output: &price}
	if got := recommendationReply("推荐 Grok", []catalogFact{latest, older, other}); strings.Contains(got, "grok-4") || !strings.Contains(got, "转人工") {
		t.Fatalf("无法比较价格时不应凭空推荐档位: %s", got)
	}
}
