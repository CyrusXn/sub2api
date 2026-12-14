package service

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
)

const publicGroupQuiz = `不使用任何外部工具回答以下问题：在一个黑色的袋子里放有三种口味的糖果，每种糖果有圆形和五角星两种形状，不同的形状靠手感可以分辨，因此可以预先决定各取多少颗。圆形糖果有苹果味 7 颗、桃子味 9 颗、西瓜味 8 颗；五角星糖果有苹果味 7 颗、桃子味 6 颗、西瓜味 4 颗。最少要取出多少颗，才能保证至少有一对圆形苹果味和五角星桃子味糖果，或者至少有一对圆形桃子味和五角星苹果味糖果？只输出一个十进制整数，不要解释。`

var ErrPublicGroupMonitorConfig = errors.New("分组、文字模型或检测时长无效")

// 与监控采集 SQL 使用同一命名规则；普通账号名不参与识别。
const PublicMonitorLunaGroupPattern = `(^|[^a-z0-9])luna[[:space:]_-]*(专用|only([^a-z0-9]|$))`
const PublicMonitorLunaModelPattern = `(^|[^a-z0-9])luna([^a-z0-9]|$)`

var publicMonitorLunaGroup = regexp.MustCompile(`(?i)` + PublicMonitorLunaGroupPattern)
var publicMonitorLunaModel = regexp.MustCompile(`(?i)` + PublicMonitorLunaModelPattern)

func publicMonitorAllowsModel(group, model string) bool {
	return publicMonitorLunaGroup.MatchString(group) || !publicMonitorLunaModel.MatchString(model)
}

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
	Model            string   `json:"model"`
	Platform         string   `json:"platform"`
	Available        bool     `json:"available"`
	UnitPrice        *float64 `json:"unit_price"`
	probeUnsupported bool
}

type PublicGroupMonitorGroup struct {
	PublicGroupMonitorConfig
	Name            string                    `json:"name"`
	Provider        string                    `json:"provider"`
	RateMultiplier  float64                   `json:"rate_multiplier"`
	Models          []PublicGroupMonitorModel `json:"models"`
	AutoProbe       PublicGroupMonitorModel   `json:"auto_probe"`
	RoutingPlatform string                    `json:"-"`
	probePriority   PublicGroupMonitorProbePriority
}

type PublicGroupMonitorPoint struct {
	GroupID       int64                            `json:"group_id"`
	Source        string                           `json:"source"`
	Status        string                           `json:"status"`
	LatencyMs     *int64                           `json:"latency_ms"`
	CheckedAt     time.Time                        `json:"checked_at"`
	Model         string                           `json:"model,omitempty"`
	Platform      string                           `json:"platform,omitempty"`
	AccountID     int64                            `json:"-"`
	AccountName   string                           `json:"-"`
	ResultText    string                           `json:"-"`
	AttemptedAt   *time.Time                       `json:"-"`
	EstimatedCost *float64                         `json:"-"`
	Message       string                           `json:"-"`
	Attempts      []PublicGroupMonitorProbeAttempt `json:"-"`
}

type PublicGroupMonitorRequestDetail struct {
	Source              string                            `json:"source"`
	CreatedAt           time.Time                         `json:"created_at"`
	Status              string                            `json:"status"`
	Model               string                            `json:"model"`
	AccountName         string                            `json:"account_name,omitempty"`
	AccountID           int64                             `json:"account_id,omitempty"`
	ResultText          string                            `json:"result_text,omitempty"`
	FirstPacketMs       *int64                            `json:"first_packet_ms,omitempty"`
	FirstTokenMs        *int64                            `json:"first_token_ms,omitempty"`
	ClientFirstPacketMs *int64                            `json:"client_first_packet_ms,omitempty"`
	Message             string                            `json:"message,omitempty"`
	Phase               string                            `json:"phase,omitempty"`
	Attempts            []PublicGroupMonitorRequestDetail `json:"attempts,omitempty"`
}

