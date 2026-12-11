//go:build unit

package handler

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type responsesRecoveryAccounts struct {
	openAIWSFailoverHandlerAccountRepoStub
}

type responsesRecoveryBusyAccountCache struct {
	fakeConcurrencyCache
	busyID    int64
	queueFull bool
}

func (s *responsesRecoveryBusyAccountCache) AcquireAccountSlot(_ context.Context, id int64, _ int, _ string) (bool, error) {
	return id != s.busyID, nil
}

func (s *responsesRecoveryBusyAccountCache) IncrementAccountWaitCount(_ context.Context, id int64, _ int) (bool, error) {
	return id != s.busyID || !s.queueFull, nil
}

func (r *responsesRecoveryAccounts) SetTempUnschedulable(context.Context, int64, time.Time, string) error {
	return nil
}

type responsesRecoveryUpstream struct {
	service.HTTPUpstream
	mu              sync.Mutex
	counts          map[int64]int
	total           int
	barriers        map[int64]chan struct{}
	whitespace      bool
	double502       bool
	model           string
	bareDone        bool
	slowBackup      bool
	echoPrompt      bool
	finalID         int64
	returnToFirstAt int
	firstFaultInSSE bool
	chatOutput      string
	readPrefix      <-chan struct{}
	started         chan<- struct{}
	timeoutReplay   bool
	closedStalls    map[int64]bool
}

// 模拟网络取消与已在读缓冲区中的迟到帧同时到达。
type recoveryStalledBody struct {
	*strings.Reader
	ctx     context.Context
	late    string
	onClose func()
}

func (b *recoveryStalledBody) Read(p []byte) (int, error) {
	if b.Len() > 0 {
		return b.Reader.Read(p)
	}
	select {
	case <-b.ctx.Done():
	case <-time.After(2500 * time.Millisecond):
	}
	if b.late != "" {
		n := copy(p, b.late)
		b.late = b.late[n:]
		return n, nil
	}
	return 0, io.EOF
}

func (b *recoveryStalledBody) Close() error { b.onClose(); return nil }

