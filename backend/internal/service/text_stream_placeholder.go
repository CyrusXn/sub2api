package service

import (
	"context"
	"encoding/json"
	"io"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
)

// 普通 SSE 心跳保持原周期；每个文本请求单独抽取一次占位延迟。
const TextStreamPlaceholderDelay = 3 * time.Second
const TextStreamPlaceholderMaxDelay = 8 * time.Second

const textStreamTimingKey = "text_stream_timing"
const textStreamTimingDisabledKey = "text_stream_timing_disabled"
const textStreamRequestStartedKey = "text_stream_request_started"
const textStreamRequestModelKey = "text_stream_request_model"
const textStreamPlaceholderEnabledKey = "text_stream_placeholder_enabled"

type inheritedTextStreamPlaceholderKey struct{}

type textStreamTiming struct {
	mu                 sync.Mutex
	started            time.Time
	generationStarted  time.Time
	placeholderDelay   time.Duration
	placeholderFrame   string
	chatPlaceholderID  string
	placeholderEnabled bool
	placeholder        bool
	realOutput         bool
	firstPacketMs      *int
	bytes              int
	protocolWriter     bool
	responseID, itemID string
	sequence           int
	inherited          bool
}

// SetTextStreamRequestStart 只保存计时元数据；通过鉴权并进入生成时才启用占位。
func SetTextStreamRequestStart(c *gin.Context, started time.Time, model string) {
	setTextStreamRequestStart(c, started, model, true)
}

// SetTextStreamSemanticTrackingStart 启用真实语义输出追踪，但不发送协议外占位帧。
func SetTextStreamSemanticTrackingStart(c *gin.Context, started time.Time, model string) {
	setTextStreamRequestStart(c, started, model, false)
}

func setTextStreamRequestStart(c *gin.Context, started time.Time, model string, placeholderEnabled bool) {
	if c == nil {
		return
	}
	c.Set(textStreamRequestStartedKey, started)
	c.Set(textStreamRequestModelKey, model)
	c.Set(textStreamPlaceholderEnabledKey, placeholderEnabled)
}

func textStreamTimingFromContext(c *gin.Context) *textStreamTiming {
	if c == nil {
		return nil
	}
	value, _ := c.Get(textStreamTimingKey)
	state, _ := value.(*textStreamTiming)
	return state
}

// 只继承已经发往客户端的生命周期，不能带入失败账号的待发事件、用量或恢复状态。
type streamContinuation struct {
	started                    time.Time
	packet                     int
	responseID, itemID, chatID string
	sequence                   int
}

