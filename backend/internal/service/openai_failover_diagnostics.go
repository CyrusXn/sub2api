package service

import (
	"bytes"
	"encoding/json"
	"hash/maphash"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const (
	openAIDiagnosticsKey  = "ops_openai_failover_diagnostics"
	diagnosticMaxBytes    = 64 << 10
	diagnosticMaxAttempts = 8
)

// 只在一次请求/一个 WS 轮次内比较。不要持有外部 body、请求对象或上游错误原文。
type openAIDiagnostics struct {
	mu                  sync.Mutex
	seed                maphash.Seed
	turn                int
	started             time.Time
	request             diagnosticSnapshot
	attempts            []diagnosticAttempt
	count               int
	previous            diagnosticSnapshot
	previousTransport   *diagnosticTransportComparison
	reason              string
	realOutput          bool
	clientOutputWritten bool
	turnStateIsolated   bool
	truncated           bool
}

type diagnosticAttempt struct {
	Sequence            int                       `json:"sequence"`
	AtMS                int64                     `json:"elapsed_ms"`
	AccountID           int64                     `json:"account_id"`
	AccountType         string                    `json:"account_type"`
	Mode                string                    `json:"mode"`
	Transport           string                    `json:"transport"`
	Action              string                    `json:"action"`
	HTTPStatus          int                       `json:"http_status,omitempty"`
	Status              int                       `json:"status,omitempty"`
	Reason              string                    `json:"reason,omitempty"`
	RealOutput          bool                      `json:"real_output"`
	ClientOutputWritten bool                      `json:"client_output_written"`
	TurnStateIsolated   bool                      `json:"turn_state_isolated,omitempty"`
	Error               *diagnosticError          `json:"error,omitempty"`
	Changed             []string                  `json:"changed_paths"`
	HistoryChanged      []int                     `json:"history_changed,omitempty"`
	TransportState      *diagnosticTransportState `json:"transport_state,omitempty"`
	diagnosticSnapshot
}

func openAIDiagnosticState(c *gin.Context) *openAIDiagnostics {
	if c == nil {
		return nil
	}
	v, _ := c.Get(openAIDiagnosticsKey)
	d, _ := v.(*openAIDiagnostics)
	return d
}

// BeginOpenAIDiagnostics 在客户端入站时调用一次；同一轮切号、重试不能重新开始。
func BeginOpenAIDiagnostics(c *gin.Context, body []byte, turn int) {
	if c == nil || len(body) == 0 {
		return
	}
	d := &openAIDiagnostics{seed: maphash.MakeSeed(), turn: turn, started: time.Now(), attempts: make([]diagnosticAttempt, 0, 2)}
	d.request = diagnosticBody(d.seed, body)
	d.previous = d.request
	d.truncated = d.request.Truncated
	c.Set(openAIDiagnosticsKey, d)
}

// 仅记录本次出站是否执行了回合隔离，不采集请求头、会话标识或状态值。
func noteOpenAITurnStateIsolation(c *gin.Context) {
	if d := openAIDiagnosticState(c); d != nil {
		d.mu.Lock()
		d.turnStateIsolated = true
		d.mu.Unlock()
	}
}

// 即使长度相同也可能发生改写。只读 GetBody，分块比对，常规路径不再复制整个请求。
func diagnosticHTTPBody(req *http.Request, candidate []byte) []byte {
	if req.GetBody == nil || req.ContentLength <= 0 || req.ContentLength > diagnosticScanLimit {
		return nil
	}
	r, err := req.GetBody()
	if err != nil || r == nil {
		return nil
	}
	defer r.Close()
	n := int(req.ContentLength)
	var chunk [8192]byte
	for offset := 0; offset < n; {
		part := chunk[:min(len(chunk), n-offset)]
		if _, err := io.ReadFull(r, part); err != nil {
			return nil
		}
		if len(candidate) != n || !bytes.Equal(part, candidate[offset:offset+len(part)]) {
			actual := make([]byte, n)
			copy(actual, candidate[:offset])
			copy(actual[offset:], part)
			if _, err := io.ReadFull(r, actual[offset+len(part):]); err != nil {
				return nil
			}
			candidate = actual
			break
		}
		offset += len(part)
	}
	if n, err := r.Read(chunk[:1]); n != 0 || err != io.EOF {
		return nil
	}
	return candidate
}

func recordOpenAIHTTPRequest(c *gin.Context, account *Account, req *http.Request, body []byte, transport string, passthrough bool) {
	d := openAIDiagnosticState(c)
	if d == nil || req == nil || account == nil {
		return
	}
	body = diagnosticHTTPBody(req, body)
	d.attempt(account, body, transport, passthrough, int(req.ContentLength), req.Header)
}

func recordOpenAIAttempt(c *gin.Context, account *Account, body []byte, transport string, passthrough bool) {
	if d := openAIDiagnosticState(c); d != nil && account != nil {
		d.attempt(account, body, transport, passthrough, len(body), nil)
	}
}

func (d *openAIDiagnostics) attempt(account *Account, body []byte, transport string, passthrough bool, size int, headers http.Header) {
	d.mu.Lock()
	defer d.mu.Unlock()
	snapshot := d.previous
	// 未改写的请求复用已脱敏快照，避免每次重扫长上下文。
	if len(body) == 0 || snapshot.Digest != diagnosticDigest(d.seed, body) {
		snapshot = diagnosticBody(d.seed, body)
		if len(body) == 0 {
			snapshot.Bytes = size
			snapshot.Digest = ""
		}
	}
	action := "initial"
	if n := len(d.attempts); n > 0 {
		action = "switch_account"
		if d.attempts[n-1].AccountID == account.ID {
			action = "same_account_retry"
			if d.attempts[n-1].Transport == "ws_prewarm" {
				action = "after_prewarm"
			}
		}
		if d.attempts[n-1].Reason == "" {
			d.attempts[n-1].Reason = action
		}
	}
	mode := "normalized"
	if passthrough {
		mode = "passthrough"
	}
	d.count++
	a := diagnosticAttempt{Sequence: d.count, AtMS: time.Since(d.started).Milliseconds(), AccountID: account.ID, Mode: mode, Transport: transport, Action: action, diagnosticSnapshot: snapshot}
	a.TurnStateIsolated = d.turnStateIsolated
	d.turnStateIsolated = false
	switch account.Type {
	case AccountTypeAPIKey, AccountTypeOAuth, AccountTypeSetupToken:
		a.AccountType = account.Type
	default:
		a.AccountType = "other"
	}
	a.Changed = diagnosticChanges(d.previous, snapshot)
	a.TransportState = d.compareTransport(headers)
	if d.previous.History != nil && snapshot.History != nil && snapshot.History != d.previous.History {
		before, after := d.previous.History.items, snapshot.History.items
		for i := range max(len(before), len(after)) {
			if i >= len(before) || i >= len(after) || before[i] != after[i] {
				if len(a.HistoryChanged) >= 64 {
					d.truncated = true
					break
				}
				a.HistoryChanged = append(a.HistoryChanged, i)
			}
		}
	}
	if len(a.Changed) > 24 {
		a.Changed = slices.Clone(a.Changed[:24])
		d.truncated = true
	}
	d.previous = snapshot
	a.paths = nil
	if len(d.attempts) == diagnosticMaxAttempts {
		// 保留第一次尝试和最近七次，sequence 表明中间省略的次数。
		d.attempts = slices.Delete(d.attempts, 1, 2)
		d.truncated = true
	}
	d.attempts = append(d.attempts, a)
	d.reason = ""
	d.truncated = d.truncated || snapshot.Truncated
}

func diagnosticChanges(before, after diagnosticSnapshot) []string {
	changed := []string{}
	if before.Digest == "" || after.Digest == "" {
		return changed
	}
	if before.Digest == after.Digest {
		return changed
	}
	for p, v := range before.paths {
		if other, ok := after.paths[p]; !ok || v != other {
			changed = append(changed, p)
		}
	}
	for p := range after.paths {
		if _, ok := before.paths[p]; !ok {
			changed = append(changed, p)
		}
	}
	if len(changed) == 0 {
		return []string{"$"}
	}
	// 顶层续接字段优先，不能被长 input 的子项挤出截断窗口。
	priority := func(path string) int {
		switch path {
		case "previous_response_id", "conversation", "prompt_cache_key", "tools", "input", "model", "instructions":
			return 0
		}
		if !strings.ContainsAny(path, ".[") {
			return 1
		}
		return 2
	}
	slices.SortFunc(changed, func(a, b string) int {
		if diff := priority(a) - priority(b); diff != 0 {
			return diff
		}
		return strings.Compare(a, b)
	})
	return changed
}

func recordOpenAIHTTPResult(c *gin.Context, resp *http.Response, err error) {
	d := openAIDiagnosticState(c)
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.attempts) == 0 {
		return
	}
	a := &d.attempts[len(d.attempts)-1]
	if resp != nil {
		a.HTTPStatus = resp.StatusCode
		a.Status = resp.StatusCode
	}
	if err != nil {
		a.Reason = "transport_error"
		d.reason = a.Reason
	}
}

