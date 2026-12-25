package middleware

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const crossSocketEngine = "sub2api.cross_socket_engine"

type socketKey struct{}
type crossSocket struct {
	history       *crossHistoryStore
	userID, keyID int64
	warmID        string
}

func socketHistory(c *gin.Context) *crossSocket {
	s, _ := c.Request.Context().Value(socketKey{}).(*crossSocket)
	return s
}
func (s *crossSocket) accepts(k *service.APIKey) bool {
	if k.Routing == nil || !k.Routing.CrossModelFallbackEnabled() {
		return false
	}
	if s.keyID == 0 {
		s.userID, s.keyID = k.UserID, k.ID
	}
	return k.UserID == s.userID && k.ID == s.keyID
}

// 仅在当前路由安装了逐轮重新鉴权的桥接入口时接管连接。
func CrossModelSocketEnabled(c *gin.Context) bool {
	v, _ := c.Get(crossSocketEngine)
	_, ok := v.(http.Handler)
	return ok
}

// 连接只持有最近一轮可验证的历史。每轮重新进入固定 POST 路由，不能继承握手分组或上一轮计费上下文。
func ServeCrossModelSocket(c *gin.Context, conn *websocket.Conn, first []byte, idle time.Duration) {
	v, _ := c.Get(crossSocketEngine)
	engine, ok := v.(http.Handler)
	if !ok || !isResponsesWebSocketRoute(c) || c.Request.URL.Path != c.FullPath() {
		_ = conn.Close(websocket.StatusPolicyViolation, "unsupported responses route")
		return
	}
	s := &crossSocket{history: newCrossHistoryStore()}
	s.history.socket = true
	if k, ok := GetAPIKeyFromContext(c); ok && !s.accepts(k) {
		return
	}
	defer func() {
		s.history.mu.Lock()
		defer s.history.mu.Unlock()
		for _, e := range s.history.entries {
			e.timer.Stop()
		}
		clear(s.history.entries)
	}()
	ctx, cancel := context.WithCancel(c.Request.Context())
	defer cancel()
	// 唯一读协程同时处理控制帧和客户端断开。不能提前启动下一次生成。
	frames := make(chan []byte, 1)
	go func() {
		defer cancel()
		for {
			_, frame, err := conn.Read(ctx)
			if err != nil {
				return
			}
			select {
			case frames <- frame:
			case <-ctx.Done():
				return
			}
		}
	}()
	for frame := first; ctx.Err() == nil; {
		if !s.turn(ctx, c.Request, engine, conn, frame) {
			return
		}
		var timeout <-chan time.Time
		if idle > 0 {
			timeout = time.After(idle)
		}
		select {
		case <-ctx.Done():
			return
		case <-timeout:
			_ = conn.Close(websocket.StatusGoingAway, "idle timeout")
			return
		case frame = <-frames:
		}
	}
}

func (s *crossSocket) turn(parent context.Context, base *http.Request, engine http.Handler, conn *websocket.Conn, frame []byte) bool {
	// 与连接共享取消信号，显式隔离之前的请求 ID、鉴权结果及帐号选择。
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), socketKey{}, s))
	defer cancel()
	stop := context.AfterFunc(parent, cancel)
	defer stop()
	w := &socketResponse{ctx: ctx, conn: conn, header: make(http.Header), cancel: cancel}
	var f crossFields
	if json.Unmarshal(frame, &f) != nil || f.text("type") != "response.create" || strings.TrimSpace(f.text("model")) == "" || f["stream_lane"] != nil || f["input_audio_buffer"] != nil || f["input_buffer"] != nil || f["generate"] != nil && f["generate"].Kind() != 'f' && f["generate"].Kind() != 't' {
		return w.fail(400, "invalid_request_error")
	}
	if s.warmID != "" && f.text("previous_response_id") == s.warmID {
		delete(f, "previous_response_id")
		s.warmID = ""
	}
	if f["generate"].Kind() == 'f' {
		// 空预热只协商连接，不将 generate:false 误转成一次收费推理。
		if f["previous_response_id"] != nil || f["input"] != nil && string(bytes.TrimSpace(f["input"])) != "[]" && string(f["input"]) != `""` {
			return w.fail(400, "unsupported_prewarm_input")
		}
		s.warmID = "resp_" + strings.ReplaceAll(uuid.NewString(), "-", "")
		for i, status := range []string{"in_progress", "completed"} {
			event, _ := json.Marshal(map[string]any{"type": []string{"response.created", "response.completed"}[i], "sequence_number": i, "response": map[string]any{"id": s.warmID, "object": "response", "created_at": time.Now().Unix(), "model": f.text("model"), "output": []any{}, "status": status, "store": false}})
			if w.send(event) != nil {
				return false
			}
		}
		return true
	}
	delete(f, "type")
	delete(f, "generate")
	f["stream"] = []byte("true")
	body, err := json.Marshal(f, json.Deterministic(true))
	if err != nil {
		return w.fail(400, "invalid_request_error")
	}
	req := base.Clone(ctx)
	req.Method = http.MethodPost
	req.Body = nil
	req.GetBody = nil
	req.TransferEncoding = nil
	req.Trailer = nil
	req.URL.RawQuery = ""
	req.URL.RawPath = ""
	req.RequestURI = req.URL.Path
	for name := range req.Header {
		switch strings.ToLower(name) {
		case "upgrade", "connection", "content-encoding", "transfer-encoding", "accept-encoding", "openai-beta", "idempotency-key", "x-request-id", "x-client-request-id":
			req.Header.Del(name)
		}
		if strings.HasPrefix(strings.ToLower(name), "sec-websocket-") {
			req.Header.Del(name)
		}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	requestmodel.ResetRequestBody(req, body)
	if parent.Err() != nil {
		return false
	}
	engine.ServeHTTP(w, req)
	if ctx.Err() != nil {
		return false
	}
	if !w.ended {
		if w.status >= 400 {
			return w.fail(w.status, "gateway_request_failed")
		}
		return w.fail(502, "incomplete_stream")
	}
	return true
}

