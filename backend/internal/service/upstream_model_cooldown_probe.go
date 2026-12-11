package service

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// 不尝试用 /models、图片接口或另一种推理协议证明原路由已恢复。
func upstreamTextProbeProtocol(path string) string {
	for _, suffix := range []string{"/responses", "/chat/completions", "/messages"} {
		if strings.HasSuffix(path, suffix) {
			return suffix
		}
	}
	if strings.Contains(path, "/models/") && strings.HasSuffix(path, ":streamGenerateContent") {
		return ":streamGenerateContent"
	}
	return ""
}

type exactUpstreamModelProbe struct {
	HTTPUpstream
	fault      upstreamModelFault
	dispatched bool
}

func (p *exactUpstreamModelProbe) validate(req *http.Request, id int64) error {
	f := p.fault
	if p.dispatched || id != f.Account || req == nil || req.URL == nil || req.Method != http.MethodPost || req.GetBody == nil || upstreamTextProbeProtocol(req.URL.Path) != upstreamTextProbeProtocol(f.Endpoint) ||
		(f.Endpoint != "/v1/responses" && f.Endpoint != "/v1/chat/completions" && f.Endpoint != "/v1/messages" && req.URL.Path != f.Endpoint) {
		return errors.New("探针端点不匹配")
	}
	r, err := req.GetBody()
	if err != nil {
		return err
	}
	defer r.Close()
	data, err := io.ReadAll(io.LimitReader(r, 64<<10))
	if err != nil {
		return err
	}
	model := gjson.GetBytes(data, "model").String()
	if upstreamTextProbeProtocol(f.Endpoint) == ":streamGenerateContent" {
		path := strings.TrimSuffix(req.URL.Path, ":streamGenerateContent")
		_, model, _ = strings.Cut(path, "/models/")
	} else if !gjson.GetBytes(data, "stream").Bool() {
		return errors.New("探针未使用流式协议")
	}
	if model != f.UpstreamModel {
		return errors.New("探针出站模型不匹配")
	}
	p.dispatched = true
	return nil
}
func (p *exactUpstreamModelProbe) Do(req *http.Request, proxy string, id int64, concurrency int) (*http.Response, error) {
	if err := p.validate(req, id); err != nil {
		return nil, err
	}
	return p.HTTPUpstream.Do(req, proxy, id, concurrency)
}
func (p *exactUpstreamModelProbe) DoWithTLS(req *http.Request, proxy string, id int64, concurrency int, profile *tlsfingerprint.Profile) (*http.Response, error) {
	if err := p.validate(req, id); err != nil {
		return nil, err
	}
	return p.HTTPUpstream.DoWithTLS(req, proxy, id, concurrency, profile)
}

func (s *AccountTestService) probeUpstreamModel(ctx context.Context, f upstreamModelFault) bool {
	if s.httpUpstream == nil || s.accountRepo == nil {
		return false
	}
	a, err := s.accountRepo.GetByID(ctx, f.Account)
	if err != nil || a == nil || !a.IsSchedulable() || !a.matchesSchedulingGroup(&f.Group) || a.IsCredentialShadow() || a.IsTypeSafe() || a.IsOpenAIAgentIdentity() || a.isModelRateLimitedWithContext(ctx, f.Model) {
		return false
	}
	// 非标准凭据可能调用刷新或改写账号状态，不能拿另一条链路的成功解封。
	if a.Type != AccountTypeAPIKey && !(a.IsOpenAI() && a.IsOAuth()) {
		return false
	}
	m := strings.ToLower(f.UpstreamModel)
	if isImageGenerationModel(m) || isOpenAIImageModel(m) || isGrokMediaFamilyModel(m) || strings.Contains(m, "embedding") || strings.Contains(m, "moderation") || strings.Contains(m, "rerank") {
		return false
	}
	upstream := &exactUpstreamModelProbe{HTTPUpstream: s.httpUpstream, fault: f}
	probe := NewAccountTestService(nil, nil, nil, nil, nil, upstream, s.cfg, s.tlsFPProfileService)
	probe.SetSettingService(s.settingService)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequestWithContext(WithHTTPUpstreamRedirectsDisabled(ctx), http.MethodPost, "/", nil)
	c.Set(accountTestBackgroundKey, true)
	c.Set(textStreamTimingDisabledKey, true)
	result := &recoveryModelTestResult{}
	c.Set(recoveryModelTestKey, result)
	initAccountTestLogger(c, a.ID, f.Model, AccountTestModeDefault)
	model := f.Model
	// 上游回退实际使用了别的模型时，探针仍以出站校验为准：必要时发送实际模型名。
	if a.GetMappedModel(model) != f.UpstreamModel && a.GetMappedModel(f.UpstreamModel) == f.UpstreamModel {
		model = f.UpstreamModel
	}
	err = probe.testLoadedAccountConnection(c, a, model, "Reply with OK.", AccountTestModeDefault, AccountTestOptions{})
	return err == nil && ctx.Err() == nil && upstream.dispatched && result.completed && result.hasText && !result.failed
}

func (n *AccountSchedulingErrorNotifier) notifyUpstreamModelCooldown(ctx context.Context, f upstreamModelFault) error {
	recipients, err := n.schedulingAlertRecipients(ctx)
	if err != nil {
		return err
	}
	id := f.id()
	subject := fmt.Sprintf("[上游模型暂停调度] 分组 #%d · 账号 #%d", f.Group, f.Account)
	body := fmt.Sprintf("<p>该分组中此账号的模型探针未通过，继续暂停此组合，不影响其他账号。</p><p>分组：#%d；账号：#%d；故障状态：%d</p><p>调度模型：%s；实际出站模型：%s</p><p>请在后台检查账号及使用记录。</p>", f.Group, f.Account, f.Status, html.EscapeString(redactOpsAlertEmailText(f.Model)), html.EscapeString(redactOpsAlertEmailText(f.UpstreamModel)))
	now := time.Now()
	for _, recipient := range recipients {
		address, err := parseSMTPAddress(recipient, "recipient")
		if err != nil {
			return errors.New("上游模型冷却告警收件邮箱无效")
		}
		if err = n.outbox.Enqueue(ctx, &AlertEmailOutboxInput{SourceType: AlertEmailSourceAccountSchedulingError, SourceID: id, SourceKey: fmt.Sprintf("%s:%d", id, f.Since), AlertType: "upstream_model_cooldown", Recipient: address.Address, Subject: subject, BodyHTML: body, CreatedAt: now, AvailableAt: now}); err != nil {
			return err
		}
	}
	return nil
}
