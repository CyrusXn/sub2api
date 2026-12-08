package service

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const responsesTextRecoveryKey = "responses_text_recovery"
const responsesTextRecoveryMaxBytes = 256 * 1024
const responsesRecoveryInstruction = "继续你上面的回答。请逐字重现以下末尾原文，然后紧接着续写；不要添加引号、标题、提示或解释："

// ResponsesTextRecovery 只支持无状态的单条文本输出。首个账号边生成边交付，
// 恢复候选则暂存到完整成功，避免再次断流时把未经确认的拼接交给客户。
type ResponsesTextRecovery struct {
	writer              *textStreamProtocolWriter
	original, candidate responsesRecoveryText
	responseID, model   string
	createdAt           int64
	nextSequence        int
	active              bool
}

type responsesRecoveryText struct {
	text                                                  strings.Builder
	itemID                                                string
	index                                                 int64
	itemAdded, partAdded, partClosed, itemClosed, invalid bool
	completed                                             string
}

func EnableResponsesTextRecovery(c *gin.Context, body []byte) *ResponsesTextRecovery {
	if !gjson.ValidBytes(body) || gjson.GetBytes(body, "stream").Type != gjson.True ||
		gjson.GetBytes(body, "store").Type != gjson.False || !responsesTextRecoveryInput(body).IsArray() {
		return nil
	}
	// 不允许跨账号迁移会话、工具、附件、结构化输出和服务端引用。
	for _, field := range []string{"previous_response_id", "conversation", "prompt", "response_format", "include", "additional_tools", "context_management", "background"} {
		if value := gjson.GetBytes(body, field); value.Exists() && value.Type != gjson.Null && value.Type != gjson.False {
			return nil
		}
	}
	if tools := gjson.GetBytes(body, "tools"); tools.Exists() && (!tools.IsArray() || len(tools.Array()) > 0) {
		return nil
	}
	if format := gjson.GetBytes(body, "text.format.type").String(); format != "" && format != "text" {
		return nil
	}
	for _, item := range responsesTextRecoveryInput(body).Array() {
		kind := item.Get("type").String()
		content := item.Get("content")
		if (kind != "" && kind != "message") || item.Get("id").Exists() || !item.Get("role").Exists() {
			return nil
		}
		if content.Type == gjson.String {
			continue
		}
		if !content.IsArray() || len(content.Array()) == 0 {
			return nil
		}
		for _, part := range content.Array() {
			if kind := part.Get("type").String(); (kind != "input_text" && kind != "output_text") || part.Get("text").Type != gjson.String {
				return nil
			}
		}
	}
	r := &ResponsesTextRecovery{}
	c.Set(responsesTextRecoveryKey, r)
	return r
}

func responsesTextRecoveryInput(body []byte) gjson.Result {
	input := gjson.GetBytes(body, "input")
	if input.Type == gjson.String {
		return gjson.Parse(`[{"role":"user","content":` + input.Raw + `}]`)
	}
	return input
}

func responsesTextRecovery(c *gin.Context) *ResponsesTextRecovery {
	if c == nil {
		return nil
	}
	value, _ := c.Get(responsesTextRecoveryKey)
	r, _ := value.(*ResponsesTextRecovery)
	return r
}

func (r *ResponsesTextRecovery) Active() bool { return r != nil && r.active }

func (r *ResponsesTextRecovery) BuildAttempt(body []byte) ([]byte, error) {
	if !r.Active() {
		return body, nil
	}
	r.writer.mu.Lock()
	r.candidate = responsesRecoveryText{}
	r.writer.pending = ""
	r.writer.mu.Unlock()
	input := responsesTextRecoveryInput(body)
	messages := make([]json.RawMessage, 0, len(input.Array())+2)
	for _, item := range input.Array() {
		messages = append(messages, json.RawMessage(item.Raw))
	}
	prefix := r.original.text.String()
	assistant, err := json.Marshal(gin.H{"type": "message", "role": "assistant", "content": prefix})
	if err != nil {
		return nil, err
	}
	instruction, err := json.Marshal(gin.H{"type": "message", "role": "user", "content": responsesRecoveryInstruction + "\n" + responsesRecoveryAnchor(prefix)})
	if err != nil {
		return nil, err
	}
	return sjson.SetBytes(body, "input", append(messages, assistant, instruction))
}

func responsesRecoveryAnchor(text string) string {
	runes := []rune(text)
	if len(runes) <= 96 {
		return text
	}
	return string(runes[len(runes)-96:])
}

