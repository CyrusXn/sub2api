package support

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

type supportStoreStub struct {
	store
	read func(lookup) (snapshot, error)
	edit func(lookup, change) (conversation, int64, error)
}

func (s supportStoreStub) detail(_ context.Context, key lookup) (snapshot, error) {
	return s.read(key)
}

func (s supportStoreStub) write(_ context.Context, key lookup, op change) (conversation, int64, error) {
	return s.edit(key, op)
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
		return snapshot{conversation: conversation{ID: 2, Contact: contact}}, nil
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
	}
}

func TestSupportWithoutConsentOrDuringHandoffDoesNotCallModel(t *testing.T) {
	token, _, err := newCredential()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, mode, json string }{
		{"未明确同意", modeAssistant, `{"body":"如何接入"}`},
		{"已转人工", modeHuman, `{"body":"如何接入","allow_ai":true}`},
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
			r.POST("/send", h.Send(func(context.Context) bool {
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
				posted = op.aiAllowed && op.body == "如何接入"
			}
			return conv, 3, nil
		},
		read: func(lookup) (snapshot, error) {
			return snapshot{conversation: conv, Messages: []message{
				{ID: 1, Role: "visitor", Body: "private-no-consent"},
				{ID: 2, Role: "visitor", Body: "此前已同意的内容", AIAllowed: true},
				{ID: 3, Role: "visitor", Body: "如何接入", AIAllowed: true},
			}}, nil
		},
	}}
	r := gin.New()
	r.POST("/send", h.Send(func(context.Context) bool { return true }))
	req := httptest.NewRequest(http.MethodPost, "/send", strings.NewReader(`{"body":"如何接入","allow_ai":true}`))
	req.Header.Set("Authorization", "Support "+token)
	res := httptest.NewRecorder()
	r.ServeHTTP(res, req)
	if res.Code != 200 || !posted || saved != "请查看使用手册" {
		t.Fatalf("status=%d consented=%v reply=%q", res.Code, posted, saved)
	}
	select {
	case turns := <-received:
		if len(turns) != 3 || turns[0].Role != "system" || turns[1] != (turn{"user", "此前已同意的内容"}) || turns[2] != (turn{"user", "如何接入"}) {
			t.Fatalf("unexpected model context: %#v", turns)
		}
	default:
		t.Fatal("model did not receive a request")
	}
}
