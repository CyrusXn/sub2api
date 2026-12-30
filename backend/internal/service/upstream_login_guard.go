package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/google/uuid"
)

var ErrUpstreamLoginPaused = errors.New("upstream web login paused")

type UpstreamLoginGuard interface {
	BeginLogin(ctx context.Context, host string, version time.Time, attempt string) (bool, error)
	FinishLogin(ctx context.Context, host string, version time.Time, attempt, notice string) (bool, error)
}

func browserLoginOnly(host string) bool {
	return strings.EqualFold(strings.TrimRight(strings.TrimSpace(host), "."), "sub2api.zquant.site")
}

// 部分站点不返回 401，而是把过期会话重定向到登录页。只识别目标路径，不跟随跳转。
func isUpstreamLoginRedirect(resp *http.Response) bool {
	if resp.StatusCode < 300 || resp.StatusCode >= 400 {
		return false
	}
	location, err := resp.Location()
	if err != nil {
		return false
	}
	for _, part := range strings.Split(strings.ToLower(location.Path), "/") {
		switch part {
		case "login", "signin", "sign-in", "sign_in":
			return true
		}
	}
	return false
}

type siteLoginResult struct {
	cachedWebAccountToken
	status int
	reason string
	retry  time.Duration
}

// 所有探测入口共用同一份会话。进程内合并并发，跨实例先持久占位，再发送一次登录请求。
func (s *UpstreamBillingProbeService) siteSession(ctx context.Context, account *Account, baseURL string, c *ResolvedUpstreamSiteCredential, proxy string, profile *tlsfingerprint.Profile, now time.Time, wallet bool) siteLoginResult {
	if c == nil || c.Host != mustUpstreamHost(baseURL) || browserLoginOnly(c.Host) {
		return siteLoginResult{reason: "web_login_paused"}
	}
	username := strings.TrimSpace(c.Username)
	if isPiteUpstreamSite(c.Host) {
		if token, id, ok := parsePiteStoredSystemSession(username, c.Password); ok {
			return siteLoginResult{cachedWebAccountToken: cachedWebAccountToken{token: token, userID: id}, status: http.StatusOK}
		}
	}
	key := webAccountTokenCacheKey(baseURL, username)
	if key == "" || c.Password == "" {
		return siteLoginResult{reason: "missing_web_login_credentials"}
	}
	v, _, _ := s.webLoginGroup.Do(key+"|"+c.Version.UTC().Format(time.RFC3339Nano), func() (any, error) {
		s.webTokenMu.Lock()
		cached := s.webTokens[key]
		s.webTokenMu.Unlock()
		// 钱包沿用已存在的会话；一旦服务端拒绝，直接暂停，不能换账号重登。
		if cached.token != "" && cached.version.Equal(c.Version) && (wallet || now.Add(30*time.Second).Before(cached.expiresAt)) {
			return siteLoginResult{cachedWebAccountToken: cached, status: http.StatusOK}, nil
		}
		attempt := uuid.NewString()
		ok, err := s.upstreamSites.repo.BeginLogin(ctx, c.Host, c.Version, attempt)
		if err != nil || !ok {
			return siteLoginResult{reason: "web_login_paused"}, nil
		}
		var result siteLoginResult
		ttl := 15 * time.Minute
		if upstreamSiteProtocolForHost(c.Host) == "newapi" {
			result.token, result.userID, result.status, result.reason, result.retry = s.newAPIWebAccountLogin(ctx, account, baseURL, username, c.Password, proxy, profile, now)
		} else {
			payload, _ := json.Marshal(map[string]string{"email": username, "password": c.Password})
			result.token, ttl, result.status, result.reason, result.retry = s.webAccountLogin(ctx, account, baseURL, proxy, profile, payload, now)
		}
		if result.token == "" && result.reason == "" {
			result.reason = "web_login_failed"
		}
		if !s.finishSiteLogin(c, attempt, result.status, result.reason) {
			return siteLoginResult{reason: "web_login_paused"}, nil
		}
		if result.reason == "" {
			if ttl <= 0 {
				ttl = 15 * time.Minute
			}
			result.expiresAt = now.Add(ttl)
			result.version = c.Version
			s.webTokenMu.Lock()
			s.webTokens[key] = result.cachedWebAccountToken
			s.webTokenMu.Unlock()
		}
		return result, nil
	})
	return v.(siteLoginResult)
}

// 只写固定分类，不记录上游正文、用户名或凭据；请求超时后仍须完成暂停和通知。
func (s *UpstreamBillingProbeService) finishSiteLogin(c *ResolvedUpstreamSiteCredential, attempt string, status int, reason string) bool {
	notice := ""
	if reason != "" {
		notice = fmt.Sprintf("站点 %s：%s。已暂停该站点所有账号的自动网页登录，API Key 查询不受此开关影响。请先在上游官网核实安全状态，再到「上游站点账号」重新输入并保存凭据。", c.Host, loginFailureDescription(status, reason))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	changed, err := s.upstreamSites.repo.FinishLogin(ctx, c.Host, c.Version, attempt, notice)
	if err != nil {
		slog.Error("上游登录状态保存失败", "host", c.Host)
	}
	return err == nil && changed
}

func loginFailureDescription(status int, reason string) string {
	detail := "登录未返回有效会话，请核对账号、密码及安全验证要求"
	switch {
	case reason == "web_verification_required":
		detail = "上游要求浏览器安全验证或二次认证"
	case status == http.StatusForbidden:
		detail = "上游拒绝访问，请核查权限或安全验证要求"
	case status == http.StatusUnauthorized || reason == "web_auth_failed":
		detail = "登录凭据或已有会话被拒绝"
	case status == http.StatusTooManyRequests:
		detail = "上游限制了请求频率"
	case status >= 500:
		detail = "上游登录服务异常"
	case reason == "request_failed":
		detail = "登录网络请求失败或超时"
	case reason == "request_build_failed":
		detail = "无法创建登录请求"
	case reason == "response_read_failed" || reason == "response_too_large" || reason == "empty_response":
		detail = "无法读取登录响应"
	}
	if status >= 100 && status <= 599 {
		detail += fmt.Sprintf("（HTTP %d）", status)
	}
	return detail
}

// 已有会话失效同样不能触发下一次登录；同一版本只有首个失败写入通知。
func (s *UpstreamBillingProbeService) stopRejectedSession(c *ResolvedUpstreamSiteCredential, status int, reason string) bool {
	if status != http.StatusUnauthorized && status != http.StatusForbidden && reason != "web_auth_failed" && reason != "web_forbidden" && reason != "web_verification_required" {
		return false
	}
	if reason == "" {
		reason = "web_auth_failed"
	}
	s.finishSiteLogin(c, "", status, reason)
	key := webAccountTokenCacheKey("https://"+c.Host, c.Username)
	s.webTokenMu.Lock()
	if s.webTokens[key].version.Equal(c.Version) {
		delete(s.webTokens, key)
	}
	s.webTokenMu.Unlock()
	return true
}