func (r *ResponsesTextRecovery) start() bool {
	if r == nil || r.writer == nil {
		return false
	}
	r.writer.mu.Lock()
	defer r.writer.mu.Unlock()
	if r.writer.err != nil {
		return false
	}
	if r.active {
		return true
	}
	o := &r.original
	if o.invalid || o.partClosed || o.itemClosed || r.responseID == "" || !o.partAdded ||
		strings.TrimSpace(o.text.String()) == "" || o.itemID == "" {
		return false
	}
	r.active = true
	return true
}

func (r *ResponsesTextRecovery) observe(kind, payload string) {
	if r.active {
		r.candidate.observe(kind, payload)
		return
	}
	if r.original.invalid {
		return
	}
	if kind == "response.created" {
		r.responseID = gjson.Get(payload, "response.id").String()
		r.model = gjson.Get(payload, "response.model").String()
		r.createdAt = gjson.Get(payload, "response.created_at").Int()
	}
	if seq := gjson.Get(payload, "sequence_number"); seq.Exists() && int(seq.Int()) >= r.nextSequence {
		r.nextSequence = int(seq.Int()) + 1
	}
	r.original.observe(kind, payload)
}

func (o *responsesRecoveryText) observe(kind, payload string) {
	if o.invalid {
		return
	}
	index := gjson.Get(payload, "output_index").Int()
	itemID := gjson.Get(payload, "item_id").String()
	switch kind {
	case "response.created", "response.in_progress", "response.queued", "response.metadata", "codex.rate_limits", "keepalive":
	case "response.output_item.added":
		item := gjson.Get(payload, "item")
		content := item.Get("content").Array()
		// CC 转换器会随 item.added 预告一个空的文本 part，正文仍由后续 delta 交付。
		if o.itemAdded || item.Get("type").String() != "message" || item.Get("role").String() != "assistant" || item.Get("id").String() == "" ||
			(len(content) != 0 && (len(content) != 1 || !emptyResponsesRecoveryTextPart(content[0]))) {
			o.invalid = true
			return
		}
		o.itemID, o.index, o.itemAdded = item.Get("id").String(), index, true
	case "response.content_part.added":
		part := gjson.Get(payload, "part")
		if !o.itemAdded || o.partAdded || itemID != o.itemID || index != o.index || gjson.Get(payload, "content_index").Int() != 0 || !emptyResponsesRecoveryTextPart(part) {
			o.invalid = true
			return
		}
		o.partAdded = true
	case "response.output_text.delta":
		delta := gjson.Get(payload, "delta")
		if !o.partAdded || o.partClosed || o.itemClosed || itemID != o.itemID || index != o.index || gjson.Get(payload, "content_index").Int() != 0 || delta.Type != gjson.String || len(delta.String()) > responsesTextRecoveryMaxBytes-o.text.Len() {
			o.invalid = true
			return
		}
		o.text.WriteString(delta.String())
	case "response.output_text.done", "response.content_part.done":
		if !o.partAdded || itemID != o.itemID || index != o.index || gjson.Get(payload, "content_index").Int() != 0 {
			o.invalid = true
			return
		}
		o.partClosed = true
	case "response.output_item.done":
		if !o.partClosed || index != o.index || gjson.Get(payload, "item.id").String() != o.itemID {
			o.invalid = true
			return
		}
		o.itemClosed = true
	case "response.completed", "response.done":
		response := gjson.Get(payload, "response")
		output := response.Get("output").Array()
		if !o.itemClosed || response.Get("status").String() != "completed" || response.Get("error").IsObject() || len(output) != 1 || output[0].Get("id").String() != o.itemID || output[0].Get("type").String() != "message" {
			o.invalid = true
			return
		}
		parts := output[0].Get("content").Array()
		if len(parts) != 1 || parts[0].Get("type").String() != "output_text" || parts[0].Get("text").String() != o.text.String() || len(parts[0].Get("annotations").Array()) != 0 {
			o.invalid = true
			return
		}
		// 只保留用量，不回显恢复请求的 input、instructions、响应 ID 等元数据。
		o.completed = response.Get("usage").Raw
		if o.completed == "" {
			o.completed = "null"
		}
	default:
		if payload != "[DONE]" || o.completed == "" {
			o.invalid = true
		}
	}
}

func emptyResponsesRecoveryTextPart(part gjson.Result) bool {
	return part.Get("type").String() == "output_text" && part.Get("text").String() == "" && len(part.Get("annotations").Array()) == 0
}

// Commit 只能在转发服务也确认上游明确完成后调用；锚点匹配但中途断流仍丢弃整次候选。
func (r *ResponsesTextRecovery) Commit(result *OpenAIForwardResult) bool {
	if result == nil || result.ClientDisconnect || result.OpenAIWSMode || result.ImageCount > 0 {
		return false
	}
	return r.commit()
}