// SetOpenAIDiagnosticDecision 只接受本地分类，禁止把 err.Error() 或上游消息串入快照。
func SetOpenAIDiagnosticDecision(c *gin.Context, reason string, status int) {
	d := openAIDiagnosticState(c)
	if d == nil {
		return
	}
	switch reason {
	case "not_retryable", "response_committed", "client_disconnected", "no_available_account", "selection_failed", "retry_exhausted", "switch_limit", "first_output_limit", "oauth_429_limit", "unsafe_replay", "forward_error", "same_account_retry", "switch_account", "stream_failed", "invalid_encrypted_content", "rejected_field", "compact_fallback", "connection_reset", "ws_write_failed", "previous_response_owner", "text_recovery_failed", "text_recovery", "account_slot_unavailable", "request_error", "upstream_error", "invalid_prompt":
	default:
		reason = "other"
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.reason = reason
	if n := len(d.attempts); n > 0 {
		a := &d.attempts[n-1]
		// 调度失败不覆盖此前已收到的上游状态。
		if status >= 400 && status <= 599 && (a.Status < 400 || a.Status == status) {
			a.Status = status
		}
		if a.Reason == "" || a.Reason == "stream_failed" || reason == "connection_reset" {
			a.Reason = reason
		}
	}
}

func markOpenAIDiagnosticOutput(c *gin.Context) {
	d := openAIDiagnosticState(c)
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.realOutput = true
	if n := len(d.attempts); n > 0 {
		d.attempts[n-1].RealOutput = true
	}
}

type diagnosticError struct {
	Code  string `json:"code,omitempty"`
	Param string `json:"param,omitempty"`
}

// 只允许已知错误枚举和协议字段路径；不能仅凭看起来像标识符就收录上游任意字符串。
func diagnosticErrorCode(code string) string {
	switch code {
	case "invalid_request_error", "invalid_request", "invalid_prompt", "invalid_value", "invalid_type", "invalid_parameter", "invalid_argument", "invalid_json", "invalid_encrypted_content", "previous_response_not_found", "previous_response_id_not_found", "response_not_found", "item_not_found", "unsupported_parameter", "unsupported_value", "unknown_parameter", "missing_required_parameter", "context_length_exceeded", "context_window_exceeded", "invalid_tool_call", "invalid_tool_output", "tool_call_not_found", "invalid_function_parameters", "model_not_found", "rate_limit_exceeded", "usage_limit_reached", "insufficient_quota", "server_error", "internal_server_error", "service_unavailable", "upstream_error", "bad_gateway", "timeout", "overloaded", "authentication_error", "invalid_api_key", "permission_denied", "content_policy_violation", "400", "401", "403", "404", "408", "409", "422", "429", "500", "502", "503", "504":
		return strings.Clone(code)
	}
	return ""
}

func diagnosticErrorParam(path string) string {
	if len(path) == 0 || len(path) > 128 {
		return ""
	}
	for i, p := range strings.Split(path, ".") {
		name, idx, indexed := strings.Cut(p, "[")
		if indexed {
			if !strings.HasSuffix(idx, "]") || !diagnosticIndex(idx[:len(idx)-1]) {
				return ""
			}
		}
		if !diagnosticField(name) && !(i > 0 && !indexed && diagnosticIndex(name)) {
			return ""
		}
	}
	return strings.Clone(path)
}

func diagnosticIndex(s string) bool {
	if len(s) == 0 || len(s) > 5 {
		return false
	}
	for _, v := range s {
		if v < '0' || v > '9' {
			return false
		}
	}
	return true
}

func recordOpenAIDiagnosticError(c *gin.Context, payload []byte) {
	d := openAIDiagnosticState(c)
	if d == nil || len(payload) > diagnosticScanLimit || !json.Valid(payload) {
		return
	}
	var info diagnosticError
	doc := openAIWSPayloadStringView(payload)
	for _, prefix := range []string{"response.error.", "error.", ""} {
		code, param := gjson.Get(doc, prefix+"code"), gjson.Get(doc, prefix+"param")
		if code.Type == gjson.String || code.Type == gjson.Number {
			info.Code = diagnosticErrorCode(code.String())
		}
		if param.Type == gjson.String {
			info.Param = diagnosticErrorParam(param.String())
		}
		if info.Code != "" || info.Param != "" {
			break
		}
	}
	if info == (diagnosticError{}) {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if n := len(d.attempts); n > 0 {
		d.attempts[n-1].Error = &info
	}
}

// 只在成功写出实际内容后标记，不借助已写字节数推断（可能全是占位或错误事件）。
func markOpenAIDiagnosticWritten(c *gin.Context) {
	d := openAIDiagnosticState(c)
	if d == nil || ResponsesTextRecoveryActive(c) {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if n := len(d.attempts); n > 0 {
		d.clientOutputWritten = true
		d.attempts[n-1].ClientOutputWritten = true
	}
}

func observeOpenAIDiagnosticWrite(c *gin.Context, payload []byte) {
	d := openAIDiagnosticState(c)
	if d == nil {
		return
	}
	d.mu.Lock()
	seen := len(d.attempts) == 0 || d.attempts[len(d.attempts)-1].ClientOutputWritten
	d.mu.Unlock()
	if !seen && openAIStreamDataStartsVisibleOutput(openAIWSPayloadStringView(payload), "") {
		markOpenAIDiagnosticWritten(c)
	}
}

func observeOpenAIDiagnosticJSON(c *gin.Context, body []byte, written bool) {
	if openAIDiagnosticState(c) == nil {
		return
	}
	doc := openAIWSPayloadStringView(body)
	if !written && gjson.Get(doc, "error").IsObject() {
		recordOpenAIDiagnosticError(c, body)
	}
	gjson.Get(doc, "output").ForEach(func(_, item gjson.Result) bool {
		if !openAIStreamItemHasVisibleOutput(item) {
			return true
		}
		if written {
			markOpenAIDiagnosticWritten(c)
		} else {
			markOpenAIDiagnosticOutput(c)
		}
		return false
	})
}

// real_output 只说明观察到上游语义内容，不等于客户端已收妥。失败帧、心跳和本地占位均不算。
func observeOpenAIDiagnosticFrame(c *gin.Context, event string, payload []byte) {
	d := openAIDiagnosticState(c)
	if d == nil {
		return
	}
	if event == "response.failed" || event == "error" {
		recordOpenAIDiagnosticError(c, payload)
		status := openAIStreamUpstreamErrorStatus(payload)
		if status == 0 {
			status = openAIStreamFailureStatus(payload, extractOpenAISSEErrorMessage(payload))
		}
		SetOpenAIDiagnosticDecision(c, "stream_failed", status)
		return
	}
	d.mu.Lock()
	seen := len(d.attempts) == 0 || d.attempts[len(d.attempts)-1].RealOutput
	d.mu.Unlock()
	if !seen && openAIStreamDataStartsVisibleOutput(openAIWSPayloadStringView(payload), event) {
		markOpenAIDiagnosticOutput(c)
	}
}

// OpenAIErrorDiagnostics 仅供 Ops 失败记录。status 是逻辑失败状态，不是 SSE 的 wire 200。
func OpenAIErrorDiagnostics(c *gin.Context, status, turn int) string {
	d := openAIDiagnosticState(c)
	if d == nil || d.turn != turn || status < 400 || status > 599 {
		return ""
	}
	// 不让扩展诊断绕过原有忽略规则，无法逐次对应的混合重试宁可不存快照。
	if raw, ok := c.Get(OpsUpstreamErrorsKey); ok {
		events, _ := raw.([]*OpsUpstreamErrorEvent)
		for _, event := range events {
			if event != nil && event.SkipMonitoring {
				return ""
			}
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	reason := d.reason
	if reason == "" {
		switch {
		case d.count == 0:
			reason = "before_upstream"
		case d.attempts[len(d.attempts)-1].Error != nil && d.attempts[len(d.attempts)-1].Error.Code == "invalid_prompt":
			reason = "invalid_prompt"
		case status == 400:
			reason = "bad_request"
		default:
			reason = "upstream_error"
		}
	}
	attempts := slices.Clone(d.attempts)
	if n := len(attempts); n > 0 && attempts[n-1].Reason == "" {
		attempts[n-1].Reason = reason
	}
	doc := struct {
		Version   int                 `json:"schema_version"`
		Request   diagnosticSnapshot  `json:"request"`
		Attempts  []diagnosticAttempt `json:"attempts"`
		Outcome   map[string]any      `json:"outcome"`
		Truncated bool                `json:"truncated"`
	}{1, d.request, attempts, map[string]any{"turn": turn, "status": status, "stop_reason": reason, "real_output": d.realOutput, "client_output_written": d.clientOutputWritten, "attempt_count": d.count, "elapsed_ms": time.Since(d.started).Milliseconds()}, d.truncated}
	for {
		b, err := json.Marshal(doc)
		if err != nil {
			return ""
		}
		if len(b) <= diagnosticMaxBytes {
			return string(b)
		}
		if len(doc.Attempts) <= 2 {
			return ""
		}
		doc.Attempts = slices.Delete(doc.Attempts, 1, 2)
		doc.Truncated = true
	}
}

func diagnosticDigest(seed maphash.Seed, raw []byte) string {
	return strconv.FormatUint(maphash.Bytes(seed, raw), 16)
}