// 只向客户端转交完整事件，不能把 HTTP 错误正文或半截 JSON 当作 WS 消息。
type socketResponse struct {
	ctx       context.Context
	cancel    context.CancelFunc
	conn      *websocket.Conn
	header    http.Header
	status    int
	buf, data []byte
	event     string
	ended     bool
}

func (w *socketResponse) Header() http.Header { return w.header }
func (w *socketResponse) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}
func (w *socketResponse) Flush() {}
func (w *socketResponse) CloseNotify() <-chan bool {
	ch := make(chan bool, 1)
	context.AfterFunc(w.ctx, func() { ch <- true })
	return ch
}
func (w *socketResponse) send(data []byte) error {
	ctx, cancel := context.WithTimeout(w.ctx, 30*time.Second)
	defer cancel()
	err := w.conn.Write(ctx, websocket.MessageText, data)
	if err != nil {
		w.cancel()
	}
	return err
}
func (w *socketResponse) fail(status int, code string) bool {
	_ = w.send([]byte(fmt.Sprintf(`{"type":"error","status":%d,"error":{"type":"%s","code":"%s","message":"Cannot complete this response safely"}}`, status, code, code)))
	return false
}
func (w *socketResponse) Write(p []byte) (int, error) {
	w.WriteHeader(200)
	if w.ended || w.status >= 400 {
		return len(p), nil
	}
	n := len(p)
	for len(p) > 0 {
		line, rest, ok := bytes.Cut(p, []byte{'\n'})
		if len(w.data)+len(w.buf)+len(line) > 8<<20 {
			return 0, errors.New("responses event too large")
		}
		w.buf = append(w.buf, line...)
		if !ok {
			break
		}
		p = rest
		line = bytes.TrimSuffix(w.buf, []byte{'\r'})
		w.buf = w.buf[:0]
		if len(line) > 0 {
			key, value, _ := bytes.Cut(line, []byte{':'})
			value = bytes.TrimPrefix(value, []byte{' '})
			switch string(key) {
			case "event":
				w.event = string(value)
			case "data":
				w.data = append(w.data, value...)
				w.data = append(w.data, '\n')
			}
			continue
		}
		event, data := w.event, bytes.TrimSpace(w.data)
		w.event = ""
		w.data = w.data[:0]
		if len(data) == 0 || bytes.Equal(data, []byte("[DONE]")) {
			continue
		}
		var f crossFields
		if json.Unmarshal(data, &f) != nil || f.text("type") == "" || event != "" && event != f.text("type") {
			return 0, errors.New("invalid responses event")
		}
		if f.text("type") == "ping" {
			continue
		}
		if err := w.send(data); err != nil {
			return 0, err
		}
		switch f.text("type") {
		case "response.completed", "response.failed", "response.done", "response.incomplete", "response.cancelled", "error":
			w.ended = true
			return n, nil
		}
	}
	return n, nil
}
