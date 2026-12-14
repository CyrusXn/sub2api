package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// SetGateway 在服务启动时挂载同一套公开网关路由，保留鉴权、调度和计费。
func (h *ModelQualityHandler) SetGateway(gateway http.Handler) { h.gateway = gateway }

func (h *ModelQualityHandler) backgroundGeneration(run service.ModelQualityRun, key, clientIP string) func(context.Context, string, func(string) error) error {
	gateway := h.gateway
	return func(ctx context.Context, requestID string, onText func(string) error) error {
		gemini := strings.HasPrefix(strings.ToLower(run.Model), "gemini-")
		path := "/v1/chat/completions"
		var payload any = map[string]any{"model": run.Model, "messages": []map[string]string{{"role": "user", "content": run.Prompt}}, "stream": true}
		if gemini {
			// 模型必须是一个路径段，内部请求不能指向其它路由。
			if strings.ContainsAny(run.Model, "/\\:%") {
				return service.ModelQualityFailure("Gemini 模型名称不受支持")
			}
			path = "/v1beta/models/" + url.PathEscape(run.Model) + ":streamGenerateContent?alt=sse"
			payload = map[string]any{"contents": []any{map[string]any{"role": "user", "parts": []map[string]string{{"text": run.Prompt}}}}}
		}
		body, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		ctx = context.WithValue(ctx, ctxkey.ClientRequestID, requestID)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, path, bytes.NewReader(body))
		if err != nil {
			return err
		}
		// 用已经过可信代理策略解析的 IP 作为内部请求源；不转发浏览器提供的头。
		if net.ParseIP(clientIP) != nil {
			req.RemoteAddr = net.JoinHostPort(clientIP, "0")
		}
		if gemini {
			req.Header.Set("x-goog-api-key", key)
		} else {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")

		reader, writer := io.Pipe()
		defer writer.Close()
		result := make(chan error, 1)
		response := &modelQualityStreamWriter{header: make(http.Header), body: writer, gemini: gemini, format: make(chan string, 1)}
		go func() {
			defer reader.Close()
			var err error
			switch <-response.format {
			case "sse":
				err = service.ReadModelQualityOutputStream(ctx, reader, gemini, onText)
			case "json":
				err = service.ReadModelQualityGeminiJSON(reader, onText)
			default:
				err = service.ModelQualityFailure("模型未返回可读取的检测结果")
			}
			// 即使解析已结束，也等待网关走完用量和计费逻辑，不再发起第二次请求。
			_, _ = io.Copy(io.Discard, reader)
			result <- err
		}()
		defer close(response.format)
		gateway.ServeHTTP(response, req)
		response.WriteHeader(http.StatusOK)
		_ = writer.Close()
		streamErr := <-result
		if response.status != http.StatusOK {
			return modelQualityHTTPFailure(response.status)
		}
		return streamErr
	}
}

func modelQualityHTTPFailure(status int) error {
	switch status {
	case 400, 404:
		return service.ModelQualityFailure("网关拒绝检测请求，请检查所选分组和模型")
	case 401:
		return service.ModelQualityFailure("密钥未通过网关鉴权，请检查密钥状态")
	case 403:
		return service.ModelQualityFailure("网关未授权本次检测，请检查密钥权限、IP 限制和可用余额")
	case 402:
		return service.ModelQualityFailure("可用余额或额度不足")
	case 429:
		return service.ModelQualityFailure("模型请求触发限流或额度限制（HTTP 429）")
	default:
		if status >= 500 && status <= 599 {
			return service.ModelQualityFailure(fmt.Sprintf("网关或上游模型服务异常（HTTP %d）", status))
		}
		return service.ModelQualityFailure("模型请求未能正常返回")
	}
}

// modelQualityStreamWriter 不保留网关错误正文，仅把成功的模型响应交给解析器。
type modelQualityStreamWriter struct {
	header http.Header
	body   *io.PipeWriter
	status int
	gemini bool
	pass   bool
	format chan string
}

func (w *modelQualityStreamWriter) Header() http.Header { return w.header }

func (w *modelQualityStreamWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
		format := ""
		if status == http.StatusOK {
			contentType := w.header.Get("Content-Type")
			if strings.Contains(contentType, "text/event-stream") {
				format = "sse"
			} else if w.gemini && strings.Contains(contentType, "application/json") {
				format = "json"
			}
		}
		w.pass = format != ""
		w.format <- format
	}
}

func (w *modelQualityStreamWriter) Write(body []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	if w.pass {
		return w.body.Write(body)
	}
	return len(body), nil
}

func (w *modelQualityStreamWriter) Flush() { w.WriteHeader(http.StatusOK) }
