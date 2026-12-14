package handler

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type qualityRepoStub struct {
	terminal       chan string
	created        int
	runs           []service.ModelQualityRun
	createError    error
	createdRun     *service.ModelQualityRun
	updatedID      int64
	updatedUserID  int64
	updatedStatus  string
	updatedContent string
	updatedMessage string
	listedGroup    string
	listedModel    string
	listedUser     string
	listedAdmin    bool
	deletedID      int64
	deleteError    error
	batchIDs       []int64
	batchDeleted   int64
	batchError     error
}

func (r *qualityRepoStub) Delete(_ context.Context, id int64) error {
	r.deletedID = id
	return r.deleteError
}

func (r *qualityRepoStub) BatchDelete(_ context.Context, ids []int64) (int64, error) {
	r.batchIDs = append([]int64(nil), ids...)
	return r.batchDeleted, r.batchError
}

func TestModelQualityBatchDeleteRequiresAdminAndValidIDs(t *testing.T) {
	for _, role := range []string{service.RoleUser, service.RoleAdmin} {
		repo := &qualityRepoStub{batchDeleted: 2}
		c, w := qualityContext("POST", "/model-quality/batch-delete", `{"ids":[17,18,17]}`, role)
		(&ModelQualityHandler{service: service.NewModelQualityService(repo)}).BatchDelete(c)
		if role == service.RoleAdmin {
			require.Equal(t, http.StatusOK, w.Code)
			require.Equal(t, []int64{17, 18}, repo.batchIDs)
			require.Contains(t, w.Body.String(), `"deleted":2`)
		} else {
			require.Equal(t, http.StatusForbidden, w.Code)
			require.Empty(t, repo.batchIDs)
		}
	}
	for _, body := range []string{`{"ids":[]}`, `{"ids":[0]}`, `{"ids":[` + strings.TrimSuffix(strings.Repeat("1,", 101), ",") + `]}`} {
		repo := &qualityRepoStub{}
		c, w := qualityContext("POST", "/model-quality/batch-delete", body, service.RoleAdmin)
		(&ModelQualityHandler{service: service.NewModelQualityService(repo)}).BatchDelete(c)
		require.Equal(t, http.StatusBadRequest, w.Code)
		require.Empty(t, repo.batchIDs)
	}
}

