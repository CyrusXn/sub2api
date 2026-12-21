package service

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const openAIHTTPAttemptKey = "openai_http_account_attempt"

type openAIHTTPAttempt struct {
	firstID, currentID int64
	replayed           bool
}

// BeginOpenAIHTTPAccountAttempt 只跟踪本次请求实际进入转发的账号，不把选号失败当作切号。
func BeginOpenAIHTTPAccountAttempt(c *gin.Context, id int64) {
	if c == nil || id <= 0 {
		return
	}
	v, _ := c.Get(openAIHTTPAttemptKey)
	a, _ := v.(*openAIHTTPAttempt)
	if a == nil {
		a = &openAIHTTPAttempt{firstID: id}
		c.Set(openAIHTTPAttemptKey, a)
	}
	a.currentID = id
}

func switchedOpenAIHTTPAttempt(c *gin.Context, id int64) *openAIHTTPAttempt {
	if c == nil {
		return nil
	}
	v, _ := c.Get(openAIHTTPAttemptKey)
	a, _ := v.(*openAIHTTPAttempt)
	if a == nil || a.firstID == id || a.currentID != id {
		return nil
	}
	return a
}

// 只在新账号明确拒绝旧响应引用、客户端已带可独立续接的工具历史时重试。
// 不改用户消息，不合成工具结果，不把普通 invalid_prompt 当作历史引用失效。
func recoverOpenAIHTTPContinuation(c *gin.Context, account *Account, status int, body, failure []byte, budget *openAIResponsesRejectedFieldRetryState) ([]byte, bool) {
	if account == nil || !account.IsOpenAIApiKey() || (status != http.StatusBadRequest && status != http.StatusNotFound) {
		return nil, false
	}
	a := switchedOpenAIHTTPAttempt(c, account.ID)
	if a == nil || a.replayed || c.Request == nil || c.Request.Context().Err() != nil || IsResponseCommitted(c) || ResponsesTextRecoveryActive(c) || isOpenAIResponsesCompactPath(c) || IsOpenAINativeCompactionV2(c) {
		return nil, false
	}
	if gjson.GetBytes(failure, "error.code").String() != "previous_response_not_found" {
		return nil, false
	}
	root := parseRawJSONView(body)
	if root.Get("store").Type != gjson.False || !openAIResponseIDPattern.MatchString(root.Get("previous_response_id").Str) ||
		root.Get("conversation").Exists() || root.Get("prompt").Exists() || root.Get("context_management").Exists() ||
		root.Get("background").Bool() || hasDuplicateJSONObjectKeys(root) {
		return nil, false
	}
	if !replayableOpenAIToolHistory(root.Get("input")) {
		SetOpenAIDiagnosticDecision(c, "unsafe_replay", status)
		return nil, false
	}
	next := RemovePreviousResponseIDFromBody(body)
	if gjson.GetBytes(next, "previous_response_id").Exists() || !budget.Allow(next) {
		return nil, false
	}
	a.replayed = true
	SetOpenAIDiagnosticDecision(c, "rejected_field", status)
	return next, true
}

func replayableOpenAIToolHistory(input gjson.Result) bool {
	if !input.IsArray() {
		return false
	}
	calls := make(map[string]string)
	hasUser, hasOutput, valid := false, false, true
	input.ForEach(func(_, item gjson.Result) bool {
		if !item.IsObject() || hasDuplicateJSONObjectKeys(item) {
			valid = false
			return false
		}
		kind := item.Get("type").String()
		id := item.Get("call_id").Str
		switch kind {
		case "message", "":
			role := item.Get("role").Str
			if (role != "user" && role != "developer" && role != "system" && role != "assistant") || !replayableOpenAIText(item.Get("content")) {
				valid = false
				return false
			}
			hasUser = hasUser || role == "user"
		case "reasoning":
			if item.Get("encrypted_content").Str == "" {
				valid = false
				return false
			}
		case "function_call", "custom_tool_call":
			args := "arguments"
			if kind == "custom_tool_call" {
				args = "input"
			}
			if !hasUser || strings.TrimSpace(id) == "" || calls[id] != "" || strings.TrimSpace(item.Get("name").Str) == "" || item.Get(args).Type != gjson.String {
				valid = false
				return false
			}
			calls[id] = kind
		case "function_call_output", "custom_tool_call_output":
			output := item.Get("output")
			if calls[id] != strings.TrimSuffix(kind, "_output") || (output.Type != gjson.String && !replayableOpenAIText(output)) {
				valid = false
				return false
			}
			calls[id] = "done"
			hasOutput = true
		default:
			// item_reference、压缩项及未知工具都可能仅能由原上游解析。
			valid = false
			return false
		}
		return true
	})
	if !valid || !hasOutput {
		return false
	}
	for _, state := range calls {
		if state != "done" {
			return false
		}
	}
	return true
}

// 文件、图片和仅包含 ID 的内容不能证明新账号可以自行还原本轮。
func replayableOpenAIText(content gjson.Result) bool {
	if content.Type == gjson.String {
		return strings.TrimSpace(content.Str) != ""
	}
	if !content.IsArray() {
		return false
	}
	valid := false
	content.ForEach(func(_, part gjson.Result) bool {
		kind := part.Get("type").Str
		valid = (kind == "input_text" || kind == "output_text") && strings.TrimSpace(part.Get("text").Str) != "" && !hasDuplicateJSONObjectKeys(part)
		return valid
	})
	return valid
}
