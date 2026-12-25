package routes

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/Wei-Shaw/sub2api/internal/pkg/googleapi"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

func runGeminiChat(c *gin.Context, req *apicompat.ChatCompletionsRequest, body []byte, chat gin.HandlerFunc) {
	original, downstream := c.Request, c.Writer
	w := &geminiChatWriter{ResponseWriter: downstream, output: geminiChatOutput{request: req}}
	// Chat 的占位、协议和上游路径判定依赖 URL；不重新进路由，不传递 Google 查询参数。
	// 保留鉴权和入站端点，外层 retry 看到的仍是原始 Gemini 请求。
	r := original.Clone(original.Context())
	r.URL.Path, r.URL.RawPath, r.URL.RawQuery = "/v1/chat/completions", "", ""
	r.RequestURI, r.GetBody = r.URL.Path, nil
	r.Header.Set("Content-Type", "application/json")
	r.Header.Del("Content-Encoding")
	r.Header.Del("X-Goog-Api-Key")
	requestmodel.ResetRequestBody(r, body)
	c.Request, c.Writer = r, w
	defer func() { c.Request, c.Writer = original, downstream }()
	chat(c)
	if middleware.CrossModelRetryPending(c) {
		return
	}
	w.finish()
}

type geminiChatWriter struct {
	gin.ResponseWriter
	output    geminiChatOutput
	buf, data []byte
	event     string
	closed    bool
	writeErr  error
}

// 延迟提交响应头，避免 Chat 的 Content-Length 或错误前的 200 提前写出。
func (w *geminiChatWriter) WriteHeaderNow() {}
func (w *geminiChatWriter) Written() bool {
	return w.ResponseWriter.Written() || len(w.buf)+len(w.data) > 0
}
func (w *geminiChatWriter) Flush() {
	if w.ResponseWriter.Written() {
		w.ResponseWriter.Flush()
	}
}
func (w *geminiChatWriter) WriteString(s string) (int, error) { return w.Write([]byte(s)) }

func (w *geminiChatWriter) Write(p []byte) (int, error) {
	if !w.closed && len(p) > 0 {
		switch {
		case w.output.request.Stream && w.Status() < 400 && !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json"):
			w.stream(p)
		case len(w.buf)+len(p) > geminiChatBufferLimit:
			w.invalid()
		default:
			w.buf = append(w.buf, p...)
		}
	}
	if w.writeErr != nil {
		return 0, w.writeErr
	}
	return len(p), nil
}

func (w *geminiChatWriter) send(payload []byte, sse bool) {
	h := w.Header()
	h.Del("Content-Length")
	h.Del("Content-Encoding")
	if sse {
		h.Set("Content-Type", "text/event-stream")
		payload = append(append([]byte("data: "), payload...), '\n', '\n')
	} else {
		h.Set("Content-Type", "application/json; charset=utf-8")
	}
	n, err := w.ResponseWriter.Write(payload)
	if err == nil && n != len(payload) {
		err = io.ErrShortWrite
	}
	if err != nil {
		w.writeErr, w.closed = err, true
	}
}

func (w *geminiChatWriter) fail(code int, message string) {
	w.closed = true
	if message == "" {
		message = http.StatusText(code)
	}
	payload, _ := json.Marshal(googleapi.ErrorResponse{Error: googleapi.ErrorDetail{Code: code, Message: message, Status: googleapi.HTTPStatusToGoogleStatus(code)}})
	started := w.ResponseWriter.Written()
	if !started {
		w.ResponseWriter.WriteHeader(code)
	}
	w.send(payload, started)
	if started {
		w.Flush()
	}
}

func (w *geminiChatWriter) invalid() { w.fail(http.StatusBadGateway, errGeminiChatResponse.Error()) }

func (w *geminiChatWriter) chatError(raw []byte) bool {
	err := gjson.GetBytes(raw, "error")
	status := w.Status()
	if status < 400 && !err.Exists() && w.event != "error" {
		return false
	}
	if !err.Exists() && w.event == "error" {
		err = gjson.ParseBytes(raw)
	}
	if status < 400 {
		status = int(err.Get("code").Int())
		if status < 400 || status > 599 {
			switch err.Get("type").String() {
			case "invalid_request_error":
				status = 400
			case "authentication_error":
				status = 401
			case "permission_error":
				status = 403
			case "rate_limit_error":
				status = 429
			default:
				status = 502
			}
		}
	}
	// 不透传原始上游错误体；仅保留交给外层 clientErrors 脱敏的消息。
	message := err.Get("message")
	if message.Type != gjson.String {
		message = gjson.Result{}
	}
	w.fail(status, message.String())
	return true
}

// Write 不保证按行或按事件调用。只缓存当前 SSE 事件与未完成的函数参数。
func (w *geminiChatWriter) stream(p []byte) {
	for len(p) > 0 && !w.closed {
		part, rest, newline := bytes.Cut(p, []byte{'\n'})
		if len(w.buf)+len(w.data)+len(part) > geminiChatBufferLimit {
			w.invalid()
			return
		}
		w.buf = append(w.buf, part...)
		if !newline {
			return
		}
		line := bytes.TrimSuffix(w.buf, []byte{'\r'})
		w.buf, p = w.buf[:0], rest
		if len(line) == 0 {
			w.frame()
			w.data, w.event = w.data[:0], ""
			continue
		}
		field, value, _ := bytes.Cut(line, []byte{':'})
		value = bytes.TrimPrefix(value, []byte{' '})
		switch string(field) {
		case "data":
			w.data = append(w.data, value...)
			w.data = append(w.data, '\n')
		case "event":
			w.event = string(value)
		case "":
			// 保活不携带上游原文，也不伪装成可见文本。
			w.Header().Del("Content-Length")
			w.Header().Set("Content-Type", "text/event-stream")
			_, w.writeErr = w.ResponseWriter.WriteString(": ping\n\n")
			w.closed = w.writeErr != nil
		case "id", "retry":
		default:
			w.invalid()
		}
	}
}

func (w *geminiChatWriter) frame() {
	raw := bytes.TrimSpace(w.data)
	if w.chatError(raw) {
		return
	}
	if bytes.Equal(raw, []byte("[DONE]")) {
		w.endStream()
		return
	}
	if len(raw) == 0 || gjson.GetBytes(raw, "type").String() == "ping" {
		return
	}
	parts, err := w.output.accept(raw)
	if err != nil {
		w.invalid()
		return
	}
	if len(parts) > 0 {
		payload, err := w.output.response(parts, false)
		if err != nil {
			w.invalid()
			return
		}
		w.send(payload, true)
	}
}

// finish_reason 后还有独立 usage 块，等 [DONE] 或完整事件边界的 EOF 再发唯一终帧。
func (w *geminiChatWriter) endStream() {
	payload, err := w.output.response(nil, true)
	if err != nil {
		w.invalid()
		return
	}
	w.closed = true
	w.send(payload, true)
	w.Flush()
}

func (w *geminiChatWriter) finish() {
	if w.closed {
		return
	}
	if w.Status() >= 400 || !w.output.request.Stream || strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		if w.chatError(w.buf) {
			return
		}
		parts, err := w.output.accept(w.buf)
		if err != nil || w.output.request.Stream {
			w.invalid()
			return
		}
		payload, err := w.output.response(parts, true)
		if err != nil {
			w.invalid()
			return
		}
		w.send(payload, false)
		return
	}
	// 待重试的请求已由 runGeminiChat 提前返回，其余空响应也必须报错。
	if len(w.buf)+len(w.data) > 0 || w.event != "" {
		w.invalid()
		return
	}
	w.endStream()
}