func TestModelQualityDeleteRequiresAuthenticatedAdmin(t *testing.T) {
	for _, role := range []string{service.RoleUser, service.RoleAdmin} {
		t.Run(role, func(t *testing.T) {
			repo := &qualityRepoStub{}
			h := &ModelQualityHandler{service: service.NewModelQualityService(repo)}
			c, w := qualityContext("DELETE", "/model-quality/17?admin=true", "", role)
			c.Params = gin.Params{{Key: "id", Value: "17"}}
			h.Delete(c)
			if role == service.RoleAdmin {
				require.Equal(t, http.StatusOK, w.Code)
				require.EqualValues(t, 17, repo.deletedID)
			} else {
				require.Equal(t, http.StatusForbidden, w.Code)
				require.Zero(t, repo.deletedID)
			}
		})
	}
	c, w := qualityContext("DELETE", "/model-quality/17", "", service.RoleAdmin)
	c.Set(string(middleware.ContextKeyUser), nil)
	(&ModelQualityHandler{}).Delete(c)
	require.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestModelQualityDeleteValidatesIDAndReportsFailures(t *testing.T) {
	for _, tc := range []struct {
		id   string
		err  error
		code int
	}{
		{"0", nil, http.StatusBadRequest},
		{"invalid", nil, http.StatusBadRequest},
		{"17", service.ErrModelQualityNotFound, http.StatusNotFound},
		{"17", errors.New("private database details"), http.StatusInternalServerError},
	} {
		repo := &qualityRepoStub{deleteError: tc.err}
		c, w := qualityContext("DELETE", "/model-quality/"+tc.id, "", service.RoleAdmin)
		c.Params = gin.Params{{Key: "id", Value: tc.id}}
		(&ModelQualityHandler{service: service.NewModelQualityService(repo)}).Delete(c)
		require.Equal(t, tc.code, w.Code)
		require.NotContains(t, w.Body.String(), "private database details")
		if tc.code == http.StatusBadRequest {
			require.Zero(t, repo.deletedID)
		}
	}
}

func (r *qualityRepoStub) Update(_ context.Context, id, userID int64, status, content, requestID string) error {
	r.updatedID, r.updatedUserID, r.updatedStatus, r.updatedContent = id, userID, status, content
	if r.terminal != nil && status != "running" {
		r.terminal <- status + ":" + content
	}
	return nil
}
func (r *qualityRepoStub) UpdateBackground(ctx context.Context, id, userID int64, status, content, message string) error {
	r.updatedMessage = message
	return r.Update(ctx, id, userID, status, content, "")
}

func TestModelQualitySubmitSurvivesPageDisconnect(t *testing.T) {
	groupID := int64(2)
	repo := &qualityRepoStub{terminal: make(chan string, 1)}
	key := &service.APIKey{ID: 2, UserID: 12, Key: "test-only-key", Status: service.StatusActive, GroupID: &groupID, Group: &service.Group{ID: 2, Name: "测试分组"}}
	h := &ModelQualityHandler{service: service.NewModelQualityService(repo), keys: qualityKeyStub{key}}
	t.Cleanup(h.service.Stop)
	clientCanceled := make(chan struct{})
	type gatewayRequest struct{ path, auth, body, ip, requestID string }
	requests := make(chan gatewayRequest, 1)
	gateway := gin.New()
	require.NoError(t, gateway.SetTrustedProxies(nil))
	gateway.POST("/v1/chat/completions", middleware.ClientRequestID(), func(c *gin.Context) {
		<-clientCanceled
		r, w := c.Request, c.Writer
		var body strings.Builder
		_, _ = io.Copy(&body, r.Body)
		requestID, _ := r.Context().Value(ctxkey.ClientRequestID).(string)
		requests <- gatewayRequest{r.URL.Path, r.Header.Get("Authorization"), body.String(), middleware.SecurityClientIP(c), requestID}
		if r.Context().Err() == nil {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"答复\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			w.Flush()
		}
	})
	h.SetGateway(gateway)
	c, w := qualityContext("POST", "/model-quality/runs", `{"api_key_id":2,"model":"gpt-test","theme":"candy"}`, service.RoleUser)
	c.Request.RemoteAddr = "203.0.113.5:1234"
	ctx, cancel := context.WithCancel(c.Request.Context())
	defer cancel()
	c.Request = c.Request.WithContext(ctx)
	h.Submit(c)
	cancel()
	close(clientCanceled)
	require.Equal(t, http.StatusAccepted, w.Code)
	require.Contains(t, w.Body.String(), `"status":"running"`)
	require.NotContains(t, w.Body.String(), key.Key)
	select {
	case result := <-repo.terminal:
		require.Equal(t, "completed:答复", result)
	case <-time.After(3 * time.Second):
		t.Fatal("后台任务没有保存终态")
	}
	request := <-requests
	require.Equal(t, "/v1/chat/completions", request.path)
	require.Equal(t, "Bearer "+key.Key, request.auth)
	require.Equal(t, "203.0.113.5", request.ip)
	require.NotEmpty(t, repo.createdRun.RequestID)
	require.Equal(t, repo.createdRun.RequestID, request.requestID)
	require.Contains(t, request.body, "五角星形")
	require.NotContains(t, request.body, "tool_choice")
	require.NotContains(t, request.body, "max_tokens")
}

func TestModelQualitySubmitRejectsConcurrentRunAndPersistsShutdown(t *testing.T) {
	repo := &qualityRepoStub{terminal: make(chan string, 1)}
	svc := service.NewModelQualityService(repo)
	t.Cleanup(svc.Stop)
	started := make(chan struct{})
	generate := func(ctx context.Context, _ string, _ func(string) error) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}
	run := service.ModelQualityRun{UserID: 12, Theme: "candy"}
	repo.createError = errors.New("测试写入失败")
	require.ErrorIs(t, svc.Submit(context.Background(), &run, generate), repo.createError)
	repo.createError = nil
	require.NoError(t, svc.Submit(context.Background(), &run, generate))
	<-started
	other := service.ModelQualityRun{UserID: 12, Theme: "pelican"}
	require.ErrorIs(t, svc.Submit(context.Background(), &other, generate), service.ErrModelQualityBusy)
	svc.Stop()
	require.Equal(t, "failed:", <-repo.terminal)
	require.Contains(t, repo.updatedMessage, "服务停止")
	require.ErrorIs(t, svc.Submit(context.Background(), &other, generate), service.ErrModelQualityBusy)
}

