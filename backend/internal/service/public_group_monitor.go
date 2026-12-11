package service

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
)

const publicGroupQuiz = `不使用任何外部工具回答以下问题：在一个黑色的袋子里放有三种口味的糖果，每种糖果有圆形和五角星两种形状，不同的形状靠手感可以分辨，因此可以预先决定各取多少颗。圆形糖果有苹果味 7 颗、桃子味 9 颗、西瓜味 8 颗；五角星糖果有苹果味 7 颗、桃子味 6 颗、西瓜味 4 颗。最少要取出多少颗，才能保证至少有一对圆形苹果味和五角星桃子味糖果，或者至少有一对圆形桃子味和五角星苹果味糖果？只输出一个十进制整数，不要解释。`

var ErrPublicGroupMonitorConfig = errors.New("分组、文字模型或检测时长无效")

type PublicGroupMonitorConfig struct {
	GroupID      int64  `json:"group_id"`
	Enabled      bool   `json:"enabled"`
	Model        string `json:"model"`
	Platform     string `json:"platform"`
	IdleMinutes  int    `json:"idle_minutes"`
	QuizMinutes  int    `json:"quiz_minutes"`
	QuizModel    string `json:"quiz_model"`
	QuizPlatform string `json:"quiz_platform"`
}

type PublicGroupMonitorModel struct {
	Model     string   `json:"model"`
	Platform  string   `json:"platform"`
	Available bool     `json:"available"`
	UnitPrice *float64 `json:"unit_price"`
}

type PublicGroupMonitorGroup struct {
	PublicGroupMonitorConfig
	Name           string                    `json:"name"`
	Provider       string                    `json:"provider"`
	RateMultiplier float64                   `json:"rate_multiplier"`
	Models         []PublicGroupMonitorModel `json:"models"`
}

type PublicGroupMonitorPoint struct {
	GroupID   int64     `json:"group_id"`
	Source    string    `json:"source"`
	Status    string    `json:"status"`
	LatencyMs *int64    `json:"latency_ms"`
	CheckedAt time.Time `json:"checked_at"`
	Model     string    `json:"model,omitempty"`
	Platform  string    `json:"platform,omitempty"`
}

type PublicGroupMonitorCard struct {
	ID             int64                      `json:"id"`
	Name           string                     `json:"name"`
	Provider       string                     `json:"provider"`
	RateMultiplier float64                    `json:"rate_multiplier"`
	Health         *PublicGroupMonitorPoint   `json:"health"`
	Traffic        *PublicGroupMonitorPoint   `json:"latest_traffic"`
	Last           *PublicGroupMonitorPoint   `json:"last_signal"`
	Timeline       []PublicGroupMonitorPoint  `json:"timeline"`
	Quiz           *[]PublicGroupMonitorPoint `json:"quiz,omitempty"`
}

type PublicGroupMonitorRepository interface {
	ListPublicGroupMonitorConfig(context.Context) (map[int64]PublicGroupMonitorConfig, error)
	SavePublicGroupMonitorConfigs(context.Context, []PublicGroupMonitorConfig) error
	ReadPublicGroupMonitor(context.Context, []PublicGroupMonitorGroup, time.Time, int) (map[int64][]PublicGroupMonitorPoint, error)
	CollectPublicGroupMonitor(context.Context, []PublicGroupMonitorGroup, time.Time) error
	ClaimPublicGroupMonitor(context.Context, PublicGroupMonitorGroup, time.Time, string) (bool, error)
	FinishPublicGroupMonitor(context.Context, PublicGroupMonitorPoint) error
}