type PublicGroupMonitorProbeAttempt struct {
	PublicGroupMonitorRequestDetail
	AttemptedAt   *time.Time `json:"attempted_at,omitempty"`
	EstimatedCost *float64   `json:"estimated_cost,omitempty"`
}

type PublicGroupMonitorDetail struct {
	Truncated     bool                              `json:"truncated"`
	Point         PublicGroupMonitorRequestDetail   `json:"point"`
	Records       []PublicGroupMonitorRequestDetail `json:"records"`
	CorrectAnswer bool                              `json:"correct_answer"`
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
	ReadPublicGroupMonitorDetail(context.Context, int64, string, time.Time, []string) (*PublicGroupMonitorDetail, error)
	ReadPublicGroupMonitorCost(context.Context, time.Time, time.Time, []string) ([]PublicGroupMonitorCostSource, error)
	ReadPublicGroupMonitorProbePriority(context.Context) (PublicGroupMonitorProbePriority, error)
	SavePublicGroupMonitorProbePriority(context.Context, string, []string) error
}

func (s *ChannelMonitorV2Service) PublicGroupMonitorConfig(ctx context.Context) ([]PublicGroupMonitorGroup, error) {
	groups, err := s.publicMonitorFactory.listGroups(ctx, true)
	if err != nil {
		return nil, err
	}
	configured, err := s.repo.ListPublicGroupMonitorConfig(ctx)
	if err != nil {
		return nil, err
	}
	priority, err := s.repo.ReadPublicGroupMonitorProbePriority(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]PublicGroupMonitorGroup, 0, len(groups))
	for _, group := range groups {
		row := PublicGroupMonitorGroup{Name: group.Name, Provider: group.Platform, RoutingPlatform: group.Platform, probePriority: priority, RateMultiplier: group.RateMultiplier, Models: make([]PublicGroupMonitorModel, 0, len(group.Models))}
		for _, m := range group.Models {
			if !publicMonitorAllowsModel(group.Name, m.Name) || !s.publicMonitorFactory.isPublicMonitorText(m.Name) {
				continue
			}
			model := PublicGroupMonitorModel{Model: m.Name, Platform: m.Platform, Available: m.Availability == modelSchedulable, probeUnsupported: !m.monitorProbeAvailable}
			if m.Pricing != nil && (m.Pricing.BillingMode == BillingModeToken || m.Pricing.BillingMode == "") && m.Pricing.InputPrice != nil && m.Pricing.OutputPrice != nil {
				price := (*m.Pricing.InputPrice + *m.Pricing.OutputPrice) * group.RateMultiplier * 1_000_000
				if price >= 0 && !math.IsInf(price, 0) {
					model.UnitPrice = &price
				}
			}
			row.Models = append(row.Models, model)
		}
		if len(row.Models) == 0 {
			continue
		}
		row.Provider = publicGroupMonitorProvider(row.Name, row.Provider, row.Models)
		row.PublicGroupMonitorConfig = PublicGroupMonitorConfig{GroupID: group.ID, Enabled: true, IdleMinutes: 60}
		if c, ok := configured[group.ID]; ok {
			row.PublicGroupMonitorConfig = c
		}
		row.AutoProbe = row.automaticProbeModel()
		out = append(out, row)
	}
	return out, nil
}

var publicGroupDomesticName = regexp.MustCompile(`(?i)(^|[^a-z0-9])(glm[0-9]*|deepseek|kimi|minimax|moonshot|zhipu|qwen|doubao)([^a-z0-9]|$)`)
var publicMonitorTextFamily = regexp.MustCompile(`(?i)^(deepseek[-/]|glm[-0-9]|kimi[-/]|minimax[-/]|moonshot[-/]|qwen[-0-9]|mimo[-/]|hy[0-9]+-|gpt[-0-9]|o[1-9]([-./]|$)|claude[-/]|gemini[-/]|grok[-/])`)
var publicMonitorNonText = regexp.MustCompile(`(?i)(^|[-_./])(vision|vl|omni|asr|stt|ocr|inpaint)([-_./0-9]|$)`)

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