func TestModelQualityBackgroundGatewayResponses(t *testing.T) {
	const html = "<html><body><svg></svg></body></html>"
	for _, tc := range []struct {
		name, model, theme, format, payload, terminal, message string
		status                                                 int
	}{
		{"Claude 鹈鹕", "claude-test", "pelican", "text/event-stream", "data: {\"choices\":[{\"delta\":{\"content\":\"前言\\n```html\\n" + html + "\\n```\"},\"finish_reason\":\"stop\"}]}\n\n", "completed:" + html, "", 200},
		{"Claude 鹈鹕达到输出上限", "claude-test", "pelican", "text/event-stream", "data: {\"choices\":[{\"delta\":{\"content\":\"" + html + "\"},\"finish_reason\":\"length\"}]}\n\ndata: [DONE]\n\n", "failed:" + html, "输出上限", 200},
		{"Gemini 流", "gemini-test", "candy", "text/event-stream", "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"不显示\",\"thought\":true},{\"text\":\"答复\"}]},\"finishReason\":\"STOP\"}]}\n\n", "completed:答复", "", 200},
		{"Gemini 达到输出上限", "gemini-test", "candy", "text/event-stream", "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"部分回答\"}]},\"finishReason\":\"MAX_TOKENS\"}]}\n\n", "failed:部分回答", "输出上限", 200},
		{"Gemini JSON", "gemini-test", "candy", "application/json", `{"candidates":[{"content":{"parts":[{"text":"答复"}]},"finishReason":"STOP"}]}`, "completed:答复", "", 200},
		{"HTTP 502", "gpt-test", "candy", "application/json", `{"error":{"message":"secret-detail"}}`, "failed:", "HTTP 502", 502},
		{"占位后流内报错", "gpt-test", "candy", "text/event-stream", "data: {\"choices\":[{\"delta\":{\"content\":\" \"}}]}\n\ndata: {\"error\":{\"message\":\"secret-detail\"}}\n\n", "failed:", "生成过程中报错", 200},
		{"缺少结束帧", "gpt-test", "candy", "text/event-stream", "data: {\"choices\":[{\"delta\":{\"content\":\"部分回答\"}}]}\n\n", "failed:部分回答", "未完整结束", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &qualityRepoStub{terminal: make(chan string, 2)}
			svc := service.NewModelQualityService(repo)
			t.Cleanup(svc.Stop)
			requests := make(chan *http.Request, 2)
			h := &ModelQualityHandler{service: svc}
			h.SetGateway(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests <- r
				w.Header().Set("Content-Type", tc.format)
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.payload)
			}))
			run := service.ModelQualityRun{UserID: 12, Model: tc.model, Theme: tc.theme, Prompt: "测试提示词"}
			require.NoError(t, svc.Submit(context.Background(), &run, h.backgroundGeneration(run, "test-only-key", "203.0.113.5")))
			select {
			case result := <-repo.terminal:
				require.Equal(t, tc.terminal, result)
			case <-time.After(3 * time.Second):
				t.Fatal("后台任务没有保存终态")
			}
			require.Contains(t, repo.updatedMessage, tc.message)
			require.NotContains(t, repo.updatedMessage, "secret-detail")
			svc.Stop()
			require.Len(t, requests, 1)
			request := <-requests
			body, err := io.ReadAll(request.Body)
			require.NoError(t, err)
			if strings.HasPrefix(tc.model, "gemini-") {
				require.Equal(t, "/v1beta/models/gemini-test:streamGenerateContent?alt=sse", request.URL.RequestURI())
				require.Equal(t, "test-only-key", request.Header.Get("x-goog-api-key"))
				require.JSONEq(t, `{"contents":[{"role":"user","parts":[{"text":"测试提示词"}]}]}`, string(body))
			} else {
				require.Equal(t, "/v1/chat/completions", request.URL.Path)
				require.JSONEq(t, `{"model":"`+tc.model+`","stream":true,"messages":[{"role":"user","content":"测试提示词"}]}`, string(body))
			}
		})
	}
}

func TestModelQualityCreateStartsSharedRecordBeforeGeneration(t *testing.T) {
	groupID := int64(2)
	repo := &qualityRepoStub{}
	h := &ModelQualityHandler{service: service.NewModelQualityService(repo), keys: qualityKeyStub{&service.APIKey{ID: 2, UserID: 12, Status: service.StatusActive, GroupID: &groupID, Group: &service.Group{ID: 2, Name: "测试分组"}, User: &service.User{Email: "admin@example.com"}}}}
	c, w := qualityContext("POST", "/model-quality", `{"api_key_id":2,"model":"gpt-test","theme":"candy","content":"","status":"running"}`, service.RoleUser)
	h.Create(c)
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "running", repo.createdRun.Status)
	require.Contains(t, w.Body.String(), "ad***@example.com")
	require.NotContains(t, w.Body.String(), "admin@example.com")
}

