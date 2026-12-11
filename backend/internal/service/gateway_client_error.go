package service

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/tidwall/gjson"
)

// 仅在错误文本里识别常见带版本的型号，不把普通品牌名或错误码当作型号。
var gatewayErrorModelPattern = regexp.MustCompile(`(?i)(?:(?:gpt|claude|gemini|grok|deepseek|qwen|kimi|glm|ernie|llama|mistral)[-._](?:[a-z]+[-._])*[a-z]?[0-9][a-z0-9._-]*|o[1-9][0-9]*(?:[-._][a-z0-9][a-z0-9._-]*)?)`)
var gatewayErrorModelContext = regexp.MustCompile("(?i)(?:\\bmodel(?: name| id)?[ :=]+|模型[ ：:]*)(?:\"([^\"\\r\\n]+)\"|'([^'\\r\\n]+)'|`([^`\\r\\n]+)`)")

// SanitizeGatewayErrorMessage 只处理用户可见错误，不参与上游故障识别。
func SanitizeGatewayErrorMessage(message string, models ...string) string {
	if message == "" {
		return message
	}
	// 部分上游不返回实际型号字段，但会明确将型号放在 Model "..." 后。
	for _, match := range gatewayErrorModelContext.FindAllStringSubmatch(message, -1) {
		for _, name := range match[1:] {
			if name != "" {
				models = append(models, name)
			}
		}
	}
	var matches [][]int
	for _, model := range models {
		if model = strings.TrimSpace(model); model != "" && len(model) <= 256 {
			matches = append(matches, regexp.MustCompile(`(?i)`+regexp.QuoteMeta(model)).FindAllStringIndex(message, -1)...)
		}
	}
	matches = append(matches, gatewayErrorModelPattern.FindAllStringIndex(message, -1)...)
	if len(matches) == 0 {
		return message
	}
	// 同一位置取最长的完整模型名，避免只去掉公开名、留下版本后缀。
	spans := make(map[int]int, len(matches))
	for _, m := range matches {
		i, j := m[0], m[1]
		for j > i && message[j-1] == '.' {
			j-- // 句号不是型号的一部分。
		}
		if j == i || (i > 0 && gatewayErrorModelTokenChar(message[i-1])) ||
			(j < len(message) && gatewayErrorModelTokenChar(message[j]) &&
				(message[j] != '.' || j+1 < len(message) && gatewayErrorModelTokenChar(message[j+1]))) {
			continue
		}
		if i > 0 && j < len(message) && strings.ContainsRune("\"'`", rune(message[i-1])) && message[i-1] == message[j] {
			i--
			j++
		}
		if j > spans[i] {
			spans[i] = j
		}
	}
	if len(spans) == 0 {
		return message
	}
	var out strings.Builder
	for i := 0; i < len(message); {
		j := spans[i]
		if j == 0 {
			out.WriteByte(message[i])
			i++
			continue
		}
		prefix := strings.ToLower(strings.TrimRight(out.String(), " \t"))
		suffix := strings.TrimLeft(message[j:], " \t")
		switch {
		case strings.TrimSpace(prefix) == "" && strings.HasPrefix(strings.ToLower(suffix), "does not support reasoning effort "):
			out.Reset() // 保留客户端约定的 reasoning effort 错误原句。
			j = len(message) - len(suffix)
		case prefix == "model" || strings.HasSuffix(prefix, " model") || strings.HasSuffix(prefix, "模型"):
			text := strings.TrimRight(out.String(), " \t")
			out.Reset()
			out.WriteString(text)
		default:
			out.WriteString("the requested model")
		}
		i = j
	}
	return strings.TrimSpace(out.String())
}

func gatewayErrorModelTokenChar(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_' || b == '-' || b == '.'
}

// SanitizeGatewayErrorJSON 只处理明确的协议错误对象。普通正文和工具参数
// 即使提到了模型，也保持原字节。force 用于 HTTP 4xx/5xx 和显式 SSE error 事件。
func SanitizeGatewayErrorJSON(body []byte, force bool, models ...string) []byte {
	if !force && !bytes.Contains(body, []byte(`"error"`)) && !bytes.Contains(body, []byte(`"response.failed"`)) {
		return body
	}
	if !force && !gjson.GetBytes(body, "error").Exists() && !gjson.GetBytes(body, "response.error").Exists() {
		kind := gjson.GetBytes(body, "type").String()
		if kind != "error" && kind != "response.failed" {
			return body
		}
	}
	var root map[string]any
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if !gjson.ValidBytes(body) || decoder.Decode(&root) != nil || root == nil {
		return body
	}
	response, _ := root["response"].(map[string]any)
	kind, _ := root["type"].(string)
	if !force && kind != "response.failed" && kind != "error" && root["error"] == nil && response["error"] == nil {
		return body
	}
	errorObject, _ := root["error"].(map[string]any)
	responseError, _ := response["error"].(map[string]any)
	for _, obj := range []map[string]any{root, response, errorObject, responseError} {
		models = collectGatewayErrorModelFields(obj, models)
	}
	// response.failed 的 model 字段可能被严格客户端作为必填字符串读取。
	// 保留协议形状，但不在失败事件里回显实际或公开型号。
	responseModel, hadResponseModel := response["model"]
	if kind == "response.failed" && hadResponseModel {
		delete(response, "model")
	}
	changed := sanitizeGatewayErrorObject(errorObject, models)
	changed = sanitizeGatewayErrorObject(responseError, models) || changed
	changed = sanitizeGatewayErrorFields(root, models) || changed
	changed = sanitizeGatewayErrorFields(response, models) || changed
	if kind == "response.failed" && hadResponseModel {
		response["model"] = ""
		changed = responseModel != "" || changed
	}
	if !changed {
		return body
	}
	updated, err := json.Marshal(root)
	if err != nil {
		return body
	}
	return updated
}

func gatewayErrorModelField(key string) bool {
	switch strings.ToLower(strings.ReplaceAll(key, "_", "")) {
	case "model", "modelid", "modelname", "modelversion", "upstreammodel", "resolvedmodel", "providermodel", "requestedmodel":
		return true
	}
	return false
}

func collectGatewayErrorModelFields(obj map[string]any, models []string) []string {
	for key, val := range obj {
		if gatewayErrorModelField(key) {
			if name, ok := val.(string); ok {
				models = append(models, name)
			}
		}
	}
	return models
}

func sanitizeGatewayErrorFields(obj map[string]any, models []string) bool {
	changed := false
	for key, val := range obj {
		if gatewayErrorModelField(key) {
			delete(obj, key)
			changed = true
			continue
		}
		switch strings.ToLower(key) {
		case "message", "error", "detail", "description", "error_description":
			if text, ok := val.(string); ok {
				if clean := SanitizeGatewayErrorMessage(text, models...); clean != text {
					obj[key] = clean
					changed = true
				}
			}
		}
	}
	return changed
}

func sanitizeGatewayErrorObject(obj map[string]any, models []string) bool {
	changed := sanitizeGatewayErrorFields(obj, models)
	// Gemini 的结构化详情在 details[] 内，保留原因码及非型号字段。
	if details, ok := obj["details"].([]any); ok {
		for _, detail := range details {
			if data, ok := detail.(map[string]any); ok {
				meta, _ := data["metadata"].(map[string]any)
				changed = sanitizeGatewayErrorFields(data, models) || changed
				changed = sanitizeGatewayErrorFields(meta, models) || changed
			}
		}
	}
	return changed
}