func WithTextStreamContinuation(ctx context.Context, c *gin.Context) context.Context {
	state := textStreamTimingFromContext(c)
	if state == nil {
		return ctx
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.firstPacketMs == nil || !state.placeholder || state.realOutput {
		return ctx
	}
	return context.WithValue(ctx, inheritedTextStreamPlaceholderKey{}, streamContinuation{started: state.started, packet: *state.firstPacketMs, responseID: state.responseID, itemID: state.itemID, chatID: state.chatPlaceholderID, sequence: state.sequence})
}

func ensureTextStreamTiming(c *gin.Context, started time.Time) *textStreamTiming {
	if c == nil {
		return nil
	}
	if disabled, _ := c.Get(textStreamTimingDisabledKey); disabled == true {
		return nil
	}
	if state := textStreamTimingFromContext(c); state != nil {
		return state
	}
	var prior streamContinuation
	var inheritedPlaceholder bool
	if c.Request != nil {
		prior, inheritedPlaceholder = c.Request.Context().Value(inheritedTextStreamPlaceholderKey{}).(streamContinuation)
	}
	state := &textStreamTiming{started: started, generationStarted: started, placeholderDelay: time.Duration(rand.Int64N(int64(TextStreamPlaceholderMaxDelay) + 1)), placeholderFrame: ": \n\n", placeholderEnabled: !inheritedPlaceholder}
	if !inheritedPlaceholder {
		if value, ok := c.Get(textStreamPlaceholderEnabledKey); ok {
			if enabled, valid := value.(bool); valid {
				state.placeholderEnabled = enabled
			}
		}
	}
	if value, ok := c.Get(textStreamRequestStartedKey); ok {
		if requestStarted, valid := value.(time.Time); valid && !requestStarted.IsZero() {
			state.started = requestStarted
		}
	}
	if c.Request != nil && strings.HasSuffix(c.Request.URL.Path, "/chat/completions") {
		model := c.GetString(textStreamRequestModelKey)
		// 使用请求级标识，避免把占位绑定到随后可能被排除的上游账号。
		state.chatPlaceholderID = "chatcmpl-placeholder-" + uuid.NewString()
		payload, _ := json.Marshal(map[string]any{
			"id": state.chatPlaceholderID, "object": "chat.completion.chunk",
			"created": state.started.Unix(), "model": model,
			"choices": []any{map[string]any{"index": 0, "delta": map[string]string{"content": " "}, "finish_reason": nil}},
		})
		state.placeholderFrame = "data: " + string(payload) + "\n\n"
	}
	if c.Request != nil && strings.Contains(c.Request.URL.Path, "/v1beta/models/") {
		state.placeholderFrame = "data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\" \"}]}}]}\n\n"
	}
	if inheritedPlaceholder {
		state.inherited, state.placeholder = true, true
		state.started, state.firstPacketMs = prior.started, &prior.packet
		state.responseID, state.itemID, state.chatPlaceholderID, state.sequence = prior.responseID, prior.itemID, prior.chatID, prior.sequence
	}
	c.Set(textStreamTimingKey, state)
	installTextStreamProtocolWriter(c, state)
	return state
}

func textStreamRequestEligible(endpoint, model string, body []byte) bool {
	// Codex 会在普通 Responses 文本请求内被动声明 image_gen；只有真正的生图请求应跳过占位。
	if IsExplicitImageGenerationIntent(endpoint, model, body) || gjson.GetBytes(body, "audio").Exists() {
		return false
	}
	for _, modality := range gjson.GetBytes(body, "modalities").Array() {
		if modality.String() != "text" {
			return false
		}
	}
	return !strings.Contains(strings.ToLower(model), "audio")
}

// IsTextStreamPlaceholderEligible 判断请求是否适用文本流首字计时占位。
func IsTextStreamPlaceholderEligible(endpoint, model string, body []byte) bool {
	return textStreamRequestEligible(endpoint, model, body)
}

func ensureTextStreamTimingForRequest(c *gin.Context, started time.Time) *textStreamTiming {
	if c == nil {
		return nil
	}
	if _, ok := c.Get(textStreamRequestStartedKey); !ok {
		return nil
	}
	return ensureTextStreamTiming(c, started)
}

// TextStreamAwaitingOutput 只用于已通过文本流鉴权的请求，不把占位算作正文交付。
func TextStreamAwaitingOutput(c *gin.Context) bool {
	return textStreamTimingFromContext(c) != nil && !textStreamHasRealOutput(c)
}

func newTextStreamReadFailoverError(err error) *UpstreamFailoverError {
	message := "upstream stream disconnected"
	if err != nil {
		message += ": " + sanitizeStreamError(err)
	}
	body, _ := json.Marshal(map[string]any{
		"type":  "error",
		"error": map[string]string{"type": "upstream_disconnected", "message": message},
	})
	return &UpstreamFailoverError{
		StatusCode:             http.StatusBadGateway,
		ResponseBody:           body,
		RetryableOnSameAccount: true,
	}
}

func (s *textStreamTiming) reservePlaceholder() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.placeholder || s.realOutput {
		return false
	}
	s.placeholder = true
	return true
}

func (s *textStreamTiming) recordPacket() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.firstPacketMs == nil {
		ms := int(time.Since(s.started).Milliseconds())
		s.firstPacketMs = &ms
	}
}