func TestModelQualityOfficialCreateRequiresAdminAndUsesFixedPrompt(t *testing.T) {
	groupID := int64(2)
	for _, role := range []string{service.RoleUser, service.RoleAdmin} {
		repo := &qualityRepoStub{}
		key := &service.APIKey{ID: 2, UserID: 12, Status: service.StatusActive, GroupID: &groupID, Group: &service.Group{ID: 2, Name: "官key分组"}}
		if role == service.RoleAdmin {
			key.User = &service.User{Email: "admin@example.com", Role: service.RoleAdmin, Status: service.StatusActive}
		}
		h := &ModelQualityHandler{service: service.NewModelQualityService(repo), keys: qualityKeyStub{key}}
		c, w := qualityContext("POST", "/model-quality", `{"api_key_id":2,"model":"gpt-test","theme":"official","content":"","status":"running"}`, role)
		h.Create(c)
		if role == service.RoleAdmin {
			require.Equal(t, http.StatusOK, w.Code)
			require.Equal(t, "official", repo.createdRun.Theme)
			require.Equal(t, "hi", repo.createdRun.Prompt)
		} else {
			require.Equal(t, http.StatusForbidden, w.Code)
			require.Zero(t, repo.created)
		}
	}
}

func TestModelQualityProgressUsesAuthenticatedOwner(t *testing.T) {
	repo := &qualityRepoStub{}
	h := &ModelQualityHandler{service: service.NewModelQualityService(repo)}
	c, w := qualityContext("PATCH", "/model-quality/17", `{"status":"running","content":"回答第一段","request_id":"req-1","user_id":99}`, service.RoleAdmin)
	c.Params = gin.Params{{Key: "id", Value: "17"}}
	h.Update(c)
	require.Equal(t, http.StatusOK, w.Code)
	require.EqualValues(t, 17, repo.updatedID)
	require.EqualValues(t, 12, repo.updatedUserID)
	require.Equal(t, "回答第一段", repo.updatedContent)
}

func TestModelQualityOfficialConfigurationRequiresAdmin(t *testing.T) {
	h := &ModelQualityHandler{}
	c, w := qualityContext("PUT", "/model-quality/official", `{"enabled":true,"api_key_id":3,"model":"gpt-test"}`, service.RoleUser)
	h.ConfigureOfficial(c)
	require.Equal(t, http.StatusForbidden, w.Code)
	c, w = qualityContext("GET", "/model-quality/official", "", service.RoleUser)
	h.OfficialStatus(c)
	require.Equal(t, http.StatusForbidden, w.Code)
}

func (r *qualityRepoStub) Create(_ context.Context, run *service.ModelQualityRun) error {
	r.created++
	run.ID = 17
	r.createdRun = run
	return r.createError
}
func (r *qualityRepoStub) List(_ context.Context, _ int, _, _, group, model string, user service.ModelQualityUserFilter) ([]service.ModelQualityRun, int64, error) {
	r.listedGroup, r.listedModel = group, model
	r.listedUser, r.listedAdmin = user.Search, user.Admin
	return append([]service.ModelQualityRun(nil), r.runs...), int64(len(r.runs)), nil
}
func (r *qualityRepoStub) FilterOptions(context.Context, string, bool) (service.ModelQualityFilterOptions, error) {
	return service.ModelQualityFilterOptions{Groups: []string{"共享分组"}, Models: []string{"shared-model"}}, nil
}

type qualityKeyStub struct{ key *service.APIKey }

