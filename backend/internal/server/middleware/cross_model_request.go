package middleware

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

func crossModelEndpoint(path string) bool {
	switch path {
	case "/v1/messages", "/v1/responses", "/responses", "/backend-api/codex/responses", "/v1/chat/completions", "/chat/completions":
		return true
	}
	return strings.HasPrefix(path, "/v1beta/models/") && (strings.HasSuffix(path, ":generateContent") || strings.HasSuffix(path, ":streamGenerateContent"))
}

// Claude Code 的 keep:all 表示不删减历史，其余编辑指令依赖原供应商实现。
func keepsClaudeHistory(v gjson.Result) bool {
	edits := v.Get("edits")
	item := edits.Get("0")
	return v.IsObject() && len(v.Map()) == 1 && edits.IsArray() && len(edits.Array()) == 1 &&
		len(item.Map()) == 2 && item.Get("type").String() == "clear_thinking_20251015" && item.Get("keep").String() == "all"
}

// 不把服务端资源引用、缺少调用的工具结果、已签名的私有状态发往另一个供应商。
func portableModelRequest(path, model string, body []byte) *service.CrossModelRequirements {
	if !crossModelEndpoint(path) || !gjson.ValidBytes(body) || !service.IsTextStreamPlaceholderEligible(path, model, body) {
		return nil
	}
	doc := gjson.ParseBytes(body)
	if !doc.IsObject() || (!strings.HasPrefix(path, "/v1beta/") && doc.Get("model").String() != model) {
		return nil
	}
	for _, k := range []string{"previous_response_id", "conversation", "prompt", "cachedContent", "cached_content", "container", "session", "context_management", "background", "file_ids", "audio"} {
		v := doc.Get(k)
		if k == "context_management" && path == "/v1/messages" && keepsClaudeHistory(v) {
			continue
		}
		if v.Type != gjson.Null && v.Type != gjson.False {
			return nil
		}
	}
	req := &service.CrossModelRequirements{InputBytes: int64(len(body))}
	gemini := strings.HasPrefix(path, "/v1beta/")
	if gemini {
		if v := doc.Get("generationConfig.thinkingConfig.thinkingBudget"); v.Exists() {
			if v.Type != gjson.Number || v.Int() < -1 || v.Float() != float64(v.Int()) || doc.Get("generationConfig.thinkingConfig.thinkingLevel").Exists() {
				return nil
			}
			req.Reasoning = v.Int() != 0
		}
	}
	for _, k := range []string{"max_tokens", "max_output_tokens", "max_completion_tokens", "generationConfig.maxOutputTokens"} {
		if v := doc.Get(k); v.Exists() {
			if v.Type != gjson.Number || v.Int() <= 0 || v.Float() != float64(v.Int()) {
				return nil
			}
			req.MaxOutput = max(req.MaxOutput, v.Int())
		}
	}
	for _, k := range []string{"reasoning.effort", "reasoning_effort", "thinking.type", "generationConfig.thinkingConfig.thinkingLevel"} {
		v := doc.Get(k).String()
		if v != "" && v != "disabled" && v != "none" {
			req.Reasoning = true
		}
	}
	for _, tool := range doc.Get("tools").Array() {
		if gemini && (len(tool.Map()) != 1 || len(tool.Get("functionDeclarations").Array()) == 0) {
			return nil
		}
		switch tool.Get("type").String() {
		case "function", "custom", "namespace", "tool_search", "web_search", "web_search_preview", "":
		default:
			return nil
		}
	}
	calls := map[string]bool{}
	geminiCalls := map[string]string{}
	check := func(id string, output bool) bool {
		if id == "" {
			return false
		}
		pending, seen := calls[id]
		if output && !pending || !output && seen {
			return false
		}
		calls[id] = !output
		return true
	}
	for _, field := range []string{"input", "messages", "contents"} {
		items := doc.Get(field)
		if !items.IsArray() {
			continue
		}
		for i, item := range items.Array() {
			if item.Get("role").String() == "tool" && !check(item.Get("tool_call_id").String(), true) {
				return nil
			}
			for _, tc := range item.Get("tool_calls").Array() {
				if !check(tc.Get("id").String(), false) {
					return nil
				}
			}
			parts := []gjson.Result{item}
			for _, name := range []string{"content", "parts"} {
				if v := item.Get(name); v.IsArray() {
					parts = append(parts, v.Array()...)
				}
			}
			for j, part := range parts {
				if gemini && field == "contents" {
					if part.Get("inlineData").Exists() || part.Get("inline_data").Exists() || part.Get("file_data").Exists() || part.Get("executableCode").Exists() || part.Get("codeExecutionResult").Exists() {
						return nil
					}
					if call := part.Get("functionCall"); call.Exists() {
						id, name := call.Get("id").String(), call.Get("name").String()
						if id == "" {
							id = fmt.Sprintf("call_gemini_%d_%d", i, j-1)
						}
						if item.Get("role").String() != "model" || name == "" || !check(id, false) {
							return nil
						}
						geminiCalls[id] = name
					}
					if result := part.Get("functionResponse"); result.Exists() {
						id, name := result.Get("id").String(), result.Get("name").String()
						if id == "" {
							for candidate, fn := range geminiCalls {
								if fn == name {
									if id != "" {
										return nil
									}
									id = candidate
								}
							}
						}
						if name == "" || geminiCalls[id] != name || !check(id, true) {
							return nil
						}
						delete(geminiCalls, id)
					}
				}
				if part.Get("file_id").Exists() || part.Get("fileData").Exists() {
					return nil
				}
				switch part.Get("type").String() {
				case "item_reference", "input_file", "file", "document", "input_audio", "redacted_thinking", "compaction", "computer_call", "computer_call_output", "server_tool_use", "mcp_call":
					return nil
				case "input_image", "image", "image_url":
					req.Image = true
				case "tool_use":
					if !check(part.Get("id").String(), false) {
						return nil
					}
				case "tool_result":
					if !check(part.Get("tool_use_id").String(), true) {
						return nil
					}
				case "function_call", "custom_tool_call":
					if !check(part.Get("call_id").String(), false) {
						return nil
					}
				case "function_call_output", "custom_tool_call_output":
					if !check(part.Get("call_id").String(), true) {
						return nil
					}
				case "thinking":
					// 跨供应商时只保留可读思考文本；签名在目标供应商
					// 上无效，由 applyCrossModel 做定向净化。
				}
			}
		}
	}
	for _, pending := range calls {
		if pending {
			return nil
		}
	}
	return req
}

