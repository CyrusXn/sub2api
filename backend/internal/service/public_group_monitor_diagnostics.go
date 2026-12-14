package service

import (
	"regexp"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/util/logredact"
)

var monitorErrorURL = regexp.MustCompile(`(?i)https?://[^\s"<>]+`)
var monitorErrorStatus = regexp.MustCompile(`(?i)\b(?:returned|status(?: code)?|http)\s+(?:HTTP\s+)?([1-5]\d\d)(?:\b[: ]*)`)

// 详情只保留短错误摘要；不展示完整上游响应、URL 或请求头。
func RedactPublicGroupMonitorMessage(raw string) string {
	text := monitorErrorURL.ReplaceAllString(logredact.RedactText(raw, "token", "x-api-key", "x-auth-token"), "[URL 已隐藏]")
	return truncateString(strings.TrimSpace(strings.Join(strings.Fields(text), " ")), 512)
}

func publicGroupMonitorProbeError(raw string, account *Account) string {
	if status := monitorErrorStatus.FindStringSubmatchIndex(raw); status != nil {
		body := strings.TrimSpace(raw[status[1]:])
		code := raw[status[2]:status[3]]
		if strings.HasPrefix(body, "{") {
			body = extractUpstreamErrorMessage([]byte(body))
		} else if strings.ContainsAny(body, "<>{}\n\r") || len(body) > 512 {
			body = ""
		}
		raw = "HTTP " + code
		if body != "" {
			raw += " · " + body
		}
	} else if _, body, found := strings.Cut(raw, ": {"); found {
		// SSE 错误有时只提供 JSON 且没有 HTTP 状态码。
		if message := extractUpstreamErrorMessage([]byte("{" + body)); message != "" {
			raw = message
		} else {
			raw = "上游返回错误事件"
		}
	} else if strings.ContainsAny(raw, "<>{}\n\r") || len(raw) > 1024 {
		raw = "探针请求失败，未取得可展示的错误摘要"
	}
	for _, field := range []string{"api_key", "access_token", "refresh_token", "token", "password", "client_secret"} {
		if secret := account.GetCredential(field); len(secret) >= 4 {
			raw = strings.ReplaceAll(raw, secret, "***")
		}
	}
	for _, secret := range account.GetHeaderOverrides() {
		if len(secret) >= 4 {
			raw = strings.ReplaceAll(raw, secret, "***")
		}
	}
	return RedactPublicGroupMonitorMessage(raw)
}
