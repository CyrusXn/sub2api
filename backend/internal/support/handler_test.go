package support

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

type supportStoreStub struct {
	store
	read   func(lookup) (snapshot, error)
	edit   func(lookup, change) (conversation, int64, error)
	submit func(string, int64, string) error
	mark   func(int64, int64) error
}

func (s supportStoreStub) createTrial(_ context.Context, hash string, userID int64, contact string) error {
	return s.submit(hash, userID, contact)
}

func TestSupportImageSendReturnsTheWrittenMessageID(t *testing.T) {
	token, hash, err := newCredential()
	if err != nil {
		t.Fatal(err)
	}
	const sentID = 45
	for _, staff := range []bool{false, true} {
		t.Run(map[bool]string{false: "访客", true: "客服"}[staff], func(t *testing.T) {
			wantKey, wantRole := lookup{hash: hash}, "visitor"
			if staff {
				wantKey, wantRole = lookup{id: 3}, "staff"
			}
			var reqBody bytes.Buffer
			form := multipart.NewWriter(&reqBody)
			for range 2 {
				part, err := form.CreateFormFile("image", "attachment.png")
				if err != nil {
					t.Fatal(err)
				}
				if err := png.Encode(part, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
					t.Fatal(err)
				}
			}
			if err := form.WriteField("body", "> 引用内容\n\n截图说明"); err != nil {
				t.Fatal(err)
			}
			if err := form.WriteField("latest_visitor_id", "42"); err != nil {
				t.Fatal(err)
			}
			if err := form.Close(); err != nil {
				t.Fatal(err)
			}
			h := &Handler{store: supportStoreStub{
				edit: func(key lookup, msg change) (conversation, int64, error) {
					if key != wantKey || msg.role != wantRole || msg.body != "> 引用内容\n\n截图说明" || len(msg.images) != 2 || staff && msg.expectedVisitorID != 42 {
						t.Fatal("图文未作为同一条消息写入当前会话")
					}
					return conversation{ID: 3, Mode: modeHuman}, sentID, nil
				},
				read: func(key lookup) (snapshot, error) {
					if key != wantKey {
						t.Fatal("刷新了错误的会话")
					}
					return snapshot{Messages: []message{{ID: sentID, Body: "> 引用内容\n\n截图说明", HasImage: true}, {ID: 46}}}, nil
				},
			}}
			r := gin.New()
			r.POST("/:id/images", h.SendImage(staff))
			req := httptest.NewRequest(http.MethodPost, "/3/images", &reqBody)
			req.Header.Set("Content-Type", form.FormDataContentType())
			req.Header.Set("Authorization", "Support "+token)
			res := httptest.NewRecorder()
			r.ServeHTTP(res, req)
			var out struct{ Data snapshot }
			if err := json.Unmarshal(res.Body.Bytes(), &out); res.Code != http.StatusOK || err != nil || out.Data.SentImageID != sentID {
				t.Fatalf("status=%d imageID=%d jsonErr=%v", res.Code, out.Data.SentImageID, err)
			}
		})
	}
}

func TestTrialRejectionReasons(t *testing.T) {
	for _, tc := range []struct {
		err    error
		reason string
	}{
		{errTrialAlreadyApplied, "SUPPORT_TRIAL_ALREADY_APPLIED"},
		{errTrialRecharged, "SUPPORT_TRIAL_RECHARGED"},
	} {
		h := &Handler{store: supportStoreStub{submit: func(string, int64, string) error { return tc.err }}}
		r := gin.New()
		r.POST("/trial", func(c *gin.Context) { h.CreateTrial(c, 42) })
		res := httptest.NewRecorder()
		r.ServeHTTP(res, httptest.NewRequest(http.MethodPost, "/trial", strings.NewReader(`{"contact_type":"qq","contact":"123456"}`)))
		var payload struct{ Reason string }
		if err := json.Unmarshal(res.Body.Bytes(), &payload); err != nil || res.Code != http.StatusConflict || payload.Reason != tc.reason {
			t.Fatalf("status=%d reason=%q jsonErr=%v", res.Code, payload.Reason, err)
		}
	}
}

