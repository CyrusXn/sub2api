//go:build unit

package handler

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type geminiResponsesHandlerUpstreamStub struct {
	mu        sync.Mutex
	urls      []string
	bodies    [][]byte
	respond   func(call int, req *http.Request, body []byte) *http.Response
	byAccount func(int64, *http.Request, []byte) *http.Response
}

func (u *geminiResponsesHandlerUpstreamStub) Do(req *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	body, _ := io.ReadAll(req.Body)
	u.mu.Lock()
	idx := len(u.bodies)
	u.urls = append(u.urls, req.URL.String())
	u.bodies = append(u.bodies, body)
	u.mu.Unlock()
	if u.byAccount != nil {
		return u.byAccount(accountID, req, body), nil
	}
	return u.respond(idx, req, body), nil
}

func (u *geminiResponsesHandlerUpstreamStub) DoWithTLS(req *http.Request, proxyURL string, accountID int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxyURL, accountID, concurrency)
}

type responsesRecoverySchedulerCache struct{ *groupScopedSchedulerCache }

func (c *responsesRecoverySchedulerCache) GetAccount(ctx context.Context, id int64) (*service.Account, error) {
	account, err := c.groupScopedSchedulerCache.GetAccount(ctx, id)
	if account == nil || err != nil {
		return account, err
	}
	// 真实 Redis GetAccount 每次解码出独立副本，不能让请求修改测试快照的母本。
	copy := *account
	return &copy, nil
}

func TestGatewayHandlerResponses_RoutesGeminiGroupNativelyWithPreviousResponseID(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const (
		groupID   = int64(9501)
		accountID = int64(9511)
	)
	group := &service.Group{
		ID:       groupID,
		Hydrated: true,
		Platform: service.PlatformGemini,
		Status:   service.StatusActive,
	}
	account := &service.Account{
		ID:            accountID,
		Name:          "gemini-165",
		Platform:      service.PlatformGemini,
		Type:          service.AccountTypeAPIKey,
		Status:        service.StatusActive,
		Schedulable:   true,
		Concurrency:   2,
		AccountGroups: []service.AccountGroup{{AccountID: accountID, GroupID: groupID}},
		Credentials: map[string]any{
			"api_key":  "google-key",
			"base_url": "https://generativelanguage.googleapis.com",
		},
	}

	upstream := &geminiResponsesHandlerUpstreamStub{
		respond: func(call int, _ *http.Request, _ []byte) *http.Response {
			reply := "Remembered 777."
			if call == 1 {
				reply = "The number was 777."
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"candidates":[{"content":{"role":"model","parts":[{"text":"` + reply + `"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":12,"candidatesTokenCount":5}}`)),
			}
		},
	}

	cfg := &config.Config{
		RunMode: config.RunModeSimple,
		Security: config.SecurityConfig{
			URLAllowlist: config.URLAllowlistConfig{AllowInsecureHTTP: true},
		},
	}
	schedulerCache := &groupScopedSchedulerCache{fakeSchedulerCache: &fakeSchedulerCache{accounts: []*service.Account{account}}}
	groupRepo := &groupMapRepo{fakeGroupRepo: &fakeGroupRepo{}, groups: map[int64]*service.Group{groupID: group}}
	snapshot := service.NewSchedulerSnapshotService(schedulerCache, nil, nil, nil, nil)
	gatewayService := service.NewGatewayService(
		nil, groupRepo, nil, nil, nil, nil, nil, nil, nil,
		snapshot,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
	)
	geminiCompat := service.NewGeminiMessagesCompatService(nil, groupRepo, nil, snapshot, nil, nil, upstream, nil, cfg)
	billingCacheService := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingCacheService.Stop)

	h := &GatewayHandler{
		gatewayService:           gatewayService,
		geminiCompatService:      geminiCompat,
		billingCacheService:      billingCacheService,
		concurrencyHelper:        NewConcurrencyHelper(service.NewConcurrencyService(&fakeConcurrencyCache{}), SSEPingFormatClaude, 0),
		maxAccountSwitches:       1,
		maxAccountSwitchesGemini: 2,
		cfg:                      cfg,
	}

	gid := groupID
	apiKey := &service.APIKey{
		ID: 9520, UserID: 9530, GroupID: &gid, Group: group, Status: service.StatusActive,
		User: &service.User{ID: 9530, Concurrency: 10, Balance: 100},
	}

	postResponses := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		ctx := context.WithValue(context.Background(), ctxkey.Group, group)
		req := httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewBufferString(body)).WithContext(ctx)
		req.Header.Set("Content-Type", "application/json")
		c.Request = req
		c.Set(string(middleware.ContextKeyAPIKey), apiKey)
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 9530, Concurrency: 10})
		h.Responses(c)
		return rec
	}

	rec1 := postResponses(`{"model":"gemini-4-hydrogen","input":"Remember number 777","store":true}`)
	require.Equal(t, http.StatusOK, rec1.Code, rec1.Body.String())
	resp1ID := gjson.Get(rec1.Body.String(), "id").String()
	require.NotEmpty(t, resp1ID)

	rec2 := postResponses(`{"model":"gemini-4-hydrogen","previous_response_id":"` + resp1ID + `","input":"What was the number?"}`)
	require.Equal(t, http.StatusOK, rec2.Code, rec2.Body.String())
	require.Equal(t, "The number was 777.", gjson.Get(rec2.Body.String(), "output.0.content.0.text").String())

	require.Len(t, upstream.urls, 2)
	require.Contains(t, upstream.urls[0], "/v1beta/models/gemini-4-hydrogen:generateContent")
	require.Contains(t, upstream.urls[1], "/v1beta/models/gemini-4-hydrogen:generateContent")
	require.Len(t, gjson.GetBytes(upstream.bodies[1], "contents").Array(), 3)
	require.Equal(t, "Remember number 777", gjson.GetBytes(upstream.bodies[1], "contents.0.parts.0.text").String())
	require.Equal(t, "Remembered 777.", gjson.GetBytes(upstream.bodies[1], "contents.1.parts.0.text").String())
	require.Equal(t, "What was the number?", gjson.GetBytes(upstream.bodies[1], "contents.2.parts.0.text").String())
}

func TestCompatResponsesRecoveryOverHTTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	testCompatResponsesRecoveryOverHTTP(t, nil)
}

func testCompatResponsesRecoveryOverHTTP(t *testing.T, wave *recoveryReplayWave) {
	for _, tc := range []struct {
		platform, model, path, candidateFault string
		parallel                              int
	}{
		{service.PlatformAnthropic, "claude-sonnet-4", "/v1/messages", "wrong_anchor", 1},
		{service.PlatformAnthropic, "claude-sonnet-4", "/v1/messages", "next_round", 1},
		{service.PlatformAnthropic, "claude-sonnet-4", "/v1/messages", "busy_backup", 1},
		{service.PlatformAnthropic, "claude-sonnet-4", "/v1/messages", "slow_header", 1},
		{service.PlatformAnthropic, "claude-sonnet-4", "/v1/messages", "timeout", 1},
		{service.PlatformAnthropic, "claude-sonnet-4", "/v1/messages", "no_terminal", 56},
		{service.PlatformGemini, "gemini-4-hydrogen", ":streamGenerateContent", "wrong_anchor", 1},
		{service.PlatformGemini, "gemini-4-hydrogen", ":streamGenerateContent", "next_round", 1},
		{service.PlatformGemini, "gemini-4-hydrogen", ":streamGenerateContent", "busy_backup", 1},
		{service.PlatformGemini, "gemini-4-hydrogen", ":streamGenerateContent", "slow_header", 1},
		{service.PlatformGemini, "gemini-4-hydrogen", ":streamGenerateContent", "timeout", 1},
		{service.PlatformGemini, "gemini-4-hydrogen", ":streamGenerateContent", "no_terminal", 56},
		{service.PlatformGemini, "gemini-4-hydrogen", ":streamGenerateContent", "content_policy", 1},
		{service.PlatformGemini, "gemini-4-hydrogen", ":streamGenerateContent", "prompt_blocked", 1},
	} {
		if wave != nil {
			if tc.platform != service.PlatformAnthropic || tc.candidateFault != "next_round" {
				continue
			}
			tc.parallel = wave.perPlatform
		}
		t.Run(tc.platform+"/"+tc.candidateFault, func(t *testing.T) {
			if wave != nil {
				t.Parallel()
			}
			const prefix, suffix = "第一段已送达。", "后半段已恢复。"
			const groupID int64 = 12345
			group := &service.Group{ID: groupID, Hydrated: true, Platform: tc.platform, Status: service.StatusActive}
			gid := groupID
			var accounts []*service.Account
			for i := 0; i < 3; i++ {
				id := int64(101 + i)
				accounts = append(accounts, &service.Account{ID: id, Platform: tc.platform, Status: service.StatusActive, Type: service.AccountTypeAPIKey, Schedulable: true, Concurrency: tc.parallel, Priority: i + 1,
					AccountGroups: []service.AccountGroup{{AccountID: id, GroupID: gid}}, Credentials: map[string]any{"base_url": "https://api.example.test", "api_key": "sk-test"}})
			}
			cfg := &config.Config{RunMode: config.RunModeSimple, Security: config.SecurityConfig{URLAllowlist: config.URLAllowlistConfig{AllowInsecureHTTP: true}}}
			cfg.Gateway.ResponsesTextRecoveryEnabled = true
			if tc.candidateFault == "timeout" {
				cfg.Gateway.ResponsesTextRecoveryFirstTextTimeoutSeconds = 1
				cfg.Gateway.ResponsesTextRecoveryIdleTimeoutSeconds = 1
			}
			groups := &groupMapRepo{fakeGroupRepo: &fakeGroupRepo{}, groups: map[int64]*service.Group{groupID: group}}
			snapshot := service.NewSchedulerSnapshotService(&responsesRecoverySchedulerCache{&groupScopedSchedulerCache{fakeSchedulerCache: &fakeSchedulerCache{accounts: accounts}}}, nil, nil, nil, nil)
			clientSawPrefix := make(chan struct{})
			var prefixCount atomic.Int32
			var accountCalls [3]atomic.Int32
			var closedStalls atomic.Int32
			var unblock sync.Once
			allowFault := func() { unblock.Do(func() { close(clientSawPrefix) }) }
			frame := func(kind string, data gin.H) string {
				data["type"] = kind
				payload, _ := json.Marshal(data)
				return fmt.Sprintf("event: %s\ndata: %s\n\n", kind, payload)
			}
			geminiFrame := func(text, stop string) string {
				candidate := gin.H{"content": gin.H{"role": "model", "parts": []gin.H{{"text": text}}}}
				if stop != "" {
					candidate["finishReason"] = stop
				}
				payload, _ := json.Marshal(gin.H{"candidates": []gin.H{candidate}, "usageMetadata": gin.H{"promptTokenCount": 20, "candidatesTokenCount": 9}})
				return "data: " + string(payload) + "\n\n"
			}
			upstream := &geminiResponsesHandlerUpstreamStub{byAccount: func(accountID int64, req *http.Request, body []byte) *http.Response {
				call := int(accountID - 101)
				attempt := accountCalls[call].Add(1)
				if tc.candidateFault == "timeout" && call > 0 && closedStalls.Load() != int32(call) {
					return &http.Response{StatusCode: 400, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"error":{"message":"previous attempt not closed"}}`))}
				}
				nextRound := tc.candidateFault == "next_round"
				if nextRound && call != 0 {
					return &http.Response{StatusCode: 502, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"error":{"message":"test transient fault"}}`))}
				}
				if nextRound && attempt > int32(tc.parallel) {
					call = 2 // 重回首个账号，它这轮已恢复，按成功候选返回。
				}
				if call == 1 && tc.candidateFault == "slow_header" {
					timer := time.NewTimer(service.TextStreamPlaceholderMaxDelay + 300*time.Millisecond)
					defer timer.Stop()
					select {
					case <-timer.C:
					case <-req.Context().Done():
					}
				}
				if !strings.Contains(req.URL.Path, tc.path) || !bytes.Contains(body, []byte("original question")) || (call > 0 && (!bytes.Contains(body, []byte(prefix)) || !bytes.Contains(body, []byte("继续")))) {
					return &http.Response{StatusCode: 400, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"error":{"message":"invalid fixture request"}}`))}
				}
				id := fmt.Sprintf("msg_fixture_%d", call)
				if tc.candidateFault == "timeout" && call < 2 {
					text := prefix
					if call == 1 {
						text = " "
					}
					initial, late := geminiFrame(text, ""), geminiFrame("迟到内容不可见", "STOP")
					if tc.platform == service.PlatformAnthropic {
						initial = frame("message_start", gin.H{"message": gin.H{"id": id, "type": "message", "role": "assistant", "model": tc.model, "content": []any{}}}) +
							frame("content_block_start", gin.H{"index": 0, "content_block": gin.H{"type": "text", "text": ""}}) +
							frame("content_block_delta", gin.H{"index": 0, "delta": gin.H{"type": "text_delta", "text": text}})
						late = frame("content_block_delta", gin.H{"index": 0, "delta": gin.H{"type": "text_delta", "text": "迟到内容不可见"}})
					}
					return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: &recoveryStalledBody{
						Reader: strings.NewReader(initial + ": heartbeat\n\n"), ctx: req.Context(), late: late, onClose: func() {
							if req.Context().Err() != nil {
								closedStalls.Add(1)
							}
						},
					}}
				}
				p, w := io.Pipe()
				go func() {
					defer w.Close()
					write := func(s string) { _, _ = io.WriteString(w, s) }
					candidateTruncates := call == 1 && (tc.candidateFault == "no_terminal" || tc.candidateFault == "slow_header")
					text := prefix
					if call == 1 {
						text += "失败候选内容不可见"
						if tc.candidateFault == "wrong_anchor" {
							text = "错误锚点不可见"
						}
					}
					if call == 2 {
						text += suffix
					}
					if tc.platform == service.PlatformGemini {
						stop := "STOP"
						if call == 0 || candidateTruncates {
							stop = ""
						}
						if call == 1 && tc.candidateFault == "content_policy" {
							stop = "SAFETY"
						}
						if call == 1 && tc.candidateFault == "prompt_blocked" {
							write(`data: {"promptFeedback":{"blockReason":"SAFETY"}}` + "\n\n")
						} else {
							write(geminiFrame(text, stop))
						}
					} else {
						write(frame("message_start", gin.H{"message": gin.H{"id": id, "type": "message", "role": "assistant", "model": tc.model, "content": []any{}, "usage": gin.H{"input_tokens": 20}}}))
						write(frame("content_block_start", gin.H{"index": 0, "content_block": gin.H{"type": "text", "text": ""}}))
						write(frame("content_block_delta", gin.H{"index": 0, "delta": gin.H{"type": "text_delta", "text": text}}))
						if call > 0 {
							write(frame("content_block_stop", gin.H{"index": 0}))
							write(frame("message_delta", gin.H{"delta": gin.H{"stop_reason": "end_turn"}, "usage": gin.H{"output_tokens": 9}}))
							if !candidateTruncates {
								write(frame("message_stop", gin.H{}))
							}
						}
					}
					if call == 0 {
						select {
						case <-clientSawPrefix:
						case <-req.Context().Done():
							return
						case <-time.After(3 * time.Second):
							return
						}
						if tc.platform == service.PlatformGemini {
							write("data: {\"error\":{\"code\":503,\"status\":\"UNAVAILABLE\"}}\n\n")
						} else {
							write(frame("error", gin.H{"error": gin.H{"type": "overloaded_error", "message": "mock incident"}}))
						}
					}
				}()
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: p}
			}}
			billingCache := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
			t.Cleanup(billingCache.Stop)
			concurrency := service.NewConcurrencyService(&fakeConcurrencyCache{})
			if wave != nil {
				concurrency = service.NewConcurrencyService(wave)
			}
			var schedulerConcurrency *service.ConcurrencyService
			if tc.candidateFault == "busy_backup" {
				concurrency = service.NewConcurrencyService(&responsesRecoveryBusyAccountCache{busyID: 102})
				schedulerConcurrency = concurrency
				cfg.Gateway.Scheduling.FallbackWaitTimeout = 20 * time.Millisecond
			}
			gateway := service.NewGatewayService(nil, groups, nil, nil, nil, nil, nil, nil, cfg, snapshot, schedulerConcurrency, nil, nil, nil, nil, upstream, &service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			h := &GatewayHandler{gatewayService: gateway, geminiCompatService: service.NewGeminiMessagesCompatService(nil, groups, nil, snapshot, nil, nil, upstream, nil, cfg), billingCacheService: billingCache,
				concurrencyHelper: NewConcurrencyHelper(concurrency, SSEPingFormatClaude, 0), maxAccountSwitches: 1, maxAccountSwitchesGemini: 1, cfg: cfg}
			router := gin.New()
			router.POST("/v1/responses", func(c *gin.Context) {
				c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), ctxkey.Group, group))
				c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 19, UserID: 29, GroupID: &gid, Group: group, Status: service.StatusActive, User: &service.User{ID: 29, Concurrency: tc.parallel, Balance: 100}})
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 29, Concurrency: tc.parallel})
				h.Responses(c)
			})
			srv := httptest.NewServer(router)
			defer srv.Close()
			defer allowFault()
			client := srv.Client()
			client.Timeout = 7 * time.Second
			if tc.candidateFault == "slow_header" {
				// 此用例会刻意等过完整占位窗口，再给后续恢复请求保留原有预算。
				client.Timeout += service.TextStreamPlaceholderMaxDelay + 300*time.Millisecond
			}
			type result struct {
				status    int
				frames    []string
				keepalive bool
				err       error
			}
			results := make(chan result, tc.parallel)
			for range tc.parallel {
				go func() {
					res, err := client.Post(srv.URL+"/v1/responses", "application/json", strings.NewReader(fmt.Sprintf(`{"model":%q,"input":"original question","stream":true,"store":false}`, tc.model)))
					if err != nil {
						results <- result{err: err}
						return
					}
					defer res.Body.Close()
					r := result{status: res.StatusCode}
					scanner := bufio.NewScanner(res.Body)
					var sawPrefix bool
					for scanner.Scan() {
						if scanner.Text() == ": keepalive" {
							r.keepalive = true
						}
						if data, ok := strings.CutPrefix(scanner.Text(), "data: "); ok {
							r.frames = append(r.frames, data)
							if !sawPrefix && gjson.Get(data, "type").String() == "response.output_text.delta" && gjson.Get(data, "delta").String() == prefix {
								sawPrefix = true
								if wave != nil {
									wave.sawPrefix(29)
								}
								if prefixCount.Add(1) == int32(tc.parallel) && wave == nil {
									allowFault()
								}
							}
						}
					}
					r.err = scanner.Err()
					results <- r
				}()
			}
			if wave != nil {
				go func() { <-wave.releaseFaults; allowFault() }()
			}
			blocked := tc.candidateFault == "content_policy" || tc.candidateFault == "prompt_blocked"
			for range tc.parallel {
				r := <-results
				require.NoError(t, r.err)
				require.Equal(t, http.StatusOK, r.status)
				if tc.candidateFault == "slow_header" {
					require.True(t, r.keepalive, "等待恢复账号响应头时需要协议保活，不发正文")
				}
				var text strings.Builder
				var responseID string
				var created, completed, failed int
				for _, data := range r.frames {
					require.NotContains(t, data, "继续")
					require.NotContains(t, data, "错误锚点")
					require.NotContains(t, data, "失败候选内容")
					switch gjson.Get(data, "type").String() {
					case "response.created":
						created++
						responseID = gjson.Get(data, "response.id").String()
					case "response.output_text.delta":
						text.WriteString(gjson.Get(data, "delta").String())
					case "response.completed":
						completed++
						require.Equal(t, responseID, gjson.Get(data, "response.id").String())
						require.Equal(t, prefix+suffix, gjson.Get(data, "response.output.0.content.0.text").String())
					case "response.failed":
						if blocked {
							failed++
							require.Equal(t, responseID, gjson.Get(data, "response.id").String())
							continue
						}
						fallthrough
					case "error":
						t.Fatalf("客户连接收到错误：%s；已收到文本 %q", data, text.String())
					}
				}
				require.Equal(t, 1, created)
				if blocked {
					require.Equal(t, prefix, text.String())
					require.Equal(t, 1, failed)
					require.Zero(t, completed)
				} else {
					require.Equal(t, prefix+suffix, text.String())
					require.Equal(t, 1, completed)
				}
			}
			firstCalls := tc.parallel
			if tc.candidateFault == "next_round" {
				firstCalls += tc.parallel
			}
			require.EqualValues(t, firstCalls, accountCalls[0].Load())
			if tc.candidateFault == "busy_backup" {
				require.Zero(t, accountCalls[1].Load(), "不能绕过并发准入调用满载的账号")
			} else {
				require.EqualValues(t, tc.parallel, accountCalls[1].Load())
			}
			if blocked {
				require.Zero(t, accountCalls[2].Load(), "内容拦截不能再换号")
			} else {
				require.EqualValues(t, tc.parallel, accountCalls[2].Load())
			}
		})
	}
}
