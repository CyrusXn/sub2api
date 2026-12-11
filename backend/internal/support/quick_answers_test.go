package support

import (
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func TestQuickAnswerDoesNotReplaceTroubleshooting(t *testing.T) {
	for _, question := range []string{"我的 API Key 返回 401 怎么办", "扣费记录不对，帮我核查模型价格", "体验额度已经申请了，怎么查进度"} {
		if answer, ok := quickKnowledgeAnswer(question); ok {
			t.Errorf("case-specific question was replaced with FAQ: %s", answer)
		}
	}
}

func TestQuickGroupAnswerUsesOnlyPublicSchedulableGroups(t *testing.T) {
	group := func(name, platform, model, status string, rate float64, exclusive bool) service.PlazaGroup {
		price := 0.000001
		return service.PlazaGroup{Name: name, Platform: platform, RateMultiplier: rate, IsExclusive: exclusive, Models: []service.PlazaModel{{Name: model, Platform: platform, Availability: status, Pricing: &service.ChannelModelPricing{BillingMode: service.BillingModeToken, InputPrice: &price, OutputPrice: &price}}}}
	}
	groups := []service.PlazaGroup{
		group("不可调度组", "openai", "gpt-6.1-terra", "unavailable", 0.01, false),
		group("专属组", "openai", "gpt-6.1-terra", "schedulable", 0.02, true),
		group("GPT预算组", "openai", "gpt-6.1-terra", "schedulable", 0.06, false),
		group("Claude预算组", "anthropic", "claude-sonnet-4-6", "schedulable", 0.12, false),
		group("生图组", "openai", "gpt-image-2", "schedulable", 0.001, false),
	}
	for _, tc := range []struct{ question, expected string }{
		{"推荐一个 GPT 分组", "GPT预算组"},
		{"Claude 哪个分组更适合低成本", "Claude预算组"},
	} {
		answer := recommendationReply(tc.question, searchCatalog(tc.question, groups))
		if !strings.Contains(answer, tc.expected) || strings.Contains(answer, "不可调度组") || strings.Contains(answer, "专属组") || strings.Contains(answer, "生图组") {
			t.Fatalf("unexpected reply for %q: %q", tc.question, answer)
		}
		for _, query := range []string{"价格怎么算", "API密钥怎么接入", "怎么申请体验额度"} {
			if answer, ok := quickKnowledgeAnswer(query); !ok || answer == "" {
				t.Errorf("query %q got no local answer", query)
			}
		}
		if _, ok := quickKnowledgeAnswer("帮我分析程序架构并修复生产故障"); ok {
			t.Fatal("complex question should continue to AI or human support")
		}
	}
	if answer := recommendationReply("GPT-6.9 用哪个分组", searchCatalog("GPT-6.9 用哪个分组", groups)); strings.Contains(answer, "GPT预算组") {
		t.Fatalf("must not recommend another model for an explicit model ID: %q", answer)
	}
}
