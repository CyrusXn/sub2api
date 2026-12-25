package middleware

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// 此入口不能在路由选择前调用 c.Next。终帧、写入失败、请求取消和超时
// 都回收同一份观察预算；异步清理不访问会被 Gin 复用的上下文或底层 writer。
func (h *crossHistoryStore) observe(c *gin.Context, owner crossHistoryKey, items []crossHistoryItem) {
	w := &crossHistoryWriter{ResponseWriter: c.Writer, store: h, owner: owner, items: items, ctx: c.Request.Context(), request: c}
	w.mu.Lock()
	w.timer = time.AfterFunc(crossHistoryTTL, w.stop)
	w.detach = context.AfterFunc(w.ctx, w.stop)
	w.mu.Unlock()
	c.Writer = w
}

type crossHistoryWriter struct {
	gin.ResponseWriter
	mu      sync.Mutex
	store   *crossHistoryStore
	owner   crossHistoryKey
	items   []crossHistoryItem
	ctx     context.Context
	request *gin.Context
	timer   *time.Timer
	detach  func() bool
	buf     []byte
	mode    string
	// JSON 只在顶层对象闭合时解析一次；SSE 只保留当前帧。
	depth           int
	quoted, escaped bool
	line            int
	streamID        string
	seen            map[int]*crossStreamItem
	seenBytes       int
	unindexed       bool
}

func (w *crossHistoryWriter) stop() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.release()
}

func (w *crossHistoryWriter) release() {
	if w.items != nil {
		w.timer.Stop()
		w.detach()
		w.items, w.buf, w.detach, w.timer, w.ctx = nil, nil, nil, nil, nil
		w.request, w.seen = nil, nil
		<-w.store.active
	}
}

func (w *crossHistoryWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *crossHistoryWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	w.capture(p, n == len(p) && err == nil)
	return n, err
}

func (w *crossHistoryWriter) WriteString(s string) (int, error) {
	n, err := w.ResponseWriter.WriteString(s)
	if len(s) > crossHistoryMaxBytes {
		w.stop()
	} else {
		w.capture([]byte(s), n == len(s) && err == nil)
	}
	return n, err
}

func (w *crossHistoryWriter) capture(p []byte, written bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.items == nil {
		return
	}
	if !written || w.Status() != http.StatusOK || w.ctx.Err() != nil || len(p) > crossHistoryMaxBytes-len(w.buf) {
		w.release()
		return
	}
	if w.mode == "" {
		ct, _, _ := strings.Cut(w.Header().Get("Content-Type"), ";")
		w.mode = strings.ToLower(strings.TrimSpace(ct))
		if w.mode == "" {
			w.mode = "application/json"
		}
	}
	start := len(w.buf)
	w.buf = append(w.buf, p...)
	switch w.mode {
	case "application/json":
		for _, b := range p {
			switch {
			case w.escaped:
				w.escaped = false
			case w.quoted && b == '\\':
				w.escaped = true
			case b == '"':
				w.quoted = !w.quoted
			case !w.quoted && b == '{':
				w.depth++
			case !w.quoted && b == '}':
				w.depth--
				if w.depth == 0 {
					if length := w.Header().Get("Content-Length"); length == "" || length == strconv.Itoa(len(w.buf)) {
						w.complete(w.buf)
					}
					w.release()
					return
				}
			}
		}
	case "text/event-stream":
		frame := 0
		for i := start; i < len(w.buf); i++ {
			if w.buf[i] != '\n' {
				continue
			}
			if len(bytes.TrimSuffix(w.buf[w.line:i], []byte{'\r'})) == 0 {
				if w.terminal(w.buf[frame:w.line]) {
					w.release()
					return
				}
				frame = i + 1
			}
			w.line = i + 1
		}
		if frame != 0 {
			w.line -= frame
			w.buf = w.buf[:copy(w.buf, w.buf[frame:])]
		}
	default:
		w.release()
	}
}