func TestAssistantWithoutConfigurationRepliesWithSiteHelp(t *testing.T) {
	token, _, err := newCredential()
	if err != nil {
		t.Fatal(err)
	}
	var saved change
	h := &Handler{store: supportStoreStub{
		edit: func(_ lookup, op change) (conversation, int64, error) {
			saved = op
			return conversation{Mode: modeAssistant}, 1, nil
		},
		read: func(lookup) (snapshot, error) { return snapshot{}, nil },
	}}
	r := gin.New()
	r.POST("/send", h.Send(func(context.Context, int64) bool { t.Fatal("未启用 AI 不消耗预算"); return false }))
	req := httptest.NewRequest(http.MethodPost, "/send", strings.NewReader(`{"body":"如何接入","allow_ai":true}`))
	req.Header.Set("Authorization", "Support "+token)
	res := httptest.NewRecorder()
	r.ServeHTTP(res, req)
	if res.Code != http.StatusOK || saved.role != "assistant" || saved.aiAllowed || !strings.Contains(saved.body, "使用手册") || strings.Contains(saved.body, "无法生成") {
		t.Fatalf("status=%d reply=%+v", res.Code, saved)
	}
}

func (s supportStoreStub) markRead(_ context.Context, id, visitorID int64) error {
	return s.mark(id, visitorID)
}

func (s supportStoreStub) detail(_ context.Context, key lookup) (snapshot, error) {
	return s.read(key)
}

func (s supportStoreStub) write(_ context.Context, key lookup, op change) (conversation, int64, error) {
	return s.edit(key, op)
}

func TestSupportPublicHandoffRejectsTrial(t *testing.T) {
	token, _, err := newCredential()
	if err != nil {
		t.Fatal(err)
	}
	writes := 0
	h := &Handler{store: supportStoreStub{
		edit: func(_ lookup, _ change) (conversation, int64, error) { writes++; return conversation{}, 0, nil },
		read: func(lookup) (snapshot, error) { return snapshot{}, nil },
	}}
	r := gin.New()
	r.POST("/handoff", h.Handoff)
	for _, tc := range []struct {
		body string
		code int
	}{
		{`{"kind":"trial","contact":"12345"}`, http.StatusBadRequest},
		{`{"kind":"general","contact":"12345"}`, http.StatusBadRequest},
		{`{"kind":"general"}`, http.StatusOK},
	} {
		req := httptest.NewRequest(http.MethodPost, "/handoff", strings.NewReader(tc.body))
		req.Header.Set("Authorization", "Support "+token)
		res := httptest.NewRecorder()
		r.ServeHTTP(res, req)
		if res.Code != tc.code {
			t.Errorf("handoff %s: got %d want %d", tc.body, res.Code, tc.code)
		}
	}
	if writes != 1 {
		t.Fatalf("只有普通转接才应写入，实际写入 %d 次", writes)
	}
}

func TestSupportContactIsOnlyReturnedToStaff(t *testing.T) {
	token, hash, err := newCredential()
	if err != nil {
		t.Fatal(err)
	}
	const contact = "test-contact-private"
	h := &Handler{store: supportStoreStub{read: func(l lookup) (snapshot, error) {
		if l != (lookup{hash: hash}) && l != (lookup{id: 2}) {
			return snapshot{}, sql.ErrNoRows
		}
		return snapshot{
			conversation: conversation{ID: 2, Contact: contact},
			staffFields:  &staffFields{Account: "verified@example.test", Username: "verified-user", UnreadCount: 2},
		}, nil
	}}}
	r := gin.New()
	r.GET("/visitor", h.VisitorDetail)
	r.GET("/staff/:id", h.AdminDetail)
	for _, tc := range []struct {
		path, header string
		code         int
		showContact  bool
	}{
		{"/visitor?id=2", "", http.StatusNotFound, false},
		{"/visitor", "Bearer " + token, http.StatusNotFound, false},
		{"/visitor", "Support " + token, http.StatusOK, false},
		{"/staff/2", "", http.StatusOK, true},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		req.Header.Set("Authorization", tc.header)
		res := httptest.NewRecorder()
		r.ServeHTTP(res, req)
		if res.Code != tc.code || strings.Contains(res.Body.String(), contact) != tc.showContact {
			t.Errorf("%s: status=%d want=%d; contact visible=%v", tc.path, res.Code, tc.code, tc.showContact)
		}
		for _, key := range []string{`"account"`, `"username"`, `"unread_count"`} {
			if strings.Contains(res.Body.String(), key) != tc.showContact {
				t.Errorf("%s: unexpected visibility of %s", tc.path, key)
			}
		}
	}
}

