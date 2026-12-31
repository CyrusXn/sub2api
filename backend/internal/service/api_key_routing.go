package service

import (
	"context"
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

type APIKeyRouting = domain.APIKeyRouting

var errRouteInvalid = infraerrors.BadRequest("INVALID_KEY_ROUTING", "请检查分组顺序、选路偏好、模型、黑名单和倍率范围")
var errRouteEmpty = infraerrors.BadRequest("NO_KEY_ROUTE", "没有满足条件的可用分组，请调整筛选条件")

// 配置与实时结果分开：group_id 仅供旧版列表、非推理接口使用，不作为故障兜底。
type RoutingPreview struct {
	Models        []string           `json:"models"`
	GroupIDs      []int64            `json:"group_ids"`
	ModelsByGroup map[int64][]string `json:"models_by_group,omitempty"`
	DirectoryOnly bool               `json:"directory_only,omitempty"`
}

type KeyRouteRequest struct {
	Model, Path, ForcePlatform string
	WebSocket, ClaudeCode      bool
	Cross                      *CrossModelRequirements
	SkipGroups                 []int64
	alternatives               bool
}

type keyRouteSchedulingKey struct{}

// WithKeyRouteScheduling 让组内选号及粘性复检沿用选组时的凭据要求，不改变旧密钥的调度行为。
func WithKeyRouteScheduling(ctx context.Context) context.Context {
	return context.WithValue(ctx, keyRouteSchedulingKey{}, map[int64]struct{}(nil))
}

// 只传递本次请求最终复检过的账号编号，不把请求内容写进账号或密钥缓存。
func (k *APIKey) WithRouteScheduling(ctx context.Context) context.Context {
	return context.WithValue(ctx, keyRouteSchedulingKey{}, k.routeAccountIDs)
}

// 仅有模型目录的 APIKey 账号不能转发请求；OAuth（含影子账号）仍走原有凭据流程。
func (a *Account) missingRouteCredential() bool {
	return a.Type == AccountTypeAPIKey && strings.TrimSpace(a.GetCredential("api_key")) == ""
}

func (a *Account) blockedByKeyRoute(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	ids, routed := ctx.Value(keyRouteSchedulingKey{}).(map[int64]struct{})
	_, eligible := ids[a.ID]
	return routed && (a.missingRouteCredential() || ids != nil && !eligible)
}

type keyRouter struct {
	accounts     AccountRepository
	monitor      *ChannelMonitorV2Service
	gateway      *GatewayService
	openAI       *OpenAIGatewayService
	pricing      *ModelPricingResolver
	scheduler    *SchedulerSnapshotService
	mu           sync.Mutex
	until        time.Time
	byGroup      map[int64][]*Account
	healthMu     sync.Mutex
	healthUntil  time.Time
	health       map[int64]float64
	historyMu    sync.Mutex
	historyUntil time.Time
	history      map[RouteSampleKey]RoutePerformance
}

type RouteSampleKey struct {
	AccountID int64
	Model     string
}

type RoutePerformance struct {
	FirstTokenMS, FailureRate, TokensPerSecond float64
}

type routeHistoryReader interface {
	RecentRoutePerformance(context.Context, time.Time) (map[RouteSampleKey]RoutePerformance, error)
}

// 高级调度关闭或节点刚重启时也需要真实首字。所有平台共享短缓存，避免每个请求聚合日志。
func (r *keyRouter) recentPerformance(ctx context.Context) map[RouteSampleKey]RoutePerformance {
	if r.gateway == nil {
		return nil
	}
	repo, ok := r.gateway.usageLogRepo.(routeHistoryReader)
	if !ok {
		return nil
	}
	r.historyMu.Lock()
	defer r.historyMu.Unlock()
	now := time.Now()
	if now.Before(r.historyUntil) {
		return r.history
	}
	readCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	data, err := repo.RecentRoutePerformance(readCtx, now.Add(-15*time.Minute))
	if err != nil {
		data = nil
	}
	r.history, r.historyUntil = data, now.Add(10*time.Second)
	return data
}

func (s *APIKeyService) ConfigureRouting(accounts AccountRepository, monitor *ChannelMonitorV2Service, gateway *GatewayService, openAI *OpenAIGatewayService, pricing *ModelPricingResolver, scheduler *SchedulerSnapshotService) {
	s.router = &keyRouter{accounts: accounts, monitor: monitor, gateway: gateway, openAI: openAI, pricing: pricing, scheduler: scheduler}
}

func validRouteIDs(ids []int64) bool {
	seen := map[int64]bool{}
	for _, id := range ids {
		if id <= 0 || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

// 仅兼容历史密钥保存的聚合筛选，新配置直接使用具体平台。
func routeProvider(platform string) string {
	switch {
	case platform == PlatformOpenAI || platform == PlatformAnthropic:
		return platform
	case domain.IsCNProviderPlatform(platform):
		return "domestic"
	default:
		return "other"
	}
}

func matchesRouteProviders(providers []string, platform string) bool {
	return len(providers) == 0 || slices.Contains(providers, platform) || slices.Contains(providers, routeProvider(platform))
}

func validateKeyRoute(p *APIKeyRouting) error {
	if p == nil || len(p.GroupIDs) > 100 || len(p.ExcludedGroupIDs) > 500 || len(p.RequiredModels) > 64 {
		return errRouteInvalid
	}
	if p.Mode == "manual" {
		if len(p.GroupIDs) == 0 || !validRouteIDs(p.GroupIDs) || p.Preference != "" || len(p.Providers)+len(p.RequiredModels)+len(p.ExcludedGroupIDs) > 0 || p.MinRate != nil || p.MaxRate != nil || p.FallbackGroupID != nil {
			return errRouteInvalid
		}
		return nil
	}
	if p.Mode != "smart" || len(p.GroupIDs) > 0 || !validRouteIDs(p.ExcludedGroupIDs) || (p.Preference != "economy" && p.Preference != "balanced" && p.Preference != "fast") {
		return errRouteInvalid
	}
	for i, provider := range p.Providers {
		if (!domain.IsGroupPlatform(provider) && provider != "domestic" && provider != "other") || slices.Contains(p.Providers[:i], provider) {
			return errRouteInvalid
		}
	}
	for _, v := range []*float64{p.MinRate, p.MaxRate} {
		if v != nil && validateAPIKeyLimit(*v) != nil {
			return errRouteInvalid
		}
	}
	if p.MinRate != nil && p.MaxRate != nil && *p.MinRate > *p.MaxRate {
		return errRouteInvalid
	}
	if p.FallbackGroupID != nil && (*p.FallbackGroupID <= 0 || slices.Contains(p.ExcludedGroupIDs, *p.FallbackGroupID)) {
		return errRouteInvalid
	}
	seen := map[string]bool{}
	for _, m := range p.RequiredModels {
		if m == "" || m != strings.TrimSpace(m) || len(m) > 256 || strings.ContainsAny(m, "*?") || seen[m] {
			return errRouteInvalid
		}
		seen[m] = true
	}
	return nil
}

func (s *APIKeyService) routeAnchor(ctx context.Context, userID int64, p *APIKeyRouting) (*int64, error) {
	if !s.KeyRoutingEnabled(ctx) {
		return nil, ErrKeyRoutingPaused
	}
	if err := validateKeyRoute(p); err != nil {
		return nil, err
	}
	if p.Mode == "manual" {
		groups, err := s.GetAvailableGroups(ctx, userID)
		if err != nil {
			return nil, err
		}
		for _, id := range p.GroupIDs {
			if !slices.ContainsFunc(groups, func(g Group) bool { return g.ID == id && g.IsActive() }) {
				return nil, ErrGroupNotAllowed
			}
		}
		return &p.GroupIDs[0], nil
	}
	preview, err := s.PreviewKeyRouting(ctx, userID, p)
	if err != nil {
		return nil, err
	}
	if len(preview.GroupIDs) == 0 {
		return nil, errRouteEmpty
	}
	return &preview.GroupIDs[0], nil
}

// 目录只用于缩小候选集合；真正发起请求前再读调度快照，不能用上次预览代替实时检查。
func (r *keyRouter) catalog(ctx context.Context, preview bool) (map[int64][]*Account, error) {
	// 编辑时与模型广场一样读取活跃账号的声明目录。不要把暂停账号写入实时调度缓存。
	if preview {
		accounts, err := r.accounts.ListActive(ctx)
		if err != nil {
			return nil, err
		}
		return indexRouteAccounts(accounts), nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if time.Now().Before(r.until) {
		return r.byGroup, nil
	}
	accounts, err := r.accounts.ListSchedulable(ctx)
	if err != nil {
		return nil, err
	}
	r.byGroup = indexRouteAccounts(accounts)
	r.until = time.Now().Add(3 * time.Second)
	return r.byGroup, nil
}

func indexRouteAccounts(accounts []Account) map[int64][]*Account {
	index := make(map[int64][]*Account)
	for i := range accounts {
		a := &accounts[i]
		a.PrepareSharedSnapshot()
		for _, id := range a.GroupIDs {
			index[id] = append(index[id], a)
		}
	}
	return index
}

func (r *keyRouter) directoryModels(ctx context.Context, g *Group, pool []*Account) []string {
	filter := r.gateway.ChannelModelFilter(ctx, &g.ID)
	var models []string
	for _, a := range pool {
		for _, m := range g.ModelAllowlist.FilterForListing(factoryAccountModelNames(a)) {
			if strings.TrimSpace(m) != "" && !strings.ContainsAny(m, "*?") && (filter == nil || filter(m)) {
				models = append(models, m)
			}
		}
	}
	slices.Sort(models)
	return slices.Compact(models)
}

func routeHealth(card PublicGroupMonitorCard, now time.Time) float64 {
	// 未监测、过期、单次答错都不能直接判定账号不可用。
	penalty := 0.35
	if h := card.Health; h != nil && now.Sub(h.CheckedAt) < 15*time.Minute {
		switch h.Status {
		case MonitorStatusOperational:
			penalty = 0
		case MonitorStatusDegraded:
			penalty = .55
		case MonitorStatusError:
			penalty = 1
		}
		if h.LatencyMs != nil {
			penalty += .4 * math.Min(1, float64(*h.LatencyMs)/10000)
		}
	}
	if card.Quiz != nil {
		total, failed := 0, 0
		for _, q := range *card.Quiz {
			if now.Sub(q.CheckedAt) > 24*time.Hour || q.Status == "unknown" {
				continue
			}
			total++
			if q.Status != MonitorStatusOperational || !publicGroupQuizCorrect(q.ResultText) {
				failed++
			}
			if total == 8 {
				break
			}
		}
		if total > 0 {
			penalty += float64(failed) / float64(total)
		}
	}
	return penalty
}

func (r *keyRouter) signals(ctx context.Context) map[int64]float64 {
	if r.monitor == nil {
		return nil
	}
	r.healthMu.Lock()
	defer r.healthMu.Unlock()
	now := time.Now()
	if now.Before(r.healthUntil) {
		return r.health
	}
	// 只读已有监测记录，不发起探针；监测故障不影响普通路由。
	readCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	cards, err := r.monitor.PublicGroupMonitorCards(readCtx, 3, true)
	r.health = map[int64]float64{}
	r.healthUntil = now.Add(30 * time.Second)
	if err == nil {
		for _, c := range cards {
			r.health[c.ID] = routeHealth(c, now)
		}
	}
	return r.health
}

func routeGroupAccount(g *Group, a *Account) bool {
	if g.Platform != PlatformComposite && a.Platform != g.Platform && !(a.Platform == PlatformAntigravity && (g.Platform == PlatformAnthropic || g.Platform == PlatformGemini) && a.IsMixedSchedulingEnabled()) {
		return false
	}
	return !g.RequirePrivacySet || a.IsPrivacySet()
}

func (q KeyRouteRequest) eligible(g *Group, a *Account) bool {
	if q.ForcePlatform != "" && a.Platform != q.ForcePlatform {
		return false
	}
	switch {
	case q.WebSocket:
		return a.Platform == PlatformOpenAI || a.Platform == PlatformGrok
	case strings.Contains(q.Path, "/v1beta/"):
		return a.Platform == PlatformGemini || a.Platform == PlatformAntigravity || q.alternatives && (domain.UsesOpenAIGateway(a.Platform) || a.Platform == PlatformAnthropic)
	case strings.Contains(q.Path, "/images/"):
		return g.AllowImageGeneration && (a.Platform == PlatformOpenAI || a.Platform == PlatformGrok)
	case strings.Contains(q.Path, "/videos"), strings.HasSuffix(q.Path, "/realtime"), strings.HasSuffix(q.Path, "/tts"), strings.HasSuffix(q.Path, "/stt"), strings.Contains(q.Path, "/custom-voices"), strings.HasSuffix(q.Path, "/x_search"), strings.HasSuffix(q.Path, "/web_search"):
		return a.Platform == PlatformGrok
	case strings.HasSuffix(q.Path, "/embeddings"), strings.HasSuffix(q.Path, "/moderations"):
		return a.Platform == PlatformOpenAI
	case strings.HasSuffix(q.Path, "/messages") && a.Platform == PlatformOpenAI:
		return g.AllowMessagesDispatch
	}
	return true
}

func routeSupports(ctx context.Context, g *Group, a *Account, model string) bool {
	if strings.ContainsAny(model, "*?") || !a.IsSchedulableForModelWithContext(ctx, model) || !a.IsModelSupported(model) {
		return false
	}
	// 通配规则不是具体型号；仅当分组明确展开了目录项时才接受通配映射。
	if mapping := a.GetModelMapping(); len(mapping) > 0 {
		if _, ok := mapping[model]; ok || !g.ModelAllowlist.Enabled {
			return ok
		}
	}
	return slices.Contains(g.ModelAllowlist.FilterForListing(factoryAccountModelNames(a)), model)
}

type routeCandidate struct {
	model               string
	group               *Group
	accounts            []*Account
	rate, cost, quality float64
	priceUnit           BillingMode
	fallback            bool
	models              []string
	loads               map[int64]*AccountLoadInfo
	threshold           *float64
}

func (q KeyRouteRequest) tokenRequest() bool {
	return q.WebSocket || strings.HasSuffix(q.Path, "/chat/completions") || strings.HasSuffix(q.Path, "/messages") || strings.HasSuffix(q.Path, "/responses") || strings.HasSuffix(q.Path, "/systemone") || strings.HasSuffix(q.Path, ":generateContent") || strings.HasSuffix(q.Path, ":streamGenerateContent")
}

func (r *keyRouter) match(ctx context.Context, g *Group, pool []*Account, p *APIKeyRouting, q KeyRouteRequest, collect bool, threshold *float64) *routeCandidate {
	filter := r.gateway.ChannelModelFilter(ctx, &g.ID)
	allowed := func(m string) bool { return g.ModelAllowlist.Allows(m) && (filter == nil || filter(m)) }
	if q.Model != "" && !allowed(q.Model) {
		return nil
	}
	c := &routeCandidate{model: q.Model, group: g, fallback: p.FallbackGroupID != nil && *p.FallbackGroupID == g.ID, threshold: threshold}
	eligible := make([]*Account, 0, len(pool))
	for _, a := range pool {
		if !a.IsSchedulable() || !routeGroupAccount(g, a) || a.missingRouteCredential() {
			continue
		}
		eligible = append(eligible, a)
		if !q.eligible(g, a) || (threshold != nil && profitControlRateVetoReason(a, *threshold) != "") {
			continue
		}
		if q.WebSocket && r.openAI != nil && !r.openAI.isOpenAIAccountTransportCompatible(a, OpenAIUpstreamTransportResponsesWebsocketV2Ingress) {
			continue
		}
		if q.Model != "" {
			if !routeSupports(ctx, g, a, q.Model) {
				continue
			}
			// 组内最终选号由原调度器完成，不能只检查其中一个账号的能力。
			if q.alternatives && !q.Cross.fits(a, q.Model) {
				continue
			}
			if (a.Platform == PlatformOpenAI || a.Platform == PlatformGrok) && r.openAI != nil {
				// 复用调度器对账号冷却、代理隔离、额度和渠道的准入，不能在这里抢槽。
				check := defaultOpenAIAccountScheduler{service: r.openAI}
				if !check.isAccountRequestCompatible(ctx, a, OpenAIAccountScheduleRequest{GroupID: &g.ID, RequestedModel: q.Model}) {
					continue
				}
			} else if gw := r.gateway; gw != nil && (!gw.isAccountSchedulableForWindowCost(ctx, a, false) || !gw.isAccountSchedulableForRPM(ctx, a, false) || gw.isStickyAccountUpstreamRestricted(ctx, &g.ID, a, q.Model)) {
				continue
			}
			c.accounts = append(c.accounts, a)
			continue
		}
		found := false
		for _, m := range g.ModelAllowlist.FilterForListing(factoryAccountModelNames(a)) {
			if !p.AllowsRouteModel(m) {
				continue
			}
			if m == "" || strings.ContainsAny(m, "*?") || !allowed(m) || !a.IsModelSupported(m) || !a.IsSchedulableForModelWithContext(ctx, m) {
				continue
			}
			found = true
			if !collect {
				break
			}
			c.models = append(c.models, m)
		}
		if found {
			c.accounts = append(c.accounts, a)
		}
	}
	if len(c.accounts) == 0 {
		return nil
	}
	if p.CrossModelFallbackEnabled() {
		return c
	}
	for _, model := range p.RequiredModels {
		if !allowed(model) || !slices.ContainsFunc(eligible, func(a *Account) bool { return routeSupports(ctx, g, a, model) }) {
			return nil
		}
	}
	return c
}

func (r *keyRouter) price(ctx context.Context, c *routeCandidate, rate float64, model string) {
	c.cost = rate
	if model == "" || r.pricing == nil {
		return
	}
	v := r.pricing.Resolve(ctx, PricingInput{Group: c.group, GroupID: &c.group.ID, Model: model})
	if v == nil {
		return
	}
	// 与渠道状态一致，文本按等量输入/输出比较，不把参考价当成最终账单。
	if v.BasePricing != nil {
		c.cost = rate * (v.BasePricing.InputPricePerToken + v.BasePricing.OutputPricePerToken)
		c.priceUnit = BillingModeToken
	} else if v.DefaultPerRequestPrice > 0 {
		c.cost = rate * v.DefaultPerRequestPrice
		c.priceUnit = v.Mode
	}
}

func (r *keyRouter) rank(ctx context.Context, candidates []*routeCandidate, p *APIKeyRouting, loads map[int64]*AccountLoadInfo, model string) {
	health := r.signals(ctx)
	var recent map[RouteSampleKey]RoutePerformance
	if (p.Preference == "fast" || (p.CrossModelFallbackEnabled() && p.Preference == "balanced")) && model != "" {
		recent = r.recentPerformance(ctx)
	}
	var stats *openAIAccountRuntimeStats
	if r.openAI != nil {
		if scheduler, ok := r.openAI.getOpenAIAccountScheduler(ctx).(*defaultOpenAIAccountScheduler); ok {
			stats = scheduler.stats
		}
	}
	var unit BillingMode
	comparable := true
	for _, c := range candidates {
		h, ok := health[c.group.ID]
		if !ok {
			h = .35
		}
		var performance float64
		for _, a := range c.accounts {
			if load := loads[a.ID]; load != nil {
				performance += math.Min(1, float64(load.LoadRate)/100)
			}
			fail, ms, known := stats.snapshot(a.ID)
			if p.Preference == "fast" || (p.CrossModelFallbackEnabled() && p.Preference == "balanced") {
				if sample, ok := recent[RouteSampleKey{a.ID, c.model}]; ok {
					fail = math.Max(fail, sample.FailureRate)
					if sample.FirstTokenMS > 0 {
						ms, known = sample.FirstTokenMS, true
					}
					if p.CrossModelFallbackEnabled() && sample.TokensPerSecond > 0 {
						performance += 15 / (30 + sample.TokensPerSecond)
					}
				}
				// 无样本不是零延迟；超过 10 秒的慢线路也应当继续区分。
				latency := .75
				if known {
					latency = 2 * ms / (ms + 10000)
				}
				performance += latency + 1.5*fail
			} else {
				performance += fail
				if known {
					performance += math.Min(1, ms/10000)
				}
			}
		}
		c.quality = h + performance/float64(max(1, len(c.accounts)))
		if !c.fallback {
			if unit == "" {
				unit = c.priceUnit
			}
			comparable = comparable && unit != "" && c.priceUnit == unit
		}
	}
	// 缺价或计费单位不同时统一比较倍率，避免把按次和按 token 的单价直接排序。
	maxCost := 0.0
	for _, c := range candidates {
		if c.fallback {
			continue
		}
		if !comparable {
			c.cost = c.rate
		}
		maxCost = math.Max(maxCost, c.cost)
	}
	score := func(c *routeCandidate) float64 {
		price := c.cost / math.Max(maxCost, 1e-12)
		switch p.Preference {
		case "economy":
			return price + .08*c.quality
		case "fast":
			return .08*price + c.quality
		default:
			return price + .65*c.quality
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if a.fallback != b.fallback {
			return !a.fallback
		}
		return score(a) < score(b)
	})
}

func (s *APIKeyService) PreviewKeyRouting(ctx context.Context, userID int64, p *APIKeyRouting) (*RoutingPreview, error) {
	if !s.KeyRoutingEnabled(ctx) {
		return nil, ErrKeyRoutingPaused
	}
	if err := validateKeyRoute(p); err != nil {
		return nil, err
	}
	groups, err := s.availableGroups(ctx, userID, true)
	if err != nil {
		return nil, err
	}
	_, preview, err := s.routes(ctx, userID, groups, p, KeyRouteRequest{}, true)
	return preview, err
}

func (s *APIKeyService) routes(ctx context.Context, userID int64, groups []Group, p *APIKeyRouting, q KeyRouteRequest, preview bool) ([]*routeCandidate, *RoutingPreview, error) {
	r := s.router
	if r == nil {
		return nil, nil, errRouteEmpty
	}
	catalog, err := r.catalog(ctx, preview)
	if err != nil {
		return nil, nil, err
	}
	var rates map[int64]float64
	if p.Mode == "smart" || (q.tokenRequest() && slices.ContainsFunc(groups, func(g Group) bool { return g.ProfitControlEnabled && slices.Contains(p.GroupIDs, g.ID) })) {
		rates, err = s.GetUserGroupRates(ctx, userID)
		if err != nil {
			return nil, nil, err
		}
	}
	result := &RoutingPreview{Models: []string{}, GroupIDs: []int64{}}
	byID := map[int64]*Group{}
	ids := []int64{}
	for i := range groups {
		g := &groups[i]
		if g.IsActive() && matchesRouteProviders(p.Providers, g.Platform) {
			byID[g.ID] = g
			ids = append(ids, g.ID)
		}
	}
	if p.Mode == "manual" {
		ids = p.GroupIDs
	}
	if preview {
		result.ModelsByGroup = make(map[int64][]string)
		if (p.FallbackGroupID != nil && byID[*p.FallbackGroupID] == nil) || slices.ContainsFunc(p.ExcludedGroupIDs, func(id int64) bool { return byID[id] == nil }) {
			return nil, nil, ErrGroupNotAllowed
		}
	}
	model := q.Model
	if model == "" && len(p.RequiredModels) > 0 {
		model = p.RequiredModels[0]
	}
	collect := strings.HasSuffix(q.Path, "/models")
	var candidates []*routeCandidate
	var directory []*routeCandidate
	var loadReq []AccountWithConcurrency
	seen := map[int64]bool{}
	now := time.Now()
	for _, id := range ids {
		g := byID[id]
		if g == nil || (g.ClaudeCodeOnly && q.Model != "" && !q.ClaudeCode && q.ForcePlatform == "") {
			continue
		}
		if slices.Contains(q.SkipGroups, id) {
			continue
		}
		rate, ok := rates[id]
		if !ok {
			rate = g.RateMultiplier
		}
		text, image := computePeakAwareMultipliers(&APIKey{Group: g}, rate, now)
		switch {
		case strings.Contains(q.Path, "/images/") || isOpenAIImageGenerationModel(model) || isImageGenerationModel(model):
			rate = image
		case strings.Contains(q.Path, "/videos"):
			rate = resolveVideoRateMultiplier(&APIKey{Group: g}, rate)
		default:
			rate = text
		}
		filtered := slices.Contains(p.ExcludedGroupIDs, id) || (p.MinRate != nil && rate < *p.MinRate) || (p.MaxRate != nil && rate > *p.MaxRate)
		if preview {
			models := r.directoryModels(ctx, g, catalog[id])
			if len(models) == 0 {
				continue
			}
			result.ModelsByGroup[id] = models
			result.Models = append(result.Models, models...)
			if !p.MatchesDirectory(models) {
				continue
			}
		}
		if filtered {
			continue
		}
		var threshold *float64
		if q.tokenRequest() && g.ProfitControlEnabled && profitControlPlatformSupported(g.Platform) {
			limit := clampProfitControlThreshold(text * (1 - g.ProfitMinMargin - g.ProfitSafetyBuffer))
			threshold = &limit
		}
		choices := []string{q.Model}
		if q.alternatives {
			choices = r.directoryModels(ctx, g, catalog[id])
		}
		for _, choice := range choices {
			attempt := q
			if q.alternatives {
				if choice == q.Model || !p.AllowsRouteModel(choice) || !crossTextModel(choice) {
					continue
				}
				attempt.Model = choice
			}
			c := r.match(ctx, g, catalog[id], p, attempt, collect, threshold)
			if c == nil {
				if preview {
					directory = append(directory, &routeCandidate{group: g, rate: rate, fallback: p.FallbackGroupID != nil && *p.FallbackGroupID == id})
				}
				continue
			}
			c.rate = rate
			if p.Mode == "smart" {
				priceModel := model
				if q.alternatives {
					priceModel = choice
				}
				r.price(ctx, c, rate, priceModel)
			}
			for _, a := range c.accounts {
				if !seen[a.ID] {
					loadReq = append(loadReq, AccountWithConcurrency{ID: a.ID, MaxConcurrency: a.EffectiveLoadFactor()})
					seen[a.ID] = true
				}
			}
			candidates = append(candidates, c)
		}
	}
	var loads map[int64]*AccountLoadInfo
	if s.concurrencyService != nil && len(loadReq) > 0 {
		loads, _ = s.concurrencyService.GetAccountsLoadBatch(ctx, loadReq)
	}
	if q.Model != "" {
		candidates = slices.DeleteFunc(candidates, func(c *routeCandidate) bool { return !routeHasCapacity(c.accounts, loads) })
		for _, c := range candidates {
			c.loads = loads
		}
	}
	// 仅配置预览可降级为按目录推荐；实际请求和 /models 绝不使用占位账号。
	if preview && len(candidates) == 0 && len(directory) > 0 {
		result.DirectoryOnly = true
		candidates = directory
		for _, c := range candidates {
			r.price(ctx, c, c.rate, model)
		}
	}
	if p.Mode == "smart" && len(candidates) > 1 {
		r.rank(ctx, candidates, p, loads, model)
	}
	for _, c := range candidates {
		result.GroupIDs = append(result.GroupIDs, c.group.ID)
		if !preview {
			result.Models = append(result.Models, c.models...)
		}
	}
	slices.Sort(result.Models)
	result.Models = slices.Compact(result.Models)
	return candidates, result, nil
}

func routeHasCapacity(accounts []*Account, loads map[int64]*AccountLoadInfo) bool {
	for _, a := range accounts {
		if l := loads[a.ID]; l == nil || a.Concurrency <= 0 || l.CurrentConcurrency < a.Concurrency {
			return true
		}
	}
	return false
}

func bindRoutedGroup(key *APIKey, g *Group) *APIKey {
	selected := *key
	// 分组旧版的跨组降级不能绕开密钥黑名单、顺序或倍率上限。
	group := *g
	group.FallbackGroupID = nil
	group.FallbackGroupIDOnInvalidRequest = nil
	selected.Group = &group
	selected.GroupID = &group.ID
	return &selected
}

// RefreshRoutedBillingGroup 按长连接实际命中组刷新定价，不能用密钥保存的首选组替代。
func (s *APIKeyService) RefreshRoutedBillingGroup(ctx context.Context, key *APIKey) *APIKey {
	if key == nil || key.Routing == nil || key.Group == nil || key.GroupID == nil || *key.GroupID != key.Group.ID {
		return key
	}
	g, err := s.groupRepo.GetByIDLite(ctx, key.Group.ID)
	if err != nil || g == nil || !g.IsActive() || g.ID != key.Group.ID || g.Platform != key.Group.Platform || g.SubscriptionType != key.Group.SubscriptionType {
		return key
	}
	return bindRoutedGroup(key, g)
}

// 仅在鉴权后、订阅和计费之前确定一次请求分组。不重放已经转发或已输出的请求。
func (s *APIKeyService) ResolveKeyRoute(ctx context.Context, key *APIKey, q KeyRouteRequest) (*APIKey, error) {
	if key.Routing == nil {
		return key, nil
	}
	if !s.KeyRoutingEnabled(ctx) {
		return nil, ErrKeyRoutingPaused
	}
	if err := validateKeyRoute(key.Routing); err != nil {
		return nil, err
	}
	groups, err := s.availableGroups(ctx, key.UserID, true)
	if err != nil {
		return nil, err
	}
	if q.Model != "" && !key.Routing.AllowsRouteModel(q.Model) {
		return nil, errRouteEmpty
	}
	selected, err := s.resolveRoutePass(ctx, key, groups, q)
	if err != errRouteEmpty || !key.Routing.CrossModelFallbackEnabled() || !q.canCross() {
		return selected, err
	}
	// 只有确实在授权分组里声明过的型号才允许替代，拼错的型号不能悄悄扣费。
	ok, err := s.crossSourceDeclared(ctx, key, groups, q)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errRouteEmpty
	}
	q.alternatives = true
	return s.resolveRoutePass(ctx, key, groups, q)
}

func (s *APIKeyService) resolveRoutePass(ctx context.Context, key *APIKey, groups []Group, q KeyRouteRequest) (*APIKey, error) {
	candidates, preview, err := s.routes(ctx, key.UserID, groups, key.Routing, q, false)
	if err != nil {
		return nil, err
	}
	for _, c := range candidates {
		g := c.group
		if q.Model != "" && s.router.scheduler != nil {
			var pool []Account
			if g.Platform == PlatformComposite {
				pool, err = s.router.accounts.ListSchedulableByGroupID(ctx, g.ID)
			} else {
				pool, _, err = s.router.scheduler.ListSchedulableAccounts(ctx, &g.ID, g.Platform, q.ForcePlatform != "")
			}
			if err != nil {
				return nil, err
			}
			current := make([]*Account, 0, len(pool))
			for i := range pool {
				if pool[i].matchesSchedulingGroup(&g.ID) {
					current = append(current, &pool[i])
				}
			}
			attempt := q
			attempt.Model = c.model
			fresh := s.router.match(ctx, g, current, key.Routing, attempt, false, c.threshold)
			if fresh == nil || !routeHasCapacity(fresh.accounts, c.loads) {
				continue
			}
			c.accounts = fresh.accounts
		}
		selected := bindRoutedGroup(key, g)
		if q.alternatives {
			selected.routeAccountIDs = make(map[int64]struct{}, len(c.accounts))
			for _, account := range c.accounts {
				selected.routeAccountIDs[account.ID] = struct{}{}
				if g.Platform == PlatformComposite && !slices.Contains(selected.routePlatforms, account.Platform) {
					selected.routePlatforms = append(selected.routePlatforms, account.Platform)
				}
			}
			selected.RouteRequestedModel = q.Model
			selected.RouteTargetModel = c.model
			selected.RouteReason = "cross_model_unavailable"
			if len(q.SkipGroups) > 0 {
				selected.RouteReason = "cross_model_retry"
			}
		}
		if strings.HasSuffix(q.Path, "/models") && q.Model == "" {
			selected.RouteModels = preview.Models
		}
		return selected, nil
	}
	return nil, errRouteEmpty
}