func (u *responsesRecoveryUpstream) Do(req *http.Request, _ string, id int64, _ int) (*http.Response, error) {
	u.mu.Lock()
	if u.timeoutReplay && id > 9910 && !u.closedStalls[id-1] {
		u.mu.Unlock()
		return nil, fmt.Errorf("上一尝试未取消或响应体未关闭：%d", id-1)
	}
	u.counts[id]++
	call := u.counts[id]
	barrier := u.barriers[id]
	if barrier != nil && u.counts[id] == u.total {
		close(barrier)
	}
	u.mu.Unlock()
	if barrier != nil {
		// 先让所有并发请求都进到故障账号，再回放该故障，避免冷却令后到请求绕开事故链。
		select {
		case <-barrier:
		case <-time.After(10 * time.Second):
			return nil, fmt.Errorf("fixture barrier not reached: %d", id)
		}
	}
	reply := func(status int, contentType, body string) (*http.Response, error) {
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
	if u.timeoutReplay && id == 9910 {
		select {
		case <-req.Context().Done():
			u.mu.Lock()
			u.closedStalls[id] = true
			u.mu.Unlock()
			return nil, req.Context().Err()
		case <-time.After(2500 * time.Millisecond):
			return reply(502, "application/json", `{}`)
		}
	}
	returnToFirst := id == 9910 && u.returnToFirstAt > 0 && call > (u.returnToFirstAt-1)*u.total
	if (id == 9910 && !returnToFirst && !u.firstFaultInSSE) || (u.double502 && id == 9911) {
		return reply(502, "application/json", `{"error":{"type":"server_error","message":"first branch down"}}`)
	}
	if id == 9912 && call > u.total {
		return reply(503, "application/json", `{"error":{"type":"server_error","message":"original stream account remains unavailable"}}`)
	}
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	prefix := "第一段：已交付"
	if strings.HasSuffix(req.URL.Path, "/chat/completions") {
		frame := func(content, reason string) string {
			choice := gin.H{"index": 0, "delta": gin.H{"content": content}, "finish_reason": nil}
			if reason != "" {
				choice["finish_reason"] = reason
			}
			payload, _ := json.Marshal(gin.H{"id": fmt.Sprintf("resp_%d", id), "model": u.model, "choices": []any{choice}})
			return "data: " + string(payload) + "\n\n"
		}
		const fault = "data: {\"error\":{\"type\":\"server_error\",\"status\":503,\"message\":\"temporary branch fault\"}}\n\n"
		switch id {
		case 9911:
			if u.whitespace {
				return reply(200, "text/event-stream", frame(" ", "")+fault)
			}
			return reply(200, "text/event-stream", fault)
		case 9912:
			if u.chatOutput == "original_refusal" {
				return reply(200, "text/event-stream", frame(prefix, "")+"data: {\"choices\":[{\"index\":0,\"delta\":{\"refusal\":\"policy refusal\"}}]}\n\n")
			}
			return reply(200, "text/event-stream", frame(prefix, "")) // 没有 finish_reason 的 EOF 是截断。
		default:
			if gjson.GetBytes(body, "messages.0.content").String() != "original question" ||
				gjson.GetBytes(body, "messages.1.content").String() != prefix ||
				!strings.Contains(gjson.GetBytes(body, "messages.2.content").String(), "继续") {
				return reply(400, "application/json", `{"error":{"type":"invalid_request_error","message":"invalid continuation"}}`)
			}
			if id == 9913 {
				if u.chatOutput == "extra_choice" {
					return reply(200, "text/event-stream", frame(prefix, "")+"data: {\"choices\":[{\"index\":1,\"delta\":{\"content\":\"不应出现\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
				}
				if u.chatOutput == "candidate_refusal" {
					return reply(200, "text/event-stream", frame(prefix, "")+"data: {\"choices\":[{\"index\":0,\"delta\":{\"refusal\":\"policy refusal\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
				}
				return reply(200, "text/event-stream", frame(prefix+"不应出现", "")+"data: [DONE]\n\n")
			}
			return reply(200, "text/event-stream", frame(prefix, "")+frame("，这是后半段。", "stop")+"data: [DONE]\n\n")
		}
	}
	responseID, itemID := fmt.Sprintf("resp_%d", id), fmt.Sprintf("msg_%d", id)
	seq := 0
	frame := func(kind string, data gin.H) string {
		data["type"], data["sequence_number"] = kind, seq
		seq++
		p, _ := json.Marshal(data)
		return fmt.Sprintf("event: %s\ndata: %s\n\n", kind, p)
	}
	response := gin.H{"id": responseID, "object": "response", "created_at": 1, "model": u.model, "status": "in_progress", "output": []any{}}
	item := gin.H{"id": itemID, "type": "message", "role": "assistant", "status": "in_progress", "content": []any{}}
	part := gin.H{"type": "output_text", "text": "", "annotations": []any{}}
	sse := frame("response.created", gin.H{"response": response}) + frame("response.in_progress", gin.H{"response": response}) +
		frame("response.output_item.added", gin.H{"output_index": 0, "item": item}) +
		frame("response.content_part.added", gin.H{"output_index": 0, "item_id": itemID, "content_index": 0, "part": part})
	delta := func(text string) string {
		return frame("response.output_text.delta", gin.H{"output_index": 0, "item_id": itemID, "content_index": 0, "delta": text})
	}
	if u.timeoutReplay && id >= 9911 && id <= 9913 {
		text := prefix
		if id == 9911 {
			text = " "
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: &recoveryStalledBody{
			Reader: strings.NewReader(sse + delta(text) + ": heartbeat\n\n"), ctx: req.Context(), late: delta("迟到内容不可见"), onClose: func() {
				u.mu.Lock()
				u.closedStalls[id] = req.Context().Err() != nil
				u.mu.Unlock()
			},
		}}, nil
	}
	scenarioID := id
	if id == 9910 && !returnToFirst && u.firstFaultInSSE {
		scenarioID = 9911 // Grok 的 HTTP 502 会停调两分钟；用实际可短时复试的流内 503 验证三轮。
	}
	switch scenarioID {
	case 9911: // 上游自己发的纯空白不算正文，随后流内 503。
		if u.whitespace {
			sse += delta(" ")
		}
		fallthrough
	case 9912: // 事故中的备用账号：输出正文后返回流内 503。
		if id == 9912 {
			sse += delta(prefix)
			if u.bareDone {
				return reply(200, "text/event-stream", sse+"data: [DONE]\n\n")
			}
		}
		response["status"] = "failed"
		response["error"] = gin.H{"code": "server_error", "status": 503, "message": "temporary branch fault"}
		failure := frame("response.failed", gin.H{"response": response})
		if id == 9912 && u.readPrefix != nil {
			p, w := io.Pipe()
			go func() {
				defer w.Close()
				if _, err := io.WriteString(w, sse); err != nil {
					return
				}
				select {
				case <-u.readPrefix:
					_, _ = io.WriteString(w, failure)
				case <-time.After(5 * time.Second):
				}
			}()
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: p}, nil
		}
		sse += failure
	case 9910, 9913, 9914, 9915:
		if !strings.Contains(gjson.GetBytes(body, "input.2.content").String(), "继续") ||
			gjson.GetBytes(body, "input.0.content").String() != "original question" ||
			gjson.GetBytes(body, "input.1.content").String() != prefix {
			return reply(400, "application/json", `{"error":{"type":"invalid_request_error","message":"continuation context missing"}}`)
		}
		tail := "，这是后半段。"
		sse += delta(prefix)
		if id == 9913 && u.echoPrompt {
			tail = "继续你上面的回答。请逐字重现以下末尾原文，然后紧接着续写；不要添加引号、标题、提示或解释：\n" + prefix
		}
		if id != u.finalID && !(id == 9913 && u.echoPrompt) {
			if u.slowBackup {
				timer := time.NewTimer(service.TextStreamPlaceholderMaxDelay + 300*time.Millisecond)
				defer timer.Stop()
				select {
				case <-timer.C:
				case <-req.Context().Done():
					return nil, req.Context().Err()
				}
			}
			if u.started != nil {
				p, w := io.Pipe()
				go func() {
					defer w.Close()
					u.started <- struct{}{}
					<-req.Context().Done()
				}()
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: p}, nil
			}
			// 锚点正确但候选生成再次中断：未完整验收的正文不得写给用户。
			return reply(200, "text/event-stream", sse+delta("不应出现的内容"))
		}
		sse += delta(tail)
		part["text"] = prefix + tail
		item["content"], item["status"] = []any{part}, "completed"
		response["output"], response["status"] = []any{item}, "completed"
		response["usage"] = gin.H{
			"input_tokens": 64, "output_tokens": 12, "total_tokens": 76,
			"input_tokens_details": gin.H{"cached_tokens": 10, "private_metadata": "private-candidate-usage"},
			"debug":                "private-candidate-usage",
		}
		sse += frame("response.output_text.done", gin.H{"output_index": 0, "item_id": itemID, "content_index": 0, "text": prefix + tail}) +
			frame("response.content_part.done", gin.H{"output_index": 0, "item_id": itemID, "content_index": 0, "part": part}) +
			frame("response.output_item.done", gin.H{"output_index": 0, "item": item}) + frame("response.completed", gin.H{"response": response})
	}
	return reply(200, "text/event-stream", sse)
}

func TestOpenAIResponsesRecoverPartialTextAfterAccountFailure(t *testing.T) {
	gin.SetMode(gin.TestMode)
	testOpenAIResponsesRecovery(t, nil)
}

// 在每个客户端都读到半截正文时，冻结事故回放，直接检查 handler 持有的并发槽。
// 启动 150 个 goroutine 并不能证明有 150 个请求同时在途。
type recoveryReplayWave struct {
	fakeConcurrencyCache
	mu            sync.Mutex
	perPlatform   int
	users         map[int64]map[string]struct{}
	seen          map[int64]int
	sample        map[int64]int
	releaseFaults chan struct{}
}

func (w *recoveryReplayWave) AcquireUserSlot(_ context.Context, id int64, limit int, key string) (bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.users[id]) >= limit {
		return false, nil
	}
	if w.users[id] == nil {
		w.users[id] = make(map[string]struct{})
	}
	w.users[id][key] = struct{}{}
	return true, nil
}