// 文字能力和价格更新不是同一件事；已知文字系列的新版可入选，但未知价格不参与自动选价。
func (s *ModelFactoryService) isPublicMonitorText(name string) bool {
	if !IsModelQualityTextModel(name) || publicMonitorNonText.MatchString(name) || isImageGenerationModel(name) || isOpenAIImageModel(name) || isGrokMediaFamilyModel(name) {
		return false
	}
	// 文字系列可能先出现在账号的模型映射里，价格表还未更新或命中了旧版别名。
	if publicMonitorTextFamily.MatchString(lastSegment(strings.TrimSpace(name))) {
		return true
	}
	p := s.plaza.pricingService.GetIdentifiedModelPricing(name)
	return p != nil && (p.Mode == "chat" || p.Mode == "completion" || p.Mode == "responses")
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
	if model := g.monitorModel(g.Model, g.Platform); model.Model != "" {
		return model
	}
	return g.automaticProbeModel()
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

func (s *ChannelMonitorV2Service) PublicGroupMonitorCards(ctx context.Context, hours int, includeQuizFailures bool) ([]PublicGroupMonitorCard, error) {
	// 公开状态只认分组的启用配置，旧渠道监控开关不控制该页面。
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
		from := now.Add(-time.Duration(hours) * time.Hour)
		anchored := false
		for _, p := range history[g.GroupID] {
			if !publicMonitorAllowsModel(g.Name, p.Model) {
				continue
			}
			if p.Source == "probe" && !s.publicMonitorFactory.isPublicMonitorText(p.Model) {
				continue // 老版目录误纳入的视觉探针不代表文字渠道状态。
			}
			if p.Source == "quiz" && (card.Quiz == nil || p.Model != quiz.Model || p.Platform != quiz.Platform || !visiblePublicQuiz(p, includeQuizFailures)) {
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
			} else if !p.CheckedAt.Before(from) {
				card.Timeline = append(card.Timeline, p)
			} else if !anchored && p.Status != "unknown" {
				card.Timeline = append(card.Timeline, p)
				anchored = true
			}
		}
		card.Health = selectPublicGroupHealth(points)
		card.Last = card.Health
		cards = append(cards, card)
	}
	return cards, nil
}

func (s *ChannelMonitorV2Service) PublicGroupMonitorDetail(ctx context.Context, groupID int64, source string, checkedAt time.Time) (*PublicGroupMonitorDetail, error) {
	if groupID <= 0 || (source != "traffic" && source != "quiz" && source != "probe") || checkedAt.IsZero() {
		return nil, ErrPublicGroupMonitorConfig
	}
	var models []string
	if source == "traffic" {
		groups, err := s.PublicGroupMonitorConfig(ctx)
		if err != nil {
			return nil, err
		}
		for _, group := range groups {
			if group.GroupID == groupID && group.Enabled {
				for _, model := range group.Models {
					models = append(models, model.Model)
				}
				break
			}
		}
	}
	return s.repo.ReadPublicGroupMonitorDetail(ctx, groupID, source, checkedAt.UTC().Truncate(time.Minute), models)
}

func publicGroupQuizCorrect(text string) bool { return strings.TrimSpace(text) == "21" }

