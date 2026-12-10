package support

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/util/urlvalidator"
	"github.com/gin-gonic/gin"
)

const assistantSettingKey = "support_assistant_config"

var assistantModelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)

type storedAssistantConfig struct {
	BaseURL         string `json:"base_url"`
	Model           string `json:"model"`
	ReasoningEffort string `json:"reasoning_effort"`
	APIKeyEncrypted string `json:"api_key_encrypted"`
}

type assistantConfigStore interface {
	loadAssistantConfig(context.Context) (storedAssistantConfig, bool, error)
	saveAssistantConfig(context.Context, storedAssistantConfig) error
}

type assistantEncryptor interface {
	Encrypt(string) (string, error)
	Decrypt(string) (string, error)
}

func (s sqlStore) loadAssistantConfig(ctx context.Context) (out storedAssistantConfig, found bool, err error) {
	var value string
	err = s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=$1`, assistantSettingKey).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return out, false, nil
	}
	if err != nil {
		return out, false, err
	}
	err = json.Unmarshal([]byte(value), &out)
	return out, true, err
}

func (s sqlStore) saveAssistantConfig(ctx context.Context, cfg storedAssistantConfig) error {
	value, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES ($1, $2, NOW())
ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=EXCLUDED.updated_at`, assistantSettingKey, string(value))
	return err
}

func (h *Handler) assistantConfig(ctx context.Context) (storedAssistantConfig, bool, error) {
	if h.aiConfigStore == nil {
		return storedAssistantConfig{}, false, nil
	}
	return h.aiConfigStore.loadAssistantConfig(ctx)
}

func (h *Handler) assistantEndpoint(raw string) (string, string, error) {
	base, endpoint, err := normalizeAssistantBaseURL(raw)
	if err == nil && h.aiAllowlist.RequireAllowlist {
		_, err = urlvalidator.ValidateHTTPSURL(base, h.aiAllowlist)
	}
	return base, endpoint, err
}

func (h *Handler) currentAssistant(ctx context.Context) *assistant {
	cfg, found, err := h.assistantConfig(ctx)
	if err != nil {
		return nil
	}
	if !found {
		return h.ai
	}
	if cfg.APIKeyEncrypted == "" || h.encryptor == nil {
		return nil
	}
	_, endpoint, err := h.assistantEndpoint(cfg.BaseURL)
	if err != nil {
		return nil
	}
	key, err := h.encryptor.Decrypt(cfg.APIKeyEncrypted)
	if err != nil || key == "" {
		return nil
	}
	return newAssistant(endpoint, key, cfg.Model, cfg.ReasoningEffort, true)
}

func assistantConfigView(cfg storedAssistantConfig, configured bool) gin.H {
	return gin.H{"base_url": cfg.BaseURL, "model": cfg.Model, "reasoning_effort": cfg.ReasoningEffort, "api_key_configured": configured}
}

func (h *Handler) AIConfig(c *gin.Context) {
	cfg, found, err := h.assistantConfig(c.Request.Context())
	if err != nil {
		response.InternalError(c, "无法读取 AI 客服配置")
		return
	}
	configured := cfg.APIKeyEncrypted != ""
	if !found {
		cfg = storedAssistantConfig{BaseURL: "https://ai.xnkaixin.eu.cc/", Model: "gpt-6.1-terra", ReasoningEffort: "medium"}
		if h.ai != nil {
			cfg = storedAssistantConfig{BaseURL: strings.TrimSuffix(h.ai.endpoint, "/chat/completions"), Model: h.ai.model, ReasoningEffort: h.ai.reasoningEffort}
			configured = true
		}
	}
	response.Success(c, assistantConfigView(cfg, configured))
}

func (h *Handler) UpdateAIConfig(c *gin.Context) {
	var req struct {
		BaseURL         string `json:"base_url"`
		APIKey          string `json:"api_key"`
		Model           string `json:"model"`
		ReasoningEffort string `json:"reasoning_effort"`
		ClearAPIKey     bool   `json:"clear_api_key"`
	}
	if !bind(c, &req) {
		return
	}
	base, endpoint, err := h.assistantEndpoint(req.BaseURL)
	if err != nil || len(base) > 512 {
		response.BadRequest(c, "Base URL 必须使用允许访问的公网 HTTPS 地址，不能包含账号、密码或查询参数")
		return
	}
	model, key := strings.TrimSpace(req.Model), strings.TrimSpace(req.APIKey)
	if !assistantModelID.MatchString(model) {
		response.BadRequest(c, "请输入有效的模型 ID")
		return
	}
	switch req.ReasoningEffort {
	case "", "none", "low", "medium", "high", "xhigh", "max":
	default:
		response.BadRequest(c, "不支持此推理档位")
		return
	}
	if len(key) > 4096 || strings.ContainsAny(key, "\r\n\x00") || (req.ClearAPIKey && key != "") {
		response.BadRequest(c, "API Key 格式不正确")
		return
	}
	if h.aiConfigStore == nil || h.encryptor == nil {
		response.InternalError(c, "AI 客服配置存储不可用")
		return
	}
	ctx := c.Request.Context()
	previous, found, err := h.assistantConfig(ctx)
	if err != nil {
		response.InternalError(c, "无法读取 AI 客服配置")
		return
	}
	cfg := storedAssistantConfig{BaseURL: base, Model: model, ReasoningEffort: req.ReasoningEffort}
	if !req.ClearAPIKey && key == "" {
		if found && previous.APIKeyEncrypted != "" {
			// 不把旧站点的凭证隐式发送给新站点（同一 API 路径的等价写法除外）。
			_, oldEndpoint, _ := normalizeAssistantBaseURL(previous.BaseURL)
			if endpoint != oldEndpoint {
				response.BadRequest(c, "更换 Base URL 时，请重新填写或移除 API Key")
				return
			}
			cfg.APIKeyEncrypted = previous.APIKeyEncrypted
		} else if !found && h.ai != nil {
			if endpoint != h.ai.endpoint {
				response.BadRequest(c, "更换 Base URL 时，请重新填写或移除 API Key")
				return
			}
			key = h.ai.key
		}
	}
	if key != "" {
		cfg.APIKeyEncrypted, err = h.encryptor.Encrypt(key)
		if err != nil {
			response.InternalError(c, "无法加密 API Key")
			return
		}
	}
	if err = h.aiConfigStore.saveAssistantConfig(ctx, cfg); err != nil {
		response.InternalError(c, "无法保存 AI 客服配置")
		return
	}
	response.Success(c, assistantConfigView(cfg, cfg.APIKeyEncrypted != ""))
}
