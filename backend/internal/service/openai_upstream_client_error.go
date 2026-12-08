package service

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// openAIUpstreamClientErrorFallbackType 是上游没给 error.type 时的兜底值。
// 与 handleCompatErrorResponse 对 400 的取值保持一致。
const openAIUpstreamClientErrorFallbackType = "invalid_request_error"

// openAIUpstreamClientErrorFallbackMessage 是上游连 message 都没给时的兜底文案。
// 仍然比 "Upstream request failed" 明确：它说明拒绝来自请求本身，而不是链路故障。
const openAIUpstreamClientErrorFallbackMessage = "Upstream rejected the request"

// isOpenAIDeterministicClientError 判断上游状态码是否表示「请求本身非法」。
//
// 只认 400：同一份请求体换任何账号、重试多少次都会得到同样的结果。
//   - 401/402/403 是网关运营方的凭据/账单问题，继续包成 502，不向客户端暴露上游账号状态。
//   - 404/405 既可能是模型不存在，也可能是上游 base_url 配错，同属运营方问题，保持现状。
//   - 429 已有独立分支映射成 429。
//   - 413 在更上面就按 request-body-too-large 走 failover 了。
func isOpenAIDeterministicClientError(statusCode int) bool {
	return statusCode == http.StatusBadRequest
}

// writeOpenAIUpstreamClientError 以 OpenAI 错误体形状回写确定性客户端错误。
//
// 保留上游的 type/code/param：客户端靠 param 定位是哪个字段非法（上游会给出形如
// input[8].tools[1].tools[2].parameters 的路径），靠 code 判断是否值得重试。归一成
// {type:"upstream_error", message:"Upstream request failed"} 会把这些信息全部抹掉。
//
// upstreamMsg 由调用方传入，调用方已做过 sanitizeUpstreamErrorMessage 与
// redactAgentIdentitySensitiveBody；这里不重复清洗，也不回落读取原始 body 的
// message，避免绕开那两道脱敏。
// writeOpenAIContextLengthExceededError writes the OpenAI Responses shape for a
// prompt that does not fit the model's context window, so clients can tell it
// apart from other rejected requests (for example to compact and resend).
func writeOpenAIContextLengthExceededError(c *gin.Context, statusCode int, message string) {
	c.JSON(statusCode, gin.H{
		"error": gin.H{
			"type":    "invalid_request_error",
			"code":    "context_length_exceeded",
			"message": message,
		},
	})
}

func writeOpenAIUpstreamClientError(c *gin.Context, statusCode int, body []byte, upstreamMsg string) {
	errorPayload := gin.H{"type": openAIUpstreamClientErrorFallbackType}
	if errType := strings.TrimSpace(gjson.GetBytes(body, "error.type").String()); errType != "" {
		errorPayload["type"] = errType
	}
	if code := strings.TrimSpace(extractUpstreamErrorCode(body)); code != "" {
		errorPayload["code"] = code
	}
	if param := strings.TrimSpace(gjson.GetBytes(body, "error.param").String()); param != "" {
		errorPayload["param"] = param
	}
	message := strings.TrimSpace(upstreamMsg)
	if message == "" {
		message = openAIUpstreamClientErrorFallbackMessage
	}
	errorPayload["message"] = message

	writeOpenAIErrorJSON(c, statusCode, gin.H{"error": errorPayload})
}

// 透传账号的诊断仍保留可操作字段；包含已配置的上游地址或凭据时整条降为通用错误，
// 避免仅清洗 message 后又从 code/param 暴露同一敏感值。
func writeOpenAIUpstreamClientErrorForAccount(c *gin.Context, statusCode int, body []byte, upstreamMsg string, account *Account) {
	if account != nil {
		values := []string{account.GetCredential("api_key"), account.GetCredential("access_token")}
		if upstreamURL, err := url.Parse(account.GetCredential("base_url")); err == nil {
			values = append(values, upstreamURL.Hostname())
		}
		fields := []string{upstreamMsg, gjson.GetBytes(body, "error.type").String(), extractUpstreamErrorCode(body), gjson.GetBytes(body, "error.param").String()}
		for _, value := range values {
			if value = strings.TrimSpace(value); value == "" {
				continue
			}
			for _, field := range fields {
				if strings.Contains(strings.ToLower(field), strings.ToLower(value)) {
					writeOpenAIUpstreamClientError(c, statusCode, nil, "Upstream request failed")
					return
				}
			}
		}
	}
	writeOpenAIUpstreamClientError(c, statusCode, body, upstreamMsg)
}

// 保活提交 200 后只能用合法终态回错，否则严格 SSE 客户端会忽略裸 JSON。
func writeOpenAIResponsesErrorAfterKeepalive(c *gin.Context, statusCode int, body []byte) bool {
	committed := StopOpenAICompactSSEKeepaliveCommitted(c)
	if c == nil || c.Writer == nil || (!committed && (!c.Writer.Written() || OpenAICompactKeepaliveAdjustedWrittenSize(c) >= 0)) {
		return false
	}
	errType := strings.TrimSpace(gjson.GetBytes(body, "error.type").String())
	if errType == "" {
		errType = "upstream_error"
	}
	message := extractOpenAISSEErrorMessage(body)
	MarkOpsStreamErrorValue(c, OpsStreamError{
		ErrType: errType, Code: extractUpstreamErrorCode(body), Message: message,
		IntendedStatus: statusCode, CountTowardsSLA: statusCode >= http.StatusInternalServerError,
	})
	c.Writer.Header().Set("Content-Type", "text/event-stream")
	_, _ = c.Writer.WriteString(buildOpenAIResponseFailedSSE("", "", 0, body, "Upstream request failed"))
	c.Writer.Flush()
	MarkResponseCommitted(c)
	return true
}

func writeOpenAIErrorJSON(c *gin.Context, statusCode int, payload gin.H) {
	body, _ := json.Marshal(payload)
	if !writeOpenAIResponsesErrorAfterKeepalive(c, statusCode, body) {
		c.JSON(statusCode, payload)
		// 完整 JSON 错误已经交付，阻止 handler 在尾部再拼接通用 SSE 终态。
		MarkResponseCommitted(c)
	}
}

// WriteOpenAIUpstreamClientError preserves a structured deterministic upstream
// client error when the handler has exhausted all eligible accounts.
func WriteOpenAIUpstreamClientError(c *gin.Context, statusCode int, body []byte, upstreamMsg string) {
	writeOpenAIUpstreamClientError(c, statusCode, body, upstreamMsg)
}