func visiblePublicQuiz(point PublicGroupMonitorPoint, includeFailures bool) bool {
	return includeFailures || point.Status == MonitorStatusOperational && publicGroupQuizCorrect(point.ResultText)
}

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
	// 每轮最多领取四个分组检测；探针只在失败时切号，首个成功即停止。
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
			if model.Model == "" || !model.Available {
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
			// 已尝试的请求即使遇到停机取消也可能扣费，给结果写入独立的短时限。
			finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			err = s.repo.FinishPublicGroupMonitor(finishCtx, point)
			cancel()
			if err != nil {
				return err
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
		point.Message = "未能读取分组的可调度账号"
		return point
	}
	eligible := make([]*Account, 0, len(accounts))
	for i := range accounts {
		account := &accounts[i]
		if !s.publicMonitorFactory.canProbePublicMonitorAccount(group.Name, model.Model, account) ||
			!account.IsSchedulableForModelWithContext(ctx, model.Model) {
			continue
		}
		eligible = append(eligible, account)
		if source == "quiz" {
			break // 智力检测保留独立单账号判分，不因回答错误换号。
		}
	}
	billing := s.publicMonitorFactory.plaza.billingService
	if source == "quiz" {
		if len(eligible) == 0 {
			return point
		}
		return s.publicMonitorProbe.runPublicGroupProbe(ctx, eligible[0], point, billing)
	}
	return runPublicGroupProbeAttempts(ctx, eligible, point, func(ctx context.Context, a *Account, p PublicGroupMonitorPoint) PublicGroupMonitorPoint {
		return s.publicMonitorProbe.runPublicGroupProbe(ctx, a, p, billing)
	})
}

// 同一个模型按分组账号优先级切号；未完成的采样不能证明整个分组不可用。
func runPublicGroupProbeAttempts(ctx context.Context, accounts []*Account, point PublicGroupMonitorPoint, run func(context.Context, *Account, PublicGroupMonitorPoint) PublicGroupMonitorPoint) PublicGroupMonitorPoint {
	if len(accounts) == 0 {
		point.Message = "未找到该分组中支持此模型的可调度探针账号"
		return point
	}
	attempts := make([]PublicGroupMonitorProbeAttempt, 0, len(accounts))
	allFailed := true
	result := point
	for i, account := range accounts {
		if ctx.Err() != nil {
			allFailed = false
			break
		}
		// 别让一个慢账号用完全部时间，保证后面的候选也能得到出站机会。
		attemptCtx := ctx
		cancel := func() {}
		if deadline, ok := ctx.Deadline(); ok {
			budget := time.Until(deadline) / time.Duration(len(accounts)-i)
			// 首字已以 10 秒为慢响应阈值，不人为缩短到该阈值以下。
			if budget < 12*time.Second {
				budget = 12 * time.Second
			}
			attemptCtx, cancel = context.WithTimeout(ctx, budget)
		}
		started := time.Now().UTC()
		attempt := run(attemptCtx, account, point)
		cancel()
		attempts = append(attempts, PublicGroupMonitorProbeAttempt{
			PublicGroupMonitorRequestDetail: PublicGroupMonitorRequestDetail{
				Source: point.Source, Model: point.Model, CreatedAt: started, Status: attempt.Status,
				AccountID: attempt.AccountID, AccountName: attempt.AccountName, Message: attempt.Message, FirstPacketMs: attempt.LatencyMs,
			}, AttemptedAt: attempt.AttemptedAt, EstimatedCost: attempt.EstimatedCost,
		})
		if attempt.Status == MonitorStatusOperational || attempt.Status == MonitorStatusDegraded {
			result = attempt
			break
		}
		result = attempt
		allFailed = allFailed && attempt.Status == MonitorStatusError
	}
	if result.Status != MonitorStatusOperational && result.Status != MonitorStatusDegraded && (!allFailed || len(attempts) != len(accounts)) {
		result = point
		result.Message = "未能完成全部候选账号的探针请求，未判定分组故障。"
	}
	result.Attempts = attempts
	return result
}

func (s *ModelFactoryService) canProbePublicMonitorAccount(groupName, model string, account *Account) bool {
	if !supportsPublicGroupProbe(account) || !account.IsModelSupported(model) {
		return false
	}
	mapped := account.GetMappedModel(model)
	return publicMonitorAllowsModel(groupName, mapped) && (mapped == model || s.isPublicMonitorText(mapped))
}