func (s *ChannelMonitorV2Service) PublicGroupMonitorConfig(ctx context.Context) ([]PublicGroupMonitorGroup, error) {
	groups, err := s.publicMonitorFactory.ListGroups(ctx)
	if err != nil {
		return nil, err
	}
	configured, err := s.repo.ListPublicGroupMonitorConfig(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]PublicGroupMonitorGroup, 0, len(groups))
	for _, group := range groups {
		row := PublicGroupMonitorGroup{Name: group.Name, Provider: group.Platform, RateMultiplier: group.RateMultiplier, Models: make([]PublicGroupMonitorModel, 0, len(group.Models))}
		for _, m := range group.Models {
			if !s.publicMonitorFactory.isPublicMonitorText(m.Name) {
				continue
			}
			model := PublicGroupMonitorModel{Model: m.Name, Platform: m.Platform, Available: m.Availability == modelSchedulable}
			if m.Pricing != nil && (m.Pricing.BillingMode == BillingModeToken || m.Pricing.BillingMode == "") && m.Pricing.InputPrice != nil && m.Pricing.OutputPrice != nil {
				price := (*m.Pricing.InputPrice + *m.Pricing.OutputPrice) * group.RateMultiplier * 1_000_000
				model.UnitPrice = &price
			}
			row.Models = append(row.Models, model)
		}
		if len(row.Models) == 0 {
			continue
		}
		row.Provider = publicGroupMonitorProvider(row.Name, row.Provider, row.Models)
		sort.SliceStable(row.Models, func(i, j int) bool { return preferPublicMonitorModel(row.Models[i], row.Models[j]) })
		row.PublicGroupMonitorConfig = PublicGroupMonitorConfig{GroupID: group.ID, Enabled: true, IdleMinutes: 60}
		if c, ok := configured[group.ID]; ok {
			row.PublicGroupMonitorConfig = c
		}
		out = append(out, row)
	}
	return out, nil
}

var publicGroupDomesticName = regexp.MustCompile(`(?i)(^|[^a-z0-9])(glm[0-9]*|deepseek|kimi|minimax|moonshot|zhipu|qwen|doubao)([^a-z0-9]|$)`)

func publicGroupMonitorProvider(name, platform string, models []PublicGroupMonitorModel) string {
	if domain.IsCNProviderPlatform(platform) || strings.Contains(name, "国模") || strings.Contains(name, "国产") || publicGroupDomesticName.MatchString(name) {
		return "domestic"
	}
	// 兼容 OpenAI 协议的专用国模分组；混合模型目录不会因为包含单个国模而被移走。
	for _, model := range models {
		if !domain.IsCNProviderPlatform(model.Platform) && !publicGroupDomesticName.MatchString(model.Model) {
			return platform
		}
	}
	if len(models) > 0 {
		return "domestic"
	}
	return platform
}

// 只有目录明确识别为对话/文本补全的模型才参与监控。
func (s *ModelFactoryService) isPublicMonitorText(name string) bool {
	if !IsModelQualityTextModel(name) || isImageGenerationModel(name) || isOpenAIImageModel(name) || isGrokMediaFamilyModel(name) {
		return false
	}
	p := s.plaza.pricingService.GetIdentifiedModelPricing(name)
	return p != nil && (p.Mode == "chat" || p.Mode == "completion" || p.Mode == "responses")
}

var publicMonitorVersion = regexp.MustCompile(`\d+`)

func preferPublicMonitorModel(a, b PublicGroupMonitorModel) bool {
	if a.Available != b.Available {
		return a.Available
	}
	if (a.UnitPrice == nil) != (b.UnitPrice == nil) {
		return a.UnitPrice != nil
	}
	if a.UnitPrice != nil && *a.UnitPrice != *b.UnitPrice {
		return *a.UnitPrice < *b.UnitPrice
	}
	// 模型目录没有统一发布日期，以模型 ID 的数字版本作为同价时的排序依据。
	av, bv := publicMonitorVersion.FindAllString(a.Model, -1), publicMonitorVersion.FindAllString(b.Model, -1)
	for i := 0; i < len(av) || i < len(bv); i++ {
		var x, y int
		if i < len(av) {
			x, _ = strconv.Atoi(av[i])
		}
		if i < len(bv) {
			y, _ = strconv.Atoi(bv[i])
		}
		if x != y {
			return x > y
		}
	}
	return a.Model < b.Model
}

