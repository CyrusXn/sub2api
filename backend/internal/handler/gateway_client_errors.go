package handler

import (
	"bytes"
	"io"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// GatewayClientErrorMiddleware 放在运维采集外层，只改客户端收到的副本。
func GatewayClientErrorMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		original := c.Writer
		w := &gatewayClientErrorWriter{ResponseWriter: original, c: c}
		c.Writer = w
		defer func() { c.Writer = original }()
		c.Next()
		if len(w.pending) > 0 {
			// EOF 不补造事件分隔符，但保留原先会写出的尾部字节。
			_ = w.writeBody(w.sanitizeSSEFrame(w.pending))
		}
	}
}

const gatewayErrorPendingFrameLimit = 256 << 10

type gatewayClientErrorWriter struct {
	gin.ResponseWriter
	c           *gin.Context
	pending     []byte
	lineHasData bool
	followCR    bool
	largeFrame  bool
}

func (w *gatewayClientErrorWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *gatewayClientErrorWriter) WriteString(s string) (int, error) {
	if w.Status() < 400 && !w.isSSE() {
		return w.ResponseWriter.WriteString(s)
	}
	return w.Write([]byte(s))
}

func (w *gatewayClientErrorWriter) isSSE() bool {
	return strings.HasPrefix(w.Header().Get("Content-Type"), "text/event-stream")
}

func (w *gatewayClientErrorWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return w.ResponseWriter.Write(p)
	}
	if w.Header().Get("Content-Encoding") != "" && w.Header().Get("Content-Encoding") != "identity" {
		return w.ResponseWriter.Write(p)
	}
	if w.isSSE() {
		if !w.Written() {
			w.Header().Del("Content-Length") // 后续错误帧长度可能变化。
		}
		return w.writeSSE(p)
	}
	if w.Status() < 400 {
		return w.ResponseWriter.Write(p)
	}
	body := service.SanitizeGatewayErrorJSON(p, true, w.models()...)
	if strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") && !gjson.ValidBytes(p) {
		if clean := service.SanitizeGatewayErrorMessage(string(p), w.models()...); clean != string(p) {
			body = []byte(clean)
		}
	}
	if !bytes.Equal(body, p) && !w.Written() {
		w.Header().Del("Content-Length")
	}
	if err := w.writeBody(body); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (w *gatewayClientErrorWriter) writeBody(p []byte) error {
	n, err := w.ResponseWriter.Write(p)
	if err == nil && n != len(p) {
		return io.ErrShortWrite
	}
	return err
}

func (w *gatewayClientErrorWriter) models() []string {
	c := w.c
	models := []string{c.GetString(opsModelKey), c.GetString(service.OpsUpstreamModelKey)}
	if c.Request != nil {
		if public, ok := service.RequestedPublicModelFromContext(c.Request.Context()); ok {
			models = append(models, public)
		}
		if mapped, ok := service.ResolvedUpstreamModelFromContext(c.Request.Context()); ok {
			models = append(models, mapped)
		}
		if models[0] == "" {
			models = append(models, c.Query("model"), c.Param("model"))
			if model, _, ok := strings.Cut(strings.Trim(c.Param("modelAction"), "/"), ":"); ok {
				models = append(models, model)
			}
			if body, ok := c.Request.Body.(*httputil.PrereadBody); ok {
				models = append(models, requestmodel.FromBodyCandidates(c.FullPath(), c.GetHeader("Content-Type"), body.Bytes())...)
			}
		}
	}
	return models
}