func supportsPublicGroupProbe(account *Account) bool {
	// Bedrock 账号测试是非流式；非 API Key Antigravity 会在测试内部重试并更新限流。
	// 这两条路径只使用真实流量，不拿整体响应时长冒充首字。
	return !account.IsCredentialShadow() && !account.IsTypeSafe() && !account.IsOpenAIAgentIdentity() &&
		!account.IsBedrock() && (account.Platform != PlatformAntigravity || account.Type == AccountTypeAPIKey)
}

type publicGroupProbeUpstream struct {
	HTTPUpstream
	attemptedAt *time.Time
}

func (u publicGroupProbeUpstream) start(req *http.Request) {
	// 不提供重放请求体，避免传输层 Grok 兼容回退重新发起计费请求。
	req.GetBody = nil
	if u.attemptedAt != nil && u.attemptedAt.IsZero() {
		*u.attemptedAt = time.Now().UTC()
	}
}

func (u publicGroupProbeUpstream) Do(req *http.Request, proxy string, id int64, concurrency int) (*http.Response, error) {
	u.start(req)
	return u.HTTPUpstream.Do(req, proxy, id, concurrency)
}

func (u publicGroupProbeUpstream) DoWithTLS(req *http.Request, proxy string, id int64, concurrency int, profile *tlsfingerprint.Profile) (*http.Response, error) {
	u.start(req)
	return u.HTTPUpstream.DoWithTLS(req, proxy, id, concurrency, profile)
}

func (s *AccountTestService) runPublicGroupProbe(ctx context.Context, account *Account, point PublicGroupMonitorPoint, billing *BillingService) PublicGroupMonitorPoint {
	point.AccountID = account.ID
	point.AccountName = account.Name
	if !supportsPublicGroupProbe(account) || s.httpUpstream == nil {
		point.Status = "unknown"
		return point
	}
	point.Status = MonitorStatusError
	// 用严格文本测试路径判断完整响应，隔离监控和账号限流/故障写回。
	var attemptedAt time.Time
	probe := NewAccountTestService(nil, s.geminiTokenProvider, s.claudeTokenProvider, s.grokTokenProvider, nil, publicGroupProbeUpstream{s.httpUpstream, &attemptedAt}, s.cfg, s.tlsFPProfileService)
	probe.SetOpenAIGatewayService(s.openaiGatewayService)
	probe.SetSettingService(s.settingService)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, "/", nil)
	c.Set(accountTestBackgroundKey, true)
	c.Set(textStreamTimingDisabledKey, true)
	result := &recoveryModelTestResult{started: time.Now(), captureText: point.Source == "quiz", captureCost: true}
	if point.Source == "probe" {
		result.captureError = func(message string) { point.Message = publicGroupMonitorProbeError(message, account) }
	}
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
	if !attemptedAt.IsZero() {
		point.AttemptedAt = &attemptedAt
		point.EstimatedCost = estimatePublicMonitorCost(billing, account, result.model, attemptedAt, result.cost)
	} else {
		point.Status = "unknown"
		if point.Source == "probe" && point.Message == "" {
			point.Message = "未发出上游请求"
		}
		return point
	}
	success := err == nil && result.completed && result.hasText && !result.failed
	if result.hasText {
		ms := result.firstTextMs
		point.LatencyMs = &ms
	}
	if result.captureText && !result.textOverflow {
		point.ResultText = result.text
	}
	switch {
	case result.captureText:
		if success && !result.textOverflow && publicGroupQuizCorrect(result.text) {
			point.Status = MonitorStatusOperational
		}
	default:
		point.Status = publicGroupProbeStatus(success, result.firstTextMs)
		if !success && point.Message == "" {
			point.Message = "上游未返回完整有效的文本响应"
		}
	}
	if ctx.Err() != nil {
		if point.Source == "probe" && !success {
			point.Status = "unknown" // 监控自己的时限不是分组不可用证据。
			point.Message = "探针请求超时或已取消：" + point.Message
		}
		slog.Debug("分组监控探针已到时限", "group_id", point.GroupID)
	}
	return point
}