// TextStreamFirstPacketMs 返回实际交付耗时的副本，不泄露可变请求状态给异步入账。
func TextStreamFirstPacketMs(c *gin.Context) *int {
	state := textStreamTimingFromContext(c)
	if state == nil {
		return nil
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.firstPacketMs == nil {
		return nil
	}
	ms := *state.firstPacketMs
	return &ms
}

func markTextStreamRealOutput(c *gin.Context) {
	if state := textStreamTimingFromContext(c); state != nil {
		state.mu.Lock()
		state.realOutput = true
		state.mu.Unlock()
	}
}

func textStreamHasRealOutput(c *gin.Context) bool {
	state := textStreamTimingFromContext(c)
	if state == nil {
		return false
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	return state.realOutput
}

func textStreamPlaceholderTimer(c *gin.Context) (*time.Timer, <-chan time.Time) {
	state := textStreamTimingFromContext(c)
	if state == nil || !state.placeholderEnabled {
		return nil, nil
	}
	remaining := time.Until(state.generationStarted.Add(state.placeholderDelay))
	if remaining <= 0 {
		remaining = time.Nanosecond
	}
	timer := time.NewTimer(remaining)
	return timer, timer.C
}

// 沿用已有等待配置，纯空白和心跳不能重新开始真实输出的等待预算。
func (s *OpenAIGatewayService) textStreamFirstOutputTimeout(reasoningEffort string) time.Duration {
	if timeout := s.openAIFirstOutputTimeout(reasoningEffort); timeout > 0 {
		return timeout
	}
	if s != nil && s.cfg != nil && s.cfg.Gateway.StreamDataIntervalTimeout > 0 {
		return time.Duration(s.cfg.Gateway.StreamDataIntervalTimeout) * time.Second
	}
	return 0
}

// 阻塞读取路径只在定时器里关闭本次上游 body，不并发操作 Gin 或下游 writer。
func startTextStreamReadDeadline(c *gin.Context, body io.Closer, started time.Time, timeout time.Duration) (func() bool, func()) {
	state := textStreamTimingFromContext(c)
	var expired atomic.Bool
	if state == nil || timeout <= 0 {
		return expired.Load, func() {}
	}
	timer := time.AfterFunc(time.Until(started.Add(timeout)), func() {
		state.mu.Lock()
		real := state.realOutput
		if !real {
			expired.Store(true)
		}
		state.mu.Unlock()
		if !real {
			_ = body.Close()
		}
	})
	return expired.Load, func() { timer.Stop() }
}

func recordTextStreamPacket(c *gin.Context) {
	if state := textStreamTimingFromContext(c); state != nil {
		if !state.protocolWriter {
			state.recordPacket()
		}
	}
}

func stampTextStreamTiming(c *gin.Context, result *OpenAIForwardResult) {
	if result == nil || !result.Stream || result.OpenAIWSMode {
		return
	}
	result.FirstPacketMs = TextStreamFirstPacketMs(c)
}

func writeTextStreamPlaceholder(c *gin.Context, w gin.ResponseWriter) bool {
	state := textStreamTimingFromContext(c)
	if state == nil {
		return false
	}
	return writeTextStreamPlaceholderFrame(c, w, state.placeholderFrame)
}

// 等待响应头阶段复用现有串行移交写入权的保活器，避免并发写 Gin。
func withTextStreamHeaderKeepalive(c *gin.Context, send func() (*http.Response, error)) (*http.Response, error) {
	pending := false
	if state := textStreamTimingFromContext(c); state != nil {
		state.mu.Lock()
		pending = state.placeholderEnabled && !state.placeholder && !state.realOutput
		state.mu.Unlock()
	}
	// 恢复期间原连接已经发送正文；等待上游响应头仍需用 SSE 注释保活。
	if pending || ResponsesTextRecoveryActive(c) {
		stop := startOpenAISSEKeepalive(c, TextStreamPlaceholderDelay)
		defer stop()
	}
	return send()
}

func withAntigravityTextStreamHeaderKeepalive(c *gin.Context) func() {
	state := textStreamTimingFromContext(c)
	if state == nil {
		return func() {}
	}
	state.mu.Lock()
	pending := state.placeholderEnabled && !state.placeholder && !state.realOutput
	state.mu.Unlock()
	if !pending {
		return func() {}
	}
	return startOpenAISSEKeepalive(c, TextStreamPlaceholderDelay)
}

func writeTextStreamPlaceholderFrame(c *gin.Context, w gin.ResponseWriter, frame string) bool {
	state := textStreamTimingFromContext(c)
	if state == nil || !state.reservePlaceholder() {
		return false
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	n, err := w.WriteString(frame)
	if !state.protocolWriter {
		state.mu.Lock()
		state.bytes += n
		state.mu.Unlock()
	}
	if err != nil {
		return false
	}
	w.Flush()
	if n != len(frame) {
		return false
	}
	if !state.protocolWriter {
		state.recordPacket()
	}
	return true
}

// 只去重正文开始前的纯文本空白；结构事件、工具参数与正文缩进不参与此规则。
func forwardTextStreamWhitespace(c *gin.Context, payload, eventType string) bool {
	state := textStreamTimingFromContext(c)
	if state == nil {
		return false
	}
	state.mu.Lock()
	real := state.realOutput
	state.mu.Unlock()
	if real {
		return false
	}
	var text gjson.Result
	switch eventType {
	case "response.output_text.delta", "response.reasoning_summary_text.delta", "response.reasoning_text.delta":
		text = gjson.Get(payload, "delta")
	default:
		return false
	}
	if text.Type != gjson.String || text.String() == "" || strings.TrimSpace(text.String()) != "" {
		return false
	}
	// 占位不能携带某次尝试的 response/item ID，否则随后切号会混合两套生命周期。
	writeTextStreamPlaceholder(c, c.Writer)
	return true
}

func textStreamTerminalHasOutput(payload string) bool {
	for _, item := range gjson.Get(payload, "response.output").Array() {
		frame := `{"item":` + item.Raw + `}`
		if openAIStreamAddedEventStartsClientOutput([]byte(frame), "response.output_item.done") {
			return true
		}
	}
	return false
}

func textStreamPlaceholderBytes(c *gin.Context) int {
	if state := textStreamTimingFromContext(c); state != nil {
		state.mu.Lock()
		defer state.mu.Unlock()
		return state.bytes
	}
	return 0
}

func textStreamPlaceholderCommitted(c *gin.Context) bool {
	if state := textStreamTimingFromContext(c); state != nil {
		state.mu.Lock()
		defer state.mu.Unlock()
		return state.firstPacketMs != nil && state.placeholder
	}
	return false
}

// TextStreamPlaceholderOnly 允许网关判断“仅交付了占位、尚未交付真实正文”。
// 这类请求可以在明确的上游 429/5xx 后安全切换一次；工具调用、正文和拒绝
// 事件都会把 realOutput 置为 true，从而禁止重放。
func TextStreamPlaceholderOnly(c *gin.Context) bool {
	if state := textStreamTimingFromContext(c); state != nil {
		state.mu.Lock()
		only := state.firstPacketMs != nil && state.placeholder && !state.realOutput && (state.bytes > 0 || state.inherited)
		state.mu.Unlock()
		return only && !IsResponseCommitted(c) && OpenAICompactKeepaliveAdjustedWrittenSize(c) < 0
	}
	return false
}

// CC 的 role、finish 和 usage 都不是有效正文；工具交付则必须禁止重放。
func chatStreamPayloadOutput(payload string) (real, whitespace bool) {
	for _, choice := range gjson.Get(payload, "choices").Array() {
		for _, field := range []string{"delta", "message"} {
			part := choice.Get(field)
			if len(part.Get("tool_calls").Array()) > 0 || part.Get("function_call").Exists() {
				real = true
			}
			for _, key := range []string{"content", "reasoning_content", "reasoning", "refusal"} {
				value := part.Get(key)
				if value.Type == gjson.String && value.String() != "" {
					if strings.TrimSpace(value.String()) != "" {
						real = true
					} else {
						whitespace = true
					}
				}
			}
		}
	}
	return real, whitespace && !real
}

// EndFailedTextStream 在跨组重试未能开始新的流时，沿用已发出的响应身份结束原流。
func EndFailedTextStream(c *gin.Context, w gin.ResponseWriter) {
	state := textStreamTimingFromContext(c)
	if state == nil {
		return
	}
	state.mu.Lock()
	id, seq := state.responseID, state.sequence
	state.mu.Unlock()
	problem := map[string]any{"type": "server_error", "code": "server_error", "message": "No available fallback"}
	var event string
	var payload any
	switch path := c.Request.URL.Path; {
	case strings.HasSuffix(path, "/responses"):
		event = "response.failed"
		payload = map[string]any{"type": event, "sequence_number": seq, "response": map[string]any{"id": id, "object": "response", "status": "failed", "error": problem}}
	case strings.HasSuffix(path, "/messages"):
		event = "error"
		payload = map[string]any{"type": event, "error": problem}
	case strings.HasPrefix(path, "/v1beta/"):
		payload = map[string]any{"error": map[string]any{"code": 503, "status": "UNAVAILABLE", "message": "No available fallback"}}
	default:
		payload = map[string]any{"error": problem}
	}
	data, _ := json.Marshal(payload)
	frame := "data: " + string(data) + "\n\n"
	if event != "" {
		frame = "event: " + event + "\n" + frame
	}
	_, _ = w.WriteString(frame)
	w.Flush()
}