func TestSupportTrialContactValidationAndPrivateResponse(t *testing.T) {
	for _, tc := range []struct{ kind, contact, want string }{
		{"qq", "12345", "QQ：12345"}, {"qq", "9999999999", "QQ：9999999999"},
		{"qq", "012345", ""}, {"qq", "1234", ""}, {"qq", "12345678901", ""},
		{"qq", " 12345", ""}, {"qq", "12345\n", ""}, {"qq", "１２３４５", ""},
		{"wechat", "a1_-BC", "微信：a1_-BC"}, {"wechat", "A1234567890123456789", "微信：A1234567890123456789"},
		{"wechat", "a1234", ""}, {"wechat", "a12345678901234567890", ""},
		{"wechat", "1abcde", ""}, {"wechat", "a2345!", ""}, {"wechat", "a2345中", ""},
		{"phone", "12345678901", ""}, {"QQ", "12345", ""}, {"", "", ""},
	} {
		t.Run(tc.kind+"/"+tc.contact, func(t *testing.T) {
			created := false
			h := &Handler{store: supportStoreStub{submit: func(hash string, userID int64, contact string) error {
				created = true
				if len(hash) != 64 || userID != 42 || contact != tc.want || tc.want == "" {
					t.Errorf("invalid trial write: digest=%t user=%d contact=%q", len(hash) == 64, userID, contact)
				}
				return nil
			}}}
			r := gin.New()
			r.POST("/trial", func(c *gin.Context) { h.CreateTrial(c, 42) })
			body, err := json.Marshal(map[string]any{"contact_type": tc.kind, "contact": tc.contact, "user_id": 99})
			if err != nil {
				t.Fatal(err)
			}
			res := httptest.NewRecorder()
			r.ServeHTTP(res, httptest.NewRequest(http.MethodPost, "/trial", strings.NewReader(string(body))))
			if tc.want == "" {
				if res.Code != http.StatusBadRequest || created {
					t.Fatalf("invalid contact accepted: %d %s", res.Code, res.Body)
				}
				return
			}
			if res.Code != http.StatusOK || !created || res.Body.String() != `{"code":0,"message":"success"}` {
				t.Fatalf("unexpected trial response: %d %s", res.Code, res.Body)
			}
		})
	}
}

func TestSupportMarkReadRequiresPositiveCursorAndDoesNotFetchDetail(t *testing.T) {
	marked := 0
	h := &Handler{store: supportStoreStub{mark: func(id, visitorID int64) error {
		marked++
		if id != 2 || visitorID != 8 {
			t.Fatalf("unexpected read cursor: %d/%d", id, visitorID)
		}
		return nil
	}}}
	r := gin.New()
	r.POST("/staff/:id/read", h.MarkRead)
	for _, tc := range []struct {
		body string
		code int
	}{
		{`{}`, http.StatusBadRequest}, {`{"latest_visitor_id":-1}`, http.StatusBadRequest},
		{`{"latest_visitor_id":8}`, http.StatusOK},
	} {
		res := httptest.NewRecorder()
		r.ServeHTTP(res, httptest.NewRequest(http.MethodPost, "/staff/2/read", strings.NewReader(tc.body)))
		if res.Code != tc.code {
			t.Errorf("got %d want %d for %s", res.Code, tc.code, tc.body)
		}
	}
	if marked != 1 {
		t.Fatalf("unexpected read updates: %d", marked)
	}
}