// 严格按 SSE 空行分帧，多条 data 按换行连接；绝不从 delta 或 item.done 猜测输出。
func (w *crossHistoryWriter) terminal(frame []byte) bool {
	var data []byte
	var event string
	for line := range bytes.Lines(frame) {
		line = bytes.TrimSuffix(bytes.TrimSuffix(line, []byte{'\n'}), []byte{'\r'})
		name, value, _ := bytes.Cut(line, []byte{':'})
		value = bytes.TrimPrefix(value, []byte{' '})
		switch string(name) {
		case "event":
			event = string(value)
		case "data":
			data = append(data, value...)
			data = append(data, '\n')
		}
	}
	if len(data) == 0 {
		return event != "" && event != "ping"
	}
	var e crossFields
	if json.Unmarshal(data, &e) != nil {
		return true
	}
	kind := e.text("type")
	if kind == "" || (event != "" && event != kind) || !w.cacheable(e) {
		return true
	}
	if e["response_id"] != nil && !w.matchID(e.text("response_id")) {
		return true
	}
	switch kind {
	case "response.completed", "response.done":
		w.complete(e["response"])
		return true
	case "response.created", "response.in_progress", "response.queued":
		var r crossFields
		return json.Unmarshal(e["response"], &r) != nil || !w.cacheable(r) || !w.matchID(r.text("id")) ||
			(r["status"] != nil && r.text("status") != "in_progress" && r.text("status") != "queued")
	case "response.output_item.added", "response.output_item.done", "response.output_text.delta", "response.output_text.done",
		"response.content_part.added", "response.content_part.done", "response.function_call_arguments.delta", "response.function_call_arguments.done":
		return !w.track(kind, e)
	case "ping":
		return false
	default:
		// 包括失败、取消以及不能安全回放的托管工具事件。
		return true
	}
}

// 事件只作一致性证据，不参与拼接。按索引限量保存已见字段，防止流中
// 已发给客户端的工具调用被终帧遗漏、替换或移动到另一个位置。
type crossStreamItem struct {
	kind, id, callID, name string
	added                  bool
	done                   *crossHistoryItem
	delta                  []byte
	final                  string
}

func (w *crossHistoryWriter) track(kind string, e crossFields) bool {
	var index int
	if raw := e["output_index"]; raw == nil {
		// 兼容省略零值下标的转换器，但多输出时不能猜测顺序。
		w.unindexed = true
	} else if raw.Kind() != '0' || json.Unmarshal(raw, &index) != nil || index < 0 || index >= crossHistoryMaxItems {
		return false
	}
	if v := e["content_index"]; v != nil && string(v) != "0" {
		return false
	}
	if w.seen == nil {
		w.seen = make(map[int]*crossStreamItem)
	}
	s := w.seen[index]
	if s == nil {
		s = &crossStreamItem{}
		w.seen[index] = s
	}
	if s.done != nil {
		return false
	}
	match := func(dst *string, v string) bool {
		if v == "" {
			return true
		}
		if *dst == "" {
			w.seenBytes += len(v)
			*dst = v
		}
		return w.seenBytes <= crossHistoryMaxBytes && *dst == v
	}
	if !match(&s.id, e.text("item_id")) || !match(&s.callID, e.text("call_id")) || !match(&s.name, e.text("name")) {
		return false
	}
	switch kind {
	case "response.output_item.added", "response.output_item.done":
		var f crossFields
		if json.Unmarshal(e["item"], &f) != nil || !match(&s.id, f.text("id")) || !match(&s.kind, f.text("type")) ||
			!match(&s.callID, f.text("call_id")) || !match(&s.name, f.text("name")) {
			return false
		}
		if kind == "response.output_item.added" {
			if s.added || (s.kind != "message" && s.kind != "function_call") {
				return false
			}
			s.added = true
			return match(&s.final, f.text("arguments"))
		}
		item, ok := crossItem(f, true)
		w.seenBytes += len(e["item"])
		s.done = &item
		return ok && w.seenBytes <= crossHistoryMaxBytes
	case "response.content_part.added", "response.content_part.done":
		var part crossFields
		return match(&s.kind, "message") && json.Unmarshal(e["part"], &part) == nil && part.text("type") == "output_text" && match(&s.final, part.text("text"))
	}
	field, typ := "text", "message"
	if strings.HasPrefix(kind, "response.function_call_arguments.") {
		field, typ = "arguments", "function_call"
	}
	if !match(&s.kind, typ) {
		return false
	}
	if strings.HasSuffix(kind, ".done") {
		return e[field].Kind() == '"' && match(&s.final, e.text(field))
	}
	delta := e.text("delta")
	w.seenBytes += len(delta)
	if e["delta"].Kind() != '"' || w.seenBytes > crossHistoryMaxBytes {
		return false
	}
	s.delta = append(s.delta, delta...)
	return true
}