func applyCrossModel(c *gin.Context, selected *service.APIKey, body []byte) bool {
	if selected.RouteTargetModel == "" {
		return true
	}
	target := selected.RouteTargetModel
	if action := c.Param("modelAction"); action != "" {
		_, suffix, ok := strings.Cut(action, ":")
		if !ok {
			return false
		}
		for i := range c.Params {
			if c.Params[i].Key == "modelAction" {
				c.Params[i].Value = "/" + target + ":" + suffix
			}
		}
		c.Request.URL.Path = "/v1beta/models/" + target + ":" + suffix
		c.Request.URL.RawPath = ""
		requestmodel.ResetRequestBody(c.Request, sanitizeCrossModelRequestBody(body))
	} else {
		updated := sanitizeCrossModelRequestBody(body)
		updated = service.ReplaceModelInBody(updated, target)
		if gjson.GetBytes(updated, "model").String() != target {
			return false
		}
		requestmodel.ResetRequestBody(c.Request, updated)
	}
	c.Header("X-Sub2API-Route-Model", target)
	c.Header("X-Sub2API-Route-Reason", selected.RouteReason)
	return true
}

// sanitizeCrossModelRequestBody 去除只对来源供应商有意义的推理签名。
// 文本、工具调用和工具结果保留；文件、服务端工具等不可移植内容在前面的
// portableModelRequest 中已拒绝。只有确认要切换到另一个型号时才调用，避免
// 影响原型号的正常会话。
func sanitizeCrossModelRequestBody(body []byte) []byte {
	var root any
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&root); err != nil {
		return body
	}
	changed := false
	// 只遍历协议定义的消息和内容块；工具参数、返回值和 JSON Schema 属于用户。
	clean := func(node map[string]any, gemini bool) {
		name := ""
		switch {
		case gemini:
			name = "thoughtSignature"
		case node["type"] == "reasoning":
			name = "encrypted_content"
		case node["type"] == "thinking":
			name = "signature"
		}
		if name != "" {
			if _, ok := node[name]; ok {
				delete(node, name)
				changed = true
			}
		}
	}
	doc, _ := root.(map[string]any)
	for _, field := range []string{"input", "messages", "contents"} {
		entries, _ := doc[field].([]any)
		for _, entry := range entries {
			item, _ := entry.(map[string]any)
			if field == "input" {
				clean(item, false)
			}
			partsKey := "content"
			if field == "contents" {
				partsKey = "parts"
			}
			if field == "input" && item["type"] != nil && item["type"] != "message" {
				continue
			}
			parts, _ := item[partsKey].([]any)
			for _, part := range parts {
				node, _ := part.(map[string]any)
				clean(node, field == "contents")
			}
		}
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

func prepareCrossModel(c *gin.Context, key *service.APIKey, q *service.KeyRouteRequest, body []byte) ([]byte, bool) {
	if !key.Routing.CrossModelFallbackEnabled() || q.ForcePlatform != "" || c.Request.Method != http.MethodPost || !crossModelEndpoint(q.Path) {
		return body, true
	}
	if body == nil {
		_, raw, ok := groupModelAllowlistModelsFromBody(c)
		if !ok {
			return nil, false
		}
		body = raw
	}
	body = requestmodel.TrimUTF8BOM(body)
	if _, conflict := requestmodel.ConflictingField(c.GetHeader("Content-Type"), body); conflict {
		MarkIngressRejected(c, IngressRejectConflictingRequestFields)
		writeGatewayInvalidRequest(c, 400, "请求中存在重复字段")
		c.Abort()
		return nil, false
	}
	if strings.HasSuffix(q.Path, "/responses") {
		body = prepareCrossResponseHistory(c, key, body)
		if socketHistory(c) != nil && gjson.GetBytes(body, "previous_response_id").Type != gjson.Null {
			writeGatewayInvalidRequest(c, 400, "无法安全恢复前文，请重发完整输入")
			c.Abort()
			return nil, false
		}
	}
	q.Cross = portableModelRequest(q.Path, q.Model, body)
	bindCrossAttempt(c, q, body)
	return body, true
}