func TestSupportWithoutConsentOrDuringHandoffDoesNotCallModel(t *testing.T) {
	token, _, err := newCredential()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, mode, json string }{
		{"未明确同意", modeAssistant, `{"body":"遇到一个未知错误"}`},
		{"已转人工", modeHuman, `{"body":"遇到一个未知错误","allow_ai":true}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &Handler{ai: &assistant{}, store: supportStoreStub{
				edit: func(_ lookup, op change) (conversation, int64, error) {
					if op.role == "assistant" && (tc.mode == modeHuman || op.body != helpReply) {
						t.Errorf("unexpected assistant message: %+v", op)
					}
					return conversation{Mode: tc.mode}, 4, nil
				},
				read: func(lookup) (snapshot, error) { return snapshot{}, nil },
			}}
			r := gin.New()
			r.POST("/send", h.Send(func(context.Context, int64) bool {
				t.Error("unexpected AI budget use")
				return false
			}))
			req := httptest.NewRequest(http.MethodPost, "/send", strings.NewReader(tc.json))
			req.Header.Set("Authorization", "Support "+token)
			res := httptest.NewRecorder()
			r.ServeHTTP(res, req)
			if res.Code != http.StatusOK {
				t.Errorf("status=%d want=200", res.Code)
			}
		})
	}
}

func TestSupportSendDistinguishesExpiredBeforeWriteFromReadAfterWrite(t *testing.T) {
	token, _, err := newCredential()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name       string
		writeErr   error
		wantStatus int
		wantReason string
	}{
		{"未写入：允许新建会话重发", sql.ErrNoRows, http.StatusNotFound, "SUPPORT_CONVERSATION_EXPIRED"},
		{"写入后读取失败：不允许自动重发", nil, http.StatusInternalServerError, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &Handler{store: supportStoreStub{
				edit: func(lookup, change) (conversation, int64, error) {
					return conversation{Mode: modeHuman}, 1, tc.writeErr
				},
				read: func(lookup) (snapshot, error) { return snapshot{}, sql.ErrNoRows },
			}}
			r := gin.New()
			r.POST("/send", h.Send(nil))
			req := httptest.NewRequest(http.MethodPost, "/send", strings.NewReader(`{"body":"测试"}`))
			req.Header.Set("Authorization", "Support "+token)
			res := httptest.NewRecorder()
			r.ServeHTTP(res, req)
			var payload struct{ Reason string }
			if err := json.Unmarshal(res.Body.Bytes(), &payload); err != nil || res.Code != tc.wantStatus || payload.Reason != tc.wantReason {
				t.Fatalf("status=%d want=%d reason=%q want=%q jsonErr=%v", res.Code, tc.wantStatus, payload.Reason, tc.wantReason, err)
			}
		})
	}
}

func TestSupportAssistantReceivesOnlyConsentedMessages(t *testing.T) {
	token, _, err := newCredential()
	if err != nil {
		t.Fatal(err)
	}
	received := make(chan []turn, 1)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Messages []turn }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		received <- body.Messages
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"请查看使用手册"}}]}`))
	}))
	defer model.Close()
	t.Setenv("SUPPORT_AI_ENDPOINT", model.URL+"/v1/chat/completions")
	t.Setenv("SUPPORT_AI_API_KEY", "example-test-only")
	t.Setenv("SUPPORT_AI_MODEL", "example")
	conv := conversation{ID: 1, Mode: modeAssistant, Contact: "private-form", LatestVisitorID: 3}
	saved := ""
	posted := false
	h := &Handler{ai: assistantFromEnv(), store: supportStoreStub{
		edit: func(_ lookup, op change) (conversation, int64, error) {
			if op.role == "assistant" {
				saved = op.body
			} else {
				posted = op.aiAllowed && op.body == "API Key 返回 401 怎么办"
			}
			return conv, 3, nil
		},
		read: func(lookup) (snapshot, error) {
			return snapshot{conversation: conv, Messages: []message{
				{ID: 1, Role: "visitor", Body: "private-no-consent"},
				{ID: 2, Role: "visitor", Body: "此前已同意的内容", AIAllowed: true},
				{ID: 3, Role: "visitor", Body: "API Key 返回 401 怎么办", AIAllowed: true},
			}}, nil
		},
	}}
	r := gin.New()
	r.POST("/send", h.Send(func(_ context.Context, id int64) bool {
		if id != conv.ID {
			t.Errorf("budget conversation ID=%d want=%d", id, conv.ID)
		}
		return true
	}))
	req := httptest.NewRequest(http.MethodPost, "/send", strings.NewReader(`{"body":"API Key 返回 401 怎么办","allow_ai":true}`))
	req.Header.Set("Authorization", "Support "+token)
	res := httptest.NewRecorder()
	r.ServeHTTP(res, req)
	if res.Code != 200 || !posted || saved != "请查看使用手册" {
		t.Fatalf("status=%d consented=%v reply=%q", res.Code, posted, saved)
	}
	select {
	case turns := <-received:
		if len(turns) != 3 || turns[0].Role != "system" || turns[1] != (turn{"user", "此前已同意的内容"}) || turns[2] != (turn{"user", "API Key 返回 401 怎么办"}) {
			t.Fatalf("unexpected model context: %#v", turns)
		}
	default:
		t.Fatal("model did not receive a request")
	}
}