func (s qualityKeyStub) GetByID(context.Context, int64) (*service.APIKey, error) { return s.key, nil }
func qualityContext(method, path, body, role string) (*gin.Context, *httptest.ResponseRecorder) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(method, path, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 12})
	c.Set(string(middleware.ContextKeyUserRole), role)
	return c, recorder
}
func TestModelQualityHandlerSharedListPrivacy(t *testing.T) {
	repo := &qualityRepoStub{runs: []service.ModelQualityRun{{UserID: 99, Author: "private@example.com", AccountID: 7, AccountName: "私有账号", Model: "gpt-test"}}}
	h := &ModelQualityHandler{service: service.NewModelQualityService(repo)}
	for _, admin := range []bool{false, true} {
		role := service.RoleUser
		if admin {
			role = service.RoleAdmin
		}
		c, w := qualityContext("GET", "/model-quality?admin=true", "", role)
		h.List(c)
		require.Equal(t, 200, w.Code)
		require.Contains(t, w.Body.String(), "gpt-test")
		require.NotContains(t, w.Body.String(), "private@example.com")
		require.NotContains(t, w.Body.String(), "user_id")
		if admin {
			require.Contains(t, w.Body.String(), "私有账号")
		} else {
			require.NotContains(t, w.Body.String(), "account")
		}
	}
}
func TestModelQualityHandlerRejectsOtherUsersKeys(t *testing.T) {
	repo := &qualityRepoStub{}
	h := &ModelQualityHandler{service: service.NewModelQualityService(repo), keys: qualityKeyStub{&service.APIKey{UserID: 99}}}
	c, w := qualityContext("POST", "/model-quality", `{"api_key_id":2,"model":"gpt-test","theme":"candy","content":"answer","status":"completed"}`, service.RoleAdmin)
	h.Create(c)
	require.Equal(t, 403, w.Code)
	require.Zero(t, repo.created)
}
func TestModelQualityListRejectsInvalidFilters(t *testing.T) {
	h := &ModelQualityHandler{service: service.NewModelQualityService(&qualityRepoStub{})}
	for _, query := range []string{"page=-1", "theme=other", "status=other", "user=" + strings.Repeat("x", 201)} {
		c, w := qualityContext("GET", "/?"+query, "", service.RoleUser)
		h.List(c)
		require.Equal(t, 400, w.Code)
	}
}

func TestModelQualityListUserSearchUsesAuthenticatedRole(t *testing.T) {
	for _, role := range []string{service.RoleUser, service.RoleAdmin} {
		repo := &qualityRepoStub{}
		h := &ModelQualityHandler{service: service.NewModelQualityService(repo)}
		c, w := qualityContext("GET", "/model-quality?user=%20Ad%2A%2A%2A%40example.com%20&admin=true", "", role)
		h.List(c)
		require.Equal(t, http.StatusOK, w.Code)
		require.Equal(t, "Ad***@example.com", repo.listedUser)
		require.Equal(t, role == service.RoleAdmin, repo.listedAdmin)
	}
}

func TestModelQualityListForwardsGroupAndModelAndReturnsSharedOptions(t *testing.T) {
	repo := &qualityRepoStub{}
	h := &ModelQualityHandler{service: service.NewModelQualityService(repo)}
	c, w := qualityContext("GET", "/model-quality?theme=candy&group=shared&model=gpt-test", "", service.RoleUser)
	h.List(c)
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "shared", repo.listedGroup)
	require.Equal(t, "gpt-test", repo.listedModel)
	require.Contains(t, w.Body.String(), "shared-model")
	require.Contains(t, w.Body.String(), "共享分组")
}

func TestModelQualityOfficialListRequiresAdmin(t *testing.T) {
	for _, role := range []string{service.RoleUser, service.RoleAdmin} {
		repo := &qualityRepoStub{}
		h := &ModelQualityHandler{service: service.NewModelQualityService(repo)}
		c, w := qualityContext("GET", "/model-quality?theme=official", "", role)
		h.List(c)
		if role == service.RoleAdmin {
			require.Equal(t, http.StatusOK, w.Code)
		} else {
			require.Equal(t, http.StatusForbidden, w.Code)
		}
	}
}

func TestModelQualityCreatePersistsCompletedChatAnswer(t *testing.T) {
	groupID := int64(2)
	repo := &qualityRepoStub{}
	h := &ModelQualityHandler{service: service.NewModelQualityService(repo), keys: qualityKeyStub{&service.APIKey{ID: 2, UserID: 12, Status: service.StatusActive, Key: "test-only", GroupID: &groupID, Group: &service.Group{ID: 2, Name: "测试分组"}}}}
	c, w := qualityContext("POST", "/model-quality", `{"api_key_id":2,"model":"gpt-test","theme":"candy","content":"模型回答 28 个","status":"completed","request_id":"req-1"}`, service.RoleUser)
	h.Create(c)
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, service.ModelQualityCandyPrompt, repo.createdRun.Prompt)
	require.Equal(t, "模型回答 28 个", repo.createdRun.Content)
	require.Equal(t, "req-1", repo.createdRun.RequestID)
	require.Equal(t, "completed", repo.createdRun.Status)
}