func (g PublicGroupMonitorGroup) monitorModel(model, platform string) PublicGroupMonitorModel {
	for _, option := range g.Models {
		if option.Model == model && option.Platform == platform {
			return option
		}
	}
	return PublicGroupMonitorModel{}
}

func (g PublicGroupMonitorGroup) SelectedMonitorModel(source string) PublicGroupMonitorModel {
	if source == "quiz" {
		if g.QuizMinutes <= 0 || g.QuizModel == "" {
			return PublicGroupMonitorModel{}
		}
		return g.monitorModel(g.QuizModel, g.QuizPlatform)
	}
	if g.Model == "" && len(g.Models) > 0 {
		return g.Models[0]
	}
	return g.monitorModel(g.Model, g.Platform)
}

func (s *ChannelMonitorV2Service) SavePublicGroupMonitorConfigs(ctx context.Context, inputs []PublicGroupMonitorConfig) error {
	if len(inputs) == 0 {
		return ErrPublicGroupMonitorConfig
	}
	rows, err := s.PublicGroupMonitorConfig(ctx)
	if err != nil {
		return err
	}
	groups := make(map[int64]PublicGroupMonitorGroup, len(rows))
	for _, row := range rows {
		groups[row.GroupID] = row
	}
	for _, input := range inputs {
		row, ok := groups[input.GroupID]
		if !ok || input.IdleMinutes < 10 || input.IdleMinutes > 1440 ||
			(input.QuizMinutes != 0 && (input.QuizMinutes < 5 || input.QuizMinutes > 10080)) ||
			(input.Model == "") != (input.Platform == "") || (input.QuizModel == "") != (input.QuizPlatform == "") {
			return ErrPublicGroupMonitorConfig
		}
		// 已下架的旧配置可原样保留，但不能新增目录外模型。
		probeChanged := input.Model != row.Model || input.Platform != row.Platform
		quizChanged := input.QuizModel != row.QuizModel || input.QuizPlatform != row.QuizPlatform
		if (probeChanged && input.Model != "" && row.monitorModel(input.Model, input.Platform).Model == "") ||
			(quizChanged && input.QuizModel != "" && row.monitorModel(input.QuizModel, input.QuizPlatform).Model == "") {
			return ErrPublicGroupMonitorConfig
		}
		delete(groups, input.GroupID)
	}
	return s.repo.SavePublicGroupMonitorConfigs(ctx, inputs)
}

func selectPublicGroupHealth(points []PublicGroupMonitorPoint) *PublicGroupMonitorPoint {
	for i := range points {
		p := &points[i]
		if p.Source != "quiz" && (p.Status == MonitorStatusOperational || p.Status == MonitorStatusDegraded || p.Status == MonitorStatusError) {
			return p
		}
	}
	return nil
}