func (r *ResponsesTextRecovery) CommitCompat(result *ForwardResult) bool {
	if result == nil || result.ClientDisconnect || result.ImageCount > 0 {
		return false
	}
	return r.commit()
}

func (r *ResponsesTextRecovery) commit() bool {
	w, o, candidate := r.writer, &r.original, &r.candidate
	w.mu.Lock()
	defer w.mu.Unlock()
	text := candidate.text.String()
	anchor := responsesRecoveryAnchor(o.text.String())
	tail, matched := strings.CutPrefix(text, anchor)
	if candidate.invalid || candidate.completed == "" || !matched || strings.TrimSpace(tail) == "" ||
		strings.Contains(tail, "继续你上面的回答。请逐字重现") || strings.Contains(tail, "不要添加引号、标题、提示或解释") {
		return false
	}
	full := o.text.String() + tail
	part := gin.H{"type": "output_text", "text": full, "annotations": []any{}}
	item := gin.H{"type": "message", "role": "assistant", "status": "completed", "id": o.itemID, "content": []any{part}}
	output := []any{item}
	index, responseID, createdAt := o.index, r.responseID, r.createdAt
	if w.placeholder {
		output = append([]any{w.placeholderItem()}, output...)
		index++
		responseID, createdAt = w.responseID, w.state.started.Unix()
	} else {
		w.sequence = r.nextSequence
	}
	frame := func(kind string, data map[string]any) {
		data["type"] = kind
		w.frame(kind, data)
	}
	frame("response.output_text.delta", gin.H{"output_index": index, "item_id": o.itemID, "content_index": 0, "delta": tail})
	frame("response.output_text.done", gin.H{"output_index": index, "item_id": o.itemID, "content_index": 0, "text": full})
	frame("response.content_part.done", gin.H{"output_index": index, "item_id": o.itemID, "content_index": 0, "part": part})
	frame("response.output_item.done", gin.H{"output_index": index, "item": item})
	frame("response.completed", gin.H{"response": gin.H{"id": responseID, "created_at": createdAt, "model": r.model, "object": "response", "status": "completed", "output": output, "usage": responsesRecoveryClientUsage(candidate.completed)}})
	if w.err == nil {
		w.ResponseWriter.Flush()
	}
	r.active = false
	w.pending = ""
	w.recovery = nil
	return true // 一旦开始交付，写失败也不能再尝试拼接。
}

// 仅发布协议中已知的数字用量字段；候选上游可在 usage 内添加任意私有扩展字段。
func responsesRecoveryClientUsage(raw string) *apicompat.ResponsesUsage {
	var usage *apicompat.ResponsesUsage
	if json.Unmarshal([]byte(raw), &usage) != nil || usage == nil {
		return nil
	}
	usage.ServerSideToolUsageDetails = nil // 纯文本恢复没有可公开的服务端工具明细。
	return usage
}

func NewResponsesTextRecoveryMismatch() *UpstreamFailoverError {
	return &UpstreamFailoverError{StatusCode: http.StatusBadGateway, Stage: GatewayFailureStageRequestCompatibility, ClientMessage: "Upstream response could not be continued"}
}

// ResponsesRecoveryAccountStates 只在兼容流本轮无号可选时批量读持久化的调度状态。
// 查询失败时不放回兼容账号；无仓库的内存测试仍由正常选号器检查。
func (s *GatewayService) ResponsesRecoveryAccountStates(ctx context.Context, ids []int64) map[int64]*Account {
	if s == nil || s.accountRepo == nil {
		return nil
	}
	states := make(map[int64]*Account, len(ids))
	accounts, err := s.accountRepo.GetByIDs(ctx, ids)
	if err == nil {
		for _, account := range accounts {
			if account != nil {
				states[account.ID] = account
			}
		}
	}
	return states
}