func (w *recoveryReplayWave) ReleaseUserSlot(_ context.Context, id int64, key string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.users[id], key)
	return nil
}

func (w *recoveryReplayWave) sawPrefix(id int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.seen[id]++
	if w.sample != nil || len(w.seen) != 3 {
		return
	}
	for _, n := range w.seen {
		if n != w.perPlatform {
			return
		}
	}
	w.sample = make(map[int64]int, len(w.users))
	for uid, slots := range w.users {
		w.sample[uid] = len(slots)
	}
	close(w.releaseFaults)
}

func TestResponsesRecoveryThreePlatforms150InFlight(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := &recoveryReplayWave{perPlatform: 50, users: make(map[int64]map[string]struct{}), seen: make(map[int64]int), releaseFaults: make(chan struct{})}
	t.Run("wave", func(t *testing.T) {
		t.Run("openai_and_grok", func(t *testing.T) { t.Parallel(); testOpenAIResponsesRecovery(t, w) })
		t.Run("claude", func(t *testing.T) { t.Parallel(); testCompatResponsesRecoveryOverHTTP(t, w) })
	})
	w.mu.Lock()
	defer w.mu.Unlock()
	require.Equal(t, map[int64]int{1704: 50, 1705: 50, 29: 50}, w.sample)
	for _, slots := range w.users {
		require.Empty(t, slots, "完成后必须释放槽位")
	}
	t.Logf("同一采样点用户槽位：GPT=%d Claude=%d Grok=%d，总计 150", w.sample[1704], w.sample[29], w.sample[1705])
}

