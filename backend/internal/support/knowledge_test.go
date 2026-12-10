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
