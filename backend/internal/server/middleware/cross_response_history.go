package middleware

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const (
	crossHistoryTTL        = 10 * time.Minute
	crossHistoryMaxEntries = 128
	crossHistoryMaxBytes   = 128 << 10
	crossHistoryMaxItems   = 256
	crossHistoryMaxActive  = 32
)

type crossHistoryKey struct {
	user, key int64
	id        string
}

type crossHistoryEntry struct {
	items   []byte
	expires time.Time
	timer   *time.Timer
}

type crossHistoryStore struct {
	socket  bool
	mu      sync.Mutex
	entries map[crossHistoryKey]*crossHistoryEntry
	active  chan struct{}
}

func newCrossHistoryStore() *crossHistoryStore {
	return &crossHistoryStore{
		entries: make(map[crossHistoryKey]*crossHistoryEntry),
		active:  make(chan struct{}, crossHistoryMaxActive),
	}
}

var crossResponses = newCrossHistoryStore()

// 仅由已开启跨模型选路的 HTTP 入口调用。未命中时保留原 ID，仍走原生归属校验，
// 也不能用缺少前文的本轮输入建立下一条历史。
func prepareCrossResponseHistory(c *gin.Context, key *service.APIKey, body []byte) []byte {
	if socket := socketHistory(c); socket != nil {
		return socket.history.prepare(c, key, body)
	}
	return crossResponses.prepare(c, key, body)
}

func (h *crossHistoryStore) prepare(c *gin.Context, key *service.APIKey, body []byte) []byte {
	if c == nil || c.Request == nil || c.Request.URL == nil || c.Writer == nil || c.Writer.Written() ||
		c.Request.Method != http.MethodPost || c.Request.Context().Err() != nil || len(body) > crossHistoryMaxBytes ||
		key == nil || key.ID <= 0 || key.UserID <= 0 || (key.User != nil && key.User.ID != key.UserID) {
		return body
	}
	switch c.Request.URL.Path {
	case "/responses", "/v1/responses", "/backend-api/codex/responses":
	default:
		return body
	}
	// 解析、回放及等待终帧共用并发预算；饱和时不阻塞正常请求。
	select {
	case h.active <- struct{}{}:
	default:
		return body
	}
	observing := false
	defer func() {
		if !observing {
			<-h.active
		}
	}()
	var req crossFields
	if json.Unmarshal(body, &req) != nil || !req.portable() || (req["store"] != nil && req["store"].Kind() != 't' && req["store"].Kind() != 'f') {
		return body
	}
	owner := crossHistoryKey{user: key.UserID, key: key.ID}
	var history []crossHistoryItem
	if raw := req["previous_response_id"]; raw != nil && raw.Kind() != 'n' {
		owner.id = req.text("previous_response_id")
		if !validCrossResponseID(owner.id) || json.Unmarshal(h.load(owner), &history) != nil || len(history) == 0 {
			return body
		}
	}
	current := crossItems(req["input"], false)
	if len(current) == 0 {
		return body
	}
	items := mergeCrossItems(history, current)
	if len(items) == 0 || len(items) > crossHistoryMaxItems || !crossToolsValid(items, false) {
		return body
	}
	if len(history) > 0 {
		delete(req, "previous_response_id")
		input, err := json.Marshal(items)
		if err != nil {
			return body
		}
		req["input"] = input
		merged, err := json.Marshal(req, json.Deterministic(true))
		if err != nil || len(merged) > crossHistoryMaxBytes {
			return body
		}
		body = merged
		requestmodel.ResetRequestBody(c.Request, body)
	}
	// 本轮不存储不影响读取先前允许存储的响应。
	if h.socket || req["store"] == nil || req["store"].Kind() != 'f' {
		h.observe(c, owner, items)
		observing = true
	}
	return body
}

func validCrossResponseID(id string) bool {
	// 这里只判断本地索引格式。msg_ 必须在写入时验证转换来源，不能作为原生响应 ID。
	if strings.HasPrefix(id, "msg_") {
		return crossCallID.MatchString(id[len("msg_"):])
	}
	return id == strings.TrimSpace(id) && service.ClassifyOpenAIPreviousResponseIDKind(id) == service.OpenAIPreviousResponseIDKindResponseID
}

// 存储的是不可变、已去除上游资源 ID 的完整输入序列；最多保留 16 MiB 正文。
func (h *crossHistoryStore) load(k crossHistoryKey) []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	if e := h.entries[k]; e != nil && time.Now().Before(e.expires) {
		return e.items
	}
	return nil
}

func (h *crossHistoryStore) save(k crossHistoryKey, data []byte) {
	if len(data) == 0 || len(data) > crossHistoryMaxBytes {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	if old := h.entries[k]; old != nil && now.Before(old.expires) {
		// 同一归属下 ID 冲突时不猜测用户指的是哪条链。
		old.items = nil
		return
	}
	if h.socket {
		for _, old := range h.entries {
			old.timer.Stop()
		}
		clear(h.entries)
	}
	if len(h.entries) >= crossHistoryMaxEntries {
		var oldest crossHistoryKey
		for key, e := range h.entries {
			if oldest.id == "" || e.expires.Before(h.entries[oldest].expires) {
				oldest = key
			}
		}
		h.entries[oldest].timer.Stop()
		delete(h.entries, oldest)
	}
	e := &crossHistoryEntry{items: data, expires: now.Add(crossHistoryTTL)}
	h.entries[k] = e
	e.timer = time.AfterFunc(crossHistoryTTL, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.entries[k] == e {
			delete(h.entries, k)
		}
	})
}

type crossFields map[string]jsontext.Value

func (f crossFields) text(name string) string {
	var s string
	if f[name].Kind() == '"' {
		_ = json.Unmarshal(f[name], &s)
	}
	return s
}

// 会话、模板、压缩和自动截断都可能引入本地无法观察的上下文。
func (f crossFields) portable() bool {
	for name, raw := range f {
		if name != strings.ToLower(name) {
			return false
		}
		if raw.Kind() == 'n' {
			continue
		}
		switch name {
		case "conversation", "prompt", "context_management", "input_items":
			return false
		case "background":
			if raw.Kind() != 'f' {
				return false
			}
		case "truncation":
			if f.text(name) != "disabled" {
				return false
			}
		}
	}
	return true
}