// ResponsesRecoveryRoundRetryDelay 只允许真正发给上游后遇到的瞬时失败进入下一轮。
// 轮次只影响请求内排除集，不能解除调度器保存的账号、模型和团队冷却。
func ResponsesRecoveryRoundRetryDelay(err *UpstreamFailoverError) (time.Duration, bool) {
	if !err.ShouldRetryNextAccount() || err.IsCredentialFailure() || err.Stage == GatewayFailureStageRequestCompatibility || err.BoundUpstreamPassthrough {
		return 0, false
	}
	switch err.StatusCode {
	case http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout, 520, 521, 522, 523, 524, 529:
		if containsOpsAccountBalanceEvidence([]string{string(err.ResponseBody), string(err.Reason)}) || (err.StreamFailedFrame != nil && containsOpsAccountBalanceEvidence([]string{string(err.StreamFailedFrame.Payload)})) {
			return 0, false
		}
		delay, _ := parseUpstreamRetryAfterDelay(err.ResponseHeaders, err.ResponseBody)
		if err.StreamFailedFrame != nil {
			if streamDelay, ok := parseUpstreamRetryAfterDelay(nil, err.StreamFailedFrame.Payload); ok && streamDelay > delay {
				delay = streamDelay
			}
		}
		for _, candidate := range []time.Duration{err.UpstreamRetryAfter, err.SameAccountRetryDelay} {
			if candidate > delay {
				delay = candidate
			}
		}
		return delay, true
	default:
		return 0, false
	}
}

// ResponsesRecoveryCooldownUntil 读取已知冷却的下限；不修改状态，最终资格仍由正常调度审核。
func (s *OpenAIGatewayService) ResponsesRecoveryCooldownUntil(account *Account, model string) time.Time {
	if account == nil {
		return time.Time{}
	}
	var until time.Time
	for _, deadline := range []*time.Time{account.RateLimitResetAt, account.OverloadUntil, account.TempUnschedulableUntil, account.modelRateLimitResetAt(model)} {
		if deadline != nil && deadline.After(until) {
			until = *deadline
		}
	}
	if account.Platform == PlatformAnthropic && isAnthropicFableModel(model) {
		if deadline := account.modelRateLimitResetAt(anthropicFableRateLimitKey); deadline != nil && deadline.After(until) {
			until = *deadline
		}
	}
	if s != nil && isOpenAIAccount(account) {
		if deadline := s.getOpenAIAccountModelTransientState().cooldownUntil(account.ID, model); deadline.After(until) {
			until = deadline
		}
		if snapshot := s.peekOpenAIAccountRuntimeBlock(account); snapshot.blocked && snapshot.until.After(until) {
			until = snapshot.until
		}
	}
	return until
}

func ResponsesTextRecoveryActive(c *gin.Context) bool { return responsesTextRecovery(c).Active() }

// WriteResponsesTextRecoveryFailure 只使用原流的标识和序号，不透出续写请求的错误体或标识。
func WriteResponsesTextRecoveryFailure(c *gin.Context, code, message string) bool {
	r := responsesTextRecovery(c)
	if !r.Active() {
		return false
	}
	w := r.writer
	w.mu.Lock()
	defer w.mu.Unlock()
	r.active = false
	w.pending = ""
	w.recovery = nil
	id, createdAt := r.responseID, r.createdAt
	if w.placeholder {
		id, createdAt = w.responseID, w.state.started.Unix()
	} else {
		w.sequence = r.nextSequence
	}
	w.frame("response.failed", gin.H{"type": "response.failed", "response": gin.H{"id": id, "created_at": createdAt, "model": r.model, "object": "response", "status": "failed", "output": []any{}, "error": gin.H{"code": code, "message": message}}})
	if w.err == nil {
		w.ResponseWriter.Flush()
	}
	return true
}

// recoverCompatResponsesTextStreamFailure 只接收已按上游协议判定的瞬态断流，
// 不把内容过滤、请求错误或模型主动停止当账号故障。
func recoverCompatResponsesTextStreamFailure(c *gin.Context, message string) *UpstreamFailoverError {
	r := responsesTextRecovery(c)
	if r == nil || c.Request == nil || c.Request.Context().Err() != nil || !r.start() {
		return nil
	}
	return &UpstreamFailoverError{StatusCode: http.StatusBadGateway, ClientMessage: message}
}

func responsesRecoveryUpstreamContext(ctx context.Context, c *gin.Context) (context.Context, context.CancelFunc) {
	if ResponsesTextRecoveryActive(c) {
		return ctx, func() {}
	}
	return detachUpstreamContext(ctx)
}

func (s *OpenAIGatewayService) recoverResponsesTextStreamFailure(c *gin.Context, account *Account, passthrough bool, resp *http.Response, model string, payload []byte, message string) *UpstreamFailoverError {
	r := responsesTextRecovery(c)
	if r == nil || account == nil || (account.Platform != PlatformOpenAI && account.Platform != PlatformGrok) || c.Request == nil || c.Request.Context().Err() != nil || !r.start() {
		return nil
	}
	err := s.newOpenAIStreamFailoverErrorWithModel(c, account, passthrough, resp.Header.Get("x-request-id"), payload, message, model, resp.Header)
	err.RetryableOnSameAccount = false
	return err
}