func (w *gatewayClientErrorWriter) writeSSE(p []byte) (int, error) {
	consumed := 0
	// 完整且不含错误标记的常规 chunk 直接透传，不缓存正常 token。
	if len(w.pending) == 0 && !w.largeFrame && !w.followCR && !w.lineHasData &&
		endsAtOpsSSEFrameBoundary(p) && p[len(p)-1] == '\n' && !mayContainGatewaySSEError(p) {
		return w.ResponseWriter.Write(p)
	}
	for len(p) > 0 {
		if w.followCR {
			w.followCR = false
			if p[0] == '\n' && len(w.pending) == 0 && !w.largeFrame && !w.lineHasData {
				// 上一次的空行以 CR 结束，此 LF 只是该空行分隔符的一部分。
				if err := w.writeBody(p[:1]); err != nil {
					return consumed, err
				}
				p, consumed = p[1:], consumed+1
				continue
			}
			if p[0] == '\n' {
				// CRLF 横跨两次 Write，不能把 LF 当作额外的空行。
				if w.largeFrame {
					if err := w.writeBody(p[:1]); err != nil {
						return consumed, err
					}
				} else {
					w.pending = append(w.pending, '\n')
				}
				p, consumed = p[1:], consumed+1
				continue
			}
		}
		end, complete := w.nextFramePart(p)
		part := p[:end]
		switch {
		case w.largeFrame || !complete && len(w.pending)+len(part) > gatewayErrorPendingFrameLimit:
			// 大型分片可能是图像输出，不能无限缓存或删掉正常数据。
			if len(w.pending) > 0 {
				if err := w.writeBody(w.pending); err != nil {
					return consumed, err
				}
				w.pending = nil
			}
			if err := w.writeBody(part); err != nil {
				return consumed, err
			}
			w.largeFrame = !complete
		case !complete:
			w.pending = append(w.pending, part...)
		case complete:
			frame := part
			if len(w.pending) > 0 {
				frame = append(w.pending, part...)
				w.pending = nil
			}
			if err := w.writeBody(w.sanitizeSSEFrame(frame)); err != nil {
				return consumed, err
			}
		}
		p, consumed = p[end:], consumed+end
	}
	return consumed, nil
}

func (w *gatewayClientErrorWriter) nextFramePart(p []byte) (int, bool) {
	for start := 0; start < len(p); {
		onset := bytes.IndexAny(p[start:], "\r\n")
		if onset == -1 {
			w.lineHasData = true
			return len(p), false
		}
		i := start + onset
		end := i + 1
		if p[i] == '\r' {
			if end < len(p) && p[end] == '\n' {
				end++
			} else if end == len(p) {
				w.followCR = true
			}
		}
		complete := !w.lineHasData && i == start
		w.lineHasData = false
		if complete {
			return end, true
		}
		start = end
	}
	return len(p), false
}

func mayContainGatewaySSEError(p []byte) bool {
	return bytes.Contains(p, []byte("error")) || bytes.Contains(p, []byte("response.failed"))
}

func (w *gatewayClientErrorWriter) sanitizeSSEFrame(frame []byte) []byte {
	if !mayContainGatewaySSEError(frame) {
		return frame
	}
	eventType, payload := parseOpsSSEFrameEnvelope(frame)
	force := bytes.Equal(eventType, []byte("error")) || bytes.Equal(eventType, []byte("response.failed"))
	if !force && !gjson.GetBytes(payload, "error").Exists() && !gjson.GetBytes(payload, "response.error").Exists() && !isOpsTerminalSSEFrame(frame) {
		return frame
	}
	clean := service.SanitizeGatewayErrorJSON(payload, force, w.models()...)
	if bytes.Equal(clean, payload) && force && len(payload) > 0 && !gjson.ValidBytes(payload) {
		clean = []byte(service.SanitizeGatewayErrorMessage(string(payload), w.models()...))
	}
	if bytes.Equal(clean, payload) {
		return frame
	}
	// 只替换 data 行；保留 event、id、retry、注释与帧边界。
	var out bytes.Buffer
	wroteData := false
	for len(frame) > 0 {
		lineEnd := bytes.IndexAny(frame, "\r\n")
		if lineEnd == -1 {
			lineEnd = len(frame)
		}
		end := lineEnd
		if end < len(frame) {
			end++
			if frame[lineEnd] == '\r' && end < len(frame) && frame[end] == '\n' {
				end++
			}
		}
		key, _, _ := bytes.Cut(frame[:lineEnd], []byte(":"))
		if bytes.Equal(bytes.TrimSpace(key), []byte("data")) {
			if !wroteData {
				for _, line := range bytes.Split(clean, []byte("\n")) {
					out.WriteString("data: ")
					out.Write(line)
					out.Write(frame[lineEnd:end])
				}
				wroteData = true
			}
		} else {
			out.Write(frame[:end])
		}
		frame = frame[end:]
	}
	return out.Bytes()
}