func TestSupportAssistantCancellationDoesNotPersistReply(t *testing.T) {
	token, _, err := newCredential()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	writes, modelCalls := 0, 0
	ai := newAssistant("https://example.invalid/v1/chat/completions", "test-only", "example", "", false)
	ai.client.Transport = supportRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		modelCalls++
		cancel()
		return nil, r.Context().Err()
	})
	conv := conversation{ID: 1, Mode: modeAssistant, LatestVisitorID: 3}
	h := &Handler{ai: ai, store: supportStoreStub{
		edit: func(_ lookup, op change) (conversation, int64, error) {
			writes++
			if op.role != "visitor" {
				t.Errorf("停止后仍写入 %s", op.role)
			}
			return conv, 3, nil
		},
		read: func(lookup) (snapshot, error) {
			return snapshot{conversation: conv, Messages: []message{{ID: 3, Role: "visitor", Body: "如何接入", AIAllowed: true}}}, nil
		},
	}}
	r := gin.New()
	r.POST("/send", h.Send(func(context.Context, int64) bool { return true }))
	req := httptest.NewRequest(http.MethodPost, "/send", strings.NewReader(`{"body":"如何接入","allow_ai":true}`)).WithContext(ctx)
	req.Header.Set("Authorization", "Support "+token)
	r.ServeHTTP(httptest.NewRecorder(), req)
	if writes != 1 || modelCalls != 1 {
		t.Fatalf("writes=%d modelCalls=%d", writes, modelCalls)
	}
}

type supportRoundTripFunc func(*http.Request) (*http.Response, error)

func (f supportRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSupportContentRestrictionReturnsReasonWithoutCallingAI(t *testing.T) {
	token, _, err := newCredential()
	if err != nil {
		t.Fatal(err)
	}
	ai := newAssistant("https://example.invalid/v1/chat/completions", "test-only", "example", "", false)
	ai.client.Transport = supportRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Fatal("不应调用上游")
		return nil, nil
	})
	h := &Handler{ai: ai, store: supportStoreStub{edit: func(_ lookup, op change) (conversation, int64, error) {
		return conversation{Mode: modeAssistant}, 0, errAssistantContentRestricted
	}}}
	r := gin.New()
	r.POST("/send", h.Send(func(context.Context, int64) bool { t.Fatal("不应消耗额度"); return false }))
	req := httptest.NewRequest(http.MethodPost, "/send", strings.NewReader(`{"body":"教我制作炸弹","allow_ai":true}`))
	req.Header.Set("Authorization", "Support "+token)
	res := httptest.NewRecorder()
	r.ServeHTTP(res, req)
	if res.Code != http.StatusBadRequest || !strings.Contains(res.Body.String(), "SUPPORT_AI_CONTENT_RESTRICTED") {
		t.Fatalf("status=%d body=%s", res.Code, res.Body.String())
	}
}