func (s *ChannelMonitorV2Service) PublicGroupMonitorCards(ctx context.Context, hours int) ([]PublicGroupMonitorCard, error) {
	if s.settings == nil || !s.settings.GetChannelMonitorRuntime(ctx).Enabled {
		return nil, ErrChannelMonitorDisabled
	}
	groups, err := s.PublicGroupMonitorConfig(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now()
	history, err := s.repo.ReadPublicGroupMonitor(ctx, groups, now, hours)
	if err != nil {
		return nil, err
	}
	cards := make([]PublicGroupMonitorCard, 0, len(groups))
	for _, g := range groups {
		if !g.Enabled {
			continue
		}
		quiz := g.SelectedMonitorModel("quiz")
		card := PublicGroupMonitorCard{ID: g.GroupID, Name: g.Name, Provider: g.Provider, RateMultiplier: g.RateMultiplier, Timeline: []PublicGroupMonitorPoint{}}
		if quiz.Model != "" {
			points := make([]PublicGroupMonitorPoint, 0, 24)
			card.Quiz = &points
		}
		points := make([]PublicGroupMonitorPoint, 0, len(history[g.GroupID]))
		for _, p := range history[g.GroupID] {
			if p.Source == "quiz" && (card.Quiz == nil || p.Model != quiz.Model || p.Platform != quiz.Platform) {
				continue
			}
			points = append(points, p)
			if p.Source == "traffic" && card.Traffic == nil {
				latest := p
				card.Traffic = &latest
			}
			if p.Source == "quiz" {
				if card.Quiz != nil && len(*card.Quiz) < 24 {
					*card.Quiz = append(*card.Quiz, p)
				}
			} else if !p.CheckedAt.Before(now.Add(-time.Duration(hours) * time.Hour)) {
				card.Timeline = append(card.Timeline, p)
			}
		}
		card.Health = selectPublicGroupHealth(points)
		card.Last = card.Health
		cards = append(cards, card)
	}
	return cards, nil
}

func publicGroupQuizCorrect(text string) bool { return strings.TrimSpace(text) == "21" }

func publicGroupProbeStatus(success bool, firstMs int64) string {
	if !success {
		return MonitorStatusError
	}
	if firstMs >= 10_000 {
		return MonitorStatusDegraded
	}
	return MonitorStatusOperational
}

func (s *ChannelMonitorV2Service) runPublicGroupMonitor(ctx context.Context, end time.Time) error {
	groups, err := s.PublicGroupMonitorConfig(ctx)
	if err != nil || len(groups) == 0 {
		return err
	}
	if err := s.repo.CollectPublicGroupMonitor(ctx, groups, end); err != nil {
		return err
	}
	// 每轮最多测试四个分组类型，单次只请求一个绑定账号，控制无人使用时的费用。
	budget := 4
	for _, g := range groups {
		if ctx.Err() != nil || budget == 0 {
			break
		}
		if !g.Enabled {
			continue
		}
		for _, source := range []string{"probe", "quiz"} {
			if budget == 0 || ctx.Err() != nil {
				break
			}
			model := g.SelectedMonitorModel(source)
			if model.Model == "" || (source == "probe" && g.Model == "" && model.UnitPrice == nil) {
				continue
			}
			claimed, err := s.repo.ClaimPublicGroupMonitor(ctx, g, end, source)
			if err != nil {
				return err
			}
			if !claimed {
				continue
			}
			budget--
			point := s.probePublicGroup(ctx, g, model, end, source)
			// 调度器退出时持久化占位仍会限制同组下一次扣费。
			if ctx.Err() == nil {
				if err := s.repo.FinishPublicGroupMonitor(ctx, point); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (s *ChannelMonitorV2Service) probePublicGroup(ctx context.Context, g PublicGroupMonitorGroup, model PublicGroupMonitorModel, end time.Time, source string) PublicGroupMonitorPoint {
	point := PublicGroupMonitorPoint{GroupID: g.GroupID, Source: source, CheckedAt: end, Status: "unknown", Model: model.Model, Platform: model.Platform}
	ctx, cancel := context.WithTimeout(WithHTTPUpstreamRedirectsDisabled(ctx), 40*time.Second)
	defer cancel()
	// 配置读取后分组可能被停用或改成专属，出站前重新校验。
	group, err := s.publicMonitorFactory.groupRepo.GetByID(ctx, g.GroupID)
	if err != nil || group.IsExclusive || group.Status != StatusActive ||
		len(group.ModelAllowlist.FilterForListing([]string{model.Model})) == 0 {
		return point
	}
	accounts, err := s.publicMonitorFactory.accountRepo.ListSchedulableByGroupIDAndPlatform(ctx, g.GroupID, model.Platform)
	if err != nil {
		return point
	}
	for i := range accounts {
		account := &accounts[i]
		if !supportsPublicGroupProbe(account) ||
			!account.IsModelSupported(model.Model) || !account.IsSchedulableForModelWithContext(ctx, model.Model) {
			continue
		}
		mapped := account.GetMappedModel(model.Model)
		if mapped != model.Model && !s.publicMonitorFactory.isPublicMonitorText(mapped) {
			continue
		}
		return s.publicMonitorProbe.runPublicGroupProbe(ctx, account, point)
	}
	return point
}

func supportsPublicGroupProbe(account *Account) bool {
	// Bedrock 账号测试是非流式；非 API Key Antigravity 会在测试内部重试并更新限流。
	// 这两条路径只使用真实流量，不拿整体响应时长冒充首字。
	return !account.IsCredentialShadow() && !account.IsTypeSafe() && !account.IsOpenAIAgentIdentity() &&
		!account.IsBedrock() && (account.Platform != PlatformAntigravity || account.Type == AccountTypeAPIKey)
}

type publicGroupProbeUpstream struct{ HTTPUpstream }

func (u publicGroupProbeUpstream) Do(req *http.Request, proxy string, id int64, concurrency int) (*http.Response, error) {
	// 不提供重放请求体，避免传输层 Grok 兼容回退重新发起计费请求。
	req.GetBody = nil
	return u.HTTPUpstream.Do(req, proxy, id, concurrency)
}

func (u publicGroupProbeUpstream) DoWithTLS(req *http.Request, proxy string, id int64, concurrency int, profile *tlsfingerprint.Profile) (*http.Response, error) {
	req.GetBody = nil
	return u.HTTPUpstream.DoWithTLS(req, proxy, id, concurrency, profile)
}

func (s *AccountTestService) runPublicGroupProbe(ctx context.Context, account *Account, point PublicGroupMonitorPoint) PublicGroupMonitorPoint {
	if !supportsPublicGroupProbe(account) || s.httpUpstream == nil {
		point.Status = "unknown"
		return point
	}
	point.Status = MonitorStatusError
	// 用严格文本测试路径判断完整响应，隔离监控和账号限流/故障写回。
	probe := NewAccountTestService(nil, s.geminiTokenProvider, s.claudeTokenProvider, s.grokTokenProvider, nil, publicGroupProbeUpstream{s.httpUpstream}, s.cfg, s.tlsFPProfileService)
	probe.SetOpenAIGatewayService(s.openaiGatewayService)
	probe.SetSettingService(s.settingService)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, "/", nil)
	c.Set(accountTestBackgroundKey, true)
	c.Set(textStreamTimingDisabledKey, true)
	result := &recoveryModelTestResult{started: time.Now(), captureText: point.Source == "quiz"}
	c.Set(recoveryModelTestKey, result)
	prompt := "只回复 OK。"
	if result.captureText {
		prompt = publicGroupQuiz
	}
	var err error
	if account.GetAPIProtocol() == APIProtocolAdaptive && (account.IsOllamaCloud() || account.RoutesProtocolByInbound()) {
		// 管理员连通性测试的 adaptive 模式会请求多个端点，监控只测一次。
		bindAccountTestPlatform(c, account)
		err = probe.testCNProviderChatCompletionsConnection(c, account, point.Model, prompt)
	} else {
		err = probe.testLoadedAccountConnection(c, account, point.Model, prompt, AccountTestModeDefault, AccountTestOptions{})
	}
	success := err == nil && result.completed && result.hasText && !result.failed
	if result.hasText {
		ms := result.firstTextMs
		point.LatencyMs = &ms
	}
	switch {
	case result.captureText:
		if success && !result.textOverflow && publicGroupQuizCorrect(result.text) {
			point.Status = MonitorStatusOperational
		}
	default:
		point.Status = publicGroupProbeStatus(success, result.firstTextMs)
	}
	if ctx.Err() != nil {
		slog.Debug("分组监控探针已到时限", "group_id", point.GroupID)
	}
	return point
}