func (w *crossHistoryWriter) checkOutput(output []crossHistoryItem) bool {
	if w.unindexed && len(output) != 1 {
		return false
	}
	ids := make(map[string]bool)
	for _, item := range output {
		if item.wireID != "" {
			if ids[item.wireID] || item.wireID == w.streamID {
				return false
			}
			ids[item.wireID] = true
		}
	}
	for index, s := range w.seen {
		if index >= len(output) {
			return false
		}
		item := output[index]
		if item.Type != s.kind || s.id != "" && item.wireID != s.id || s.callID != "" && item.CallID != s.callID || s.name != "" && item.Name != s.name {
			return false
		}
		item.wireID = ""
		value := item.Content
		if item.Type == "function_call" {
			value = item.Arguments
		}
		if s.done != nil && item != *s.done || len(s.delta) > 0 && string(s.delta) != value || s.final != "" && s.final != value {
			return false
		}
	}
	return true
}

func (w *crossHistoryWriter) matchID(id string) bool {
	if !validCrossResponseID(id) || (w.streamID != "" && id != w.streamID) {
		return false
	}
	w.streamID = id
	return true
}

func (w *crossHistoryWriter) cacheable(f crossFields) bool {
	return f.portable() && (f["store"] == nil || f["store"].Kind() == 't' || w.store.socket && f["store"].Kind() == 'f') &&
		(f["object"] == nil || f.text("object") == "response") &&
		(f["error"] == nil || f["error"].Kind() == 'n') &&
		(f["incomplete_details"] == nil || f["incomplete_details"].Kind() == 'n') &&
		(f["previous_response_id"] == nil || f["previous_response_id"].Kind() == 'n')
}

func (w *crossHistoryWriter) complete(raw []byte) {
	var f crossFields
	if json.Unmarshal(raw, &f) != nil || !w.cacheable(f) || f.text("status") != "completed" || !w.matchID(f.text("id")) {
		return
	}
	if strings.HasPrefix(w.streamID, "msg_") {
		// 只信当前尝试的服务端出站记录，不能凭客户端模型名、请求头或输出项 ID
		// 认定发生过 Messages → Responses 转换。仅在同步写出时读取 Gin。
		actual := service.GetActualOpenAIUpstreamEndpoint(w.request)
		ops := service.GetOpsUpstreamEndpoint(w.request)
		if f.text("object") != "response" || (actual == "" && ops == "") ||
			(actual != "" && actual != "/v1/messages") || (ops != "" && !strings.HasSuffix(ops, "/v1/messages")) {
			return
		}
	}
	output := crossItems(f["output"], true)
	if len(output) == 0 || !w.checkOutput(output) {
		return
	}
	// 先按原始索引核对，再移除协议层确实发出过的首字占位，不能把空格当答案。
	if first := w.seen[0]; output[0].placeholder && first != nil && first.done != nil && first.id != "" {
		output = output[1:]
	}
	if len(output) == 0 || len(w.items)+len(output) > crossHistoryMaxItems {
		return
	}
	for _, item := range output {
		if item.placeholder {
			return
		}
	}
	all := append(w.items, output...)
	if !crossToolsValid(all, true) {
		return
	}
	data, err := json.Marshal(all)
	if err == nil && w.ctx.Err() == nil {
		w.owner.id = w.streamID
		w.store.save(w.owner, data)
	}
}