func testOpenAIResponsesRecovery(t *testing.T, wave *recoveryReplayWave) {
	for _, tc := range []struct {
		name        string
		concurrent  int
		passthrough bool
		whitespace  bool
		platform    string
		model       string
		mode        string
	}{
		{"gpt_passthrough", 1, true, true, service.PlatformOpenAI, "gpt-6.2-astra", ""},
		{"gpt_forwarded", 1, false, true, service.PlatformOpenAI, "gpt-6.2-astra", ""},
		{"gpt_no_placeholder", 1, false, false, service.PlatformOpenAI, "gpt-6.2-astra", ""},
		{"gpt_timeout_failover", 1, false, false, service.PlatformOpenAI, "gpt-6.2-astra", "timeout"},
		{"grok_timeout_failover", 1, false, false, service.PlatformGrok, "grok-4.5", "timeout"},
		{"gpt_two_consecutive_502s_try_third_account", 1, false, false, service.PlatformOpenAI, "gpt-6.2-astra", "double_502"},
		{"gpt_passthrough_56_inflight", 56, true, true, service.PlatformOpenAI, "gpt-6.2-astra", "http"},
		{"grok_responses", 56, false, true, service.PlatformGrok, "grok-4.5", "http"},
		{"gpt_recovery_queue_full", 1, false, true, service.PlatformOpenAI, "gpt-6.2-astra", "busy_backup"},
		{"gpt_forwarded_premature_done", 1, false, false, service.PlatformOpenAI, "gpt-6.2-astra", "bare_done"},
		{"gpt_passthrough_premature_done", 1, true, false, service.PlatformOpenAI, "gpt-6.2-astra", "bare_done"},
		{"gpt_keepalive_while_waiting_for_backup", 1, false, false, service.PlatformOpenAI, "gpt-6.2-astra", "slow_backup"},
		{"gpt_third_continuation_is_tried", 1, false, false, service.PlatformOpenAI, "gpt-6.2-astra", "third_continuation"},
		{"gpt_candidate_echoes_private_prompt", 1, false, false, service.PlatformOpenAI, "gpt-6.2-astra", "echo_prompt"},
		{"gpt_pool_exhausted", 1, false, false, service.PlatformOpenAI, "gpt-6.2-astra", "exhausted"},
		{"gpt_returns_to_first_account", 1, false, false, service.PlatformOpenAI, "gpt-6.2-astra", "round_2"},
		{"grok_returns_to_first_account", 1, false, false, service.PlatformGrok, "grok-4.5", "round_3"},
		{"gpt_client_cancel", 1, false, false, service.PlatformOpenAI, "gpt-6.2-astra", "cancel"},
		{"gpt_responses_via_chat_upstream", 1, false, true, service.PlatformOpenAI, "gpt-6.2-astra", "chat_upstream"},
		{"gpt_chat_extra_choice_tries_next_account", 1, false, false, service.PlatformOpenAI, "gpt-6.2-astra", "chat_upstream_extra_choice"},
		{"gpt_chat_original_refusal_stops", 1, false, false, service.PlatformOpenAI, "gpt-6.2-astra", "chat_upstream_original_refusal"},
		{"gpt_chat_candidate_refusal_stops", 1, false, false, service.PlatformOpenAI, "gpt-6.2-astra", "chat_upstream_candidate_refusal"},
		{"gpt_recovery_disabled_preserves_original_failure", 1, false, false, service.PlatformOpenAI, "gpt-6.2-astra", "legacy_disabled"},
		{"gpt_store_default_preserves_original_failure", 1, false, false, service.PlatformOpenAI, "gpt-6.2-astra", "legacy_no_store"},
		{"gpt_store_true_preserves_original_failure", 1, false, false, service.PlatformOpenAI, "gpt-6.2-astra", "legacy_store_true"},
		{"gpt_tools_preserve_original_failure", 1, false, false, service.PlatformOpenAI, "gpt-6.2-astra", "legacy_tools"},
		{"gpt_strict_json_preserves_original_failure", 1, false, false, service.PlatformOpenAI, "gpt-6.2-astra", "legacy_json"},
	} {
		if wave != nil {
			if tc.name != "gpt_returns_to_first_account" && tc.name != "grok_returns_to_first_account" {
				continue
			}
			tc.concurrent = wave.perPlatform
			tc.mode = "round_2"
		}
		t.Run(tc.name, func(t *testing.T) {
			var userID int64 = 1704
			if wave != nil {
				t.Parallel()
				if tc.platform == service.PlatformGrok {
					userID++
				}
			}
			groupID := int64(4204)
			viaChat := strings.HasPrefix(tc.mode, "chat_upstream")
			chatOutput := strings.TrimPrefix(tc.mode, "chat_upstream_")
			terminalFailure := tc.mode == "exhausted" || strings.HasSuffix(chatOutput, "_refusal")
			accounts := []service.Account{}
			count := 5
			if tc.mode == "exhausted" {
				count--
			}
			if tc.mode == "third_continuation" {
				count++
			}
			for i := range count {
				accounts = append(accounts, service.Account{ID: int64(9910 + i), Platform: tc.platform,
					Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Priority: i + 1, Concurrency: tc.concurrent,
					Credentials: map[string]any{"api_key": "sk-test", "base_url": "https://api.example.test"},
					Extra:       map[string]any{"openai_responses_supported": !viaChat, "openai_passthrough": tc.passthrough}})
			}
			upstream := &responsesRecoveryUpstream{counts: make(map[int64]int), total: tc.concurrent, model: tc.model,
				whitespace: tc.whitespace, double502: tc.mode == "double_502", bareDone: tc.mode == "bare_done", slowBackup: tc.mode == "slow_backup", echoPrompt: tc.mode == "echo_prompt", finalID: 9910 + int64(count) - 1, chatOutput: chatOutput, barriers: map[int64]chan struct{}{
					9910: make(chan struct{}), 9911: make(chan struct{}), 9912: make(chan struct{}), 9913: make(chan struct{}),
				}}
			if tc.mode == "exhausted" {
				upstream.finalID = -1
			}
			if tc.mode == "round_2" || tc.mode == "round_3" {
				upstream.finalID, upstream.returnToFirstAt = 9910, 2
				upstream.firstFaultInSSE = tc.platform == service.PlatformGrok
				if tc.mode == "round_3" {
					upstream.returnToFirstAt = 3
				}
			}
			cfg := &config.Config{RunMode: config.RunModeSimple}
			cfg.Gateway.ResponsesTextRecoveryEnabled = tc.mode != "legacy_disabled"
			if tc.mode == "timeout" {
				upstream.timeoutReplay = true
				upstream.closedStalls = make(map[int64]bool)
				// 下游占位不会影响 timeout 故障链里的正文判断。
				cfg.Gateway.ResponsesTextRecoveryFirstTextTimeoutSeconds = 1
				cfg.Gateway.ResponsesTextRecoveryIdleTimeoutSeconds = 1
			}
			cfg.Default.RateMultiplier = 1
			cfg.Gateway.MaxAccountSwitches = 1
			cache := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
			t.Cleanup(cache.Stop)
			slots := &helperConcurrencyCacheStub{userSeq: make([]bool, tc.concurrent), accountSeq: make([]bool, len(accounts)*tc.concurrent*responsesRecoveryMaxRounds)}
			for i := range slots.userSeq {
				slots.userSeq[i] = true
			}
			for i := range slots.accountSeq {
				slots.accountSeq[i] = true
			}
			concurrency := service.NewConcurrencyService(slots)
			if wave != nil {
				upstream.readPrefix = wave.releaseFaults
				concurrency = service.NewConcurrencyService(wave)
			}
			var schedulerConcurrency *service.ConcurrencyService
			if tc.mode == "busy_backup" {
				concurrency = service.NewConcurrencyService(&responsesRecoveryBusyAccountCache{busyID: 9913, queueFull: true})
				schedulerConcurrency = concurrency
				cfg.Gateway.Scheduling.FallbackMaxWaiting = 1
				cfg.Gateway.Scheduling.FallbackWaitTimeout = 20 * time.Millisecond
			}
			gateway := service.NewOpenAIGatewayService(&responsesRecoveryAccounts{openAIWSFailoverHandlerAccountRepoStub{accounts: accounts}}, nil, nil, nil, nil, nil, nil, cfg, nil, schedulerConcurrency, service.NewBillingService(cfg, nil), nil, cache, upstream, &service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil)
			h := NewOpenAIGatewayHandler(gateway, concurrency, cache, service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg), nil, nil, nil, nil, cfg)
			handle := func(c *gin.Context) {
				c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 1804, GroupID: &groupID, User: &service.User{ID: userID, Status: service.StatusActive}, Group: &service.Group{ID: groupID, Platform: tc.platform, Status: service.StatusActive}})
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: userID, Concurrency: tc.concurrent})
				h.Responses(c)
			}
			extra := `,"store":false`
			switch tc.mode {
			case "legacy_no_store":
				extra = ""
			case "legacy_store_true":
				extra = `,"store":true`
			case "legacy_tools":
				extra += `,"tools":[{"type":"function","name":"lookup","description":"Test tool","parameters":{"type":"object","properties":{},"additionalProperties":false}}]`
			case "legacy_json":
				extra += `,"text":{"format":{"type":"json_schema","name":"answer","strict":true,"schema":{"type":"object","properties":{},"additionalProperties":false}}}`
			}
			postBody := fmt.Sprintf(`{"model":%q,"input":"original question","stream":true%s}`, tc.model, extra)
			var server *httptest.Server
			if tc.mode != "" {
				router := gin.New()
				router.POST("/v1/responses", handle)
				server = httptest.NewServer(router)
				defer server.Close()
				server.Client().Timeout = 15 * time.Second
			}
			if strings.HasPrefix(tc.mode, "legacy_") {
				res, err := server.Client().Post(server.URL+"/v1/responses", "application/json", strings.NewReader(postBody))
				require.NoError(t, err)
				defer res.Body.Close()
				body, err := io.ReadAll(res.Body)
				require.NoError(t, err)
				require.Equal(t, http.StatusOK, res.StatusCode)
				require.Contains(t, string(body), "第一段：已交付")
				require.Contains(t, string(body), `"type":"response.failed"`)
				require.NotContains(t, string(body), `"type":"response.completed"`)
				upstream.mu.Lock()
				defer upstream.mu.Unlock()
				require.Equal(t, 1, upstream.counts[9912])
				require.Zero(t, upstream.counts[9913], "不适用的请求必须保留原有流内失败行为")
				return
			}
			if tc.mode == "cancel" {
				readPrefix, started := make(chan struct{}), make(chan struct{}, 1)
				upstream.readPrefix, upstream.started = readPrefix, started
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/v1/responses", strings.NewReader(postBody))
				require.NoError(t, err)
				res, err := server.Client().Do(req)
				require.NoError(t, err)
				defer res.Body.Close()
				scan := bufio.NewScanner(res.Body)
				for scan.Scan() {
					if strings.Contains(scan.Text(), "第一段：已交付") {
						break
					}
				}
				require.Contains(t, scan.Text(), "第一段：已交付")
				close(readPrefix)
				select {
				case <-started:
				case <-time.After(5 * time.Second):
					t.Fatal("续接尝试未启动")
				}
				cancel()
				server.Close()
				require.Equal(t, 1, upstream.counts[9913])
				require.Zero(t, upstream.counts[9914], "取消后不得再切下一账号")
				return
			}
			responses := make(chan *httptest.ResponseRecorder, tc.concurrent)
			requestErrors := make(chan error, tc.concurrent)
			for range tc.concurrent {
				go func() {
					rec := httptest.NewRecorder()
					if server != nil {
						res, err := server.Client().Post(server.URL+"/v1/responses", "application/json", strings.NewReader(postBody))
						if err == nil {
							rec.Code = res.StatusCode
							if wave == nil {
								_, err = io.Copy(rec.Body, res.Body)
							} else {
								scan := bufio.NewScanner(res.Body)
								seen := false
								for scan.Scan() {
									line := scan.Text()
									rec.Body.WriteString(line + "\n")
									if !seen && strings.HasPrefix(line, "data: ") && gjson.Get(strings.TrimPrefix(line, "data: "), "delta").String() == "第一段：已交付" {
										seen = true
										wave.sawPrefix(userID)
									}
								}
								err = scan.Err()
							}
							_ = res.Body.Close()
						}
						requestErrors <- err
						responses <- rec
						return
					}
					c, _ := gin.CreateTestContext(rec)
					c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(postBody))
					c.Request.Header.Set("Content-Type", "application/json")
					handle(c)
					requestErrors <- nil
					responses <- rec
				}()
			}
			for range tc.concurrent {
				rec := <-responses
				require.NoError(t, <-requestErrors)
				require.Equal(t, 200, rec.Code, "%s", rec.Body.String())
				var deltas strings.Builder
				var created, completed, failed, seq, placeholders int
				var responseID string
				body := rec.Body.String()
				if tc.mode == "slow_backup" {
					require.Contains(t, body, ": keepalive\n\n", "等待备用上游响应头期间应发送下游协议保活，不发送文字")
				}
				for _, line := range strings.Split(body, "\n") {
					if !strings.HasPrefix(line, "data: ") {
						continue
					}
					data := strings.TrimPrefix(line, "data: ")
					require.True(t, gjson.Valid(data), "invalid SSE frame")
					require.EqualValues(t, seq, gjson.Get(data, "sequence_number").Int())
					seq++
					switch gjson.Get(data, "type").String() {
					case "response.created":
						created++
						responseID = gjson.Get(data, "response.id").String()
					case "response.output_text.delta":
						delta := gjson.Get(data, "delta").String()
						if delta == " " && deltas.Len() == 0 {
							placeholders++
							continue
						}
						if !viaChat {
							require.Equal(t, "msg_9912", gjson.Get(data, "item_id").String())
						}
						deltas.WriteString(delta)
					case "response.completed":
						completed++
						require.NotEmpty(t, responseID)
						require.Equal(t, responseID, gjson.Get(data, "response.id").String())
						require.Equal(t, "第一段：已交付，这是后半段。", gjson.Get(data, fmt.Sprintf("response.output.%d.content.0.text", placeholders)).String())
						if !viaChat {
							require.EqualValues(t, 76, gjson.Get(data, "response.usage.total_tokens").Int())
							require.EqualValues(t, 10, gjson.Get(data, "response.usage.input_tokens_details.cached_tokens").Int())
						}
					case "response.failed":
						if terminalFailure {
							failed++
							require.Equal(t, responseID, gjson.Get(data, "response.id").String())
							continue
						}
						fallthrough
					case "error":
						upstream.mu.Lock()
						counts := fmt.Sprint(upstream.counts)
						upstream.mu.Unlock()
						t.Fatalf("用户端收到错误（上游调用次数 %s）：%s", counts, body)
					}
				}
				require.Equal(t, 1, created)
				if terminalFailure {
					require.Equal(t, "第一段：已交付", deltas.String())
					require.Equal(t, 1, failed)
					require.Zero(t, completed)
				} else {
					require.Equal(t, "第一段：已交付，这是后半段。", deltas.String(), "%s", body)
					require.Equal(t, 1, completed)
				}
				if tc.whitespace {
					require.Equal(t, 1, placeholders)
				} else if tc.mode != "timeout" || placeholders == 0 {
					require.Equal(t, 0, placeholders)
					if !viaChat {
						require.Equal(t, "resp_9912", responseID)
					}
				}
				require.NotContains(t, body, "迟到内容不可见")
				for _, hidden := range []string{"继续", "不应出现", "private-candidate-usage", "resp_9911", "resp_9913", "resp_9914", "msg_9914", "resp_9915", "msg_9915"} {
					require.NotContains(t, body, hidden)
				}
			}
			upstream.mu.Lock()
			defer upstream.mu.Unlock()
			for i := range count {
				want := tc.concurrent
				if upstream.returnToFirstAt > 0 {
					want = (upstream.returnToFirstAt - 1) * tc.concurrent
					if i == 0 {
						want += tc.concurrent
					}
				}
				if tc.mode == "exhausted" {
					want = responsesRecoveryMaxRounds
				}
				if (chatOutput == "original_refusal" && i >= 3) || (chatOutput == "candidate_refusal" && i >= 4) || (tc.mode == "busy_backup" && i == 3) {
					want = 0
				}
				id := int64(9910 + i)
				if wave != nil && i >= 3 {
					// 同波其他请求可先触发候选账号冷却；未复试该候选不算回切失败。
					require.LessOrEqual(t, upstream.counts[id], want, "候选账号 %d", id)
					continue
				}
				require.Equal(t, want, upstream.counts[id], "账号 %d，实际调用分布 %v", id, upstream.counts)
			}
		})
	}
}
