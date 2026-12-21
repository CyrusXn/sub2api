package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type failoverDetailRepo struct {
	service.OpsRepository
	detail *service.OpsErrorLogDetail
}

func (r *failoverDetailRepo) GetErrorLogByID(context.Context, int64) (*service.OpsErrorLogDetail, error) {
	return r.detail, nil
}

func (r *failoverDetailRepo) ListErrorLogs(context.Context, *service.OpsErrorLogFilter) (*service.OpsErrorLogList, error) {
	return &service.OpsErrorLogList{Errors: []*service.OpsErrorLog{&r.detail.OpsErrorLog}, Total: 1, Page: 1, PageSize: 10}, nil
}

func TestFailoverDiagnosticsOnlyOnAdminSingleDetail(t *testing.T) {
	repo := &failoverDetailRepo{detail: &service.OpsErrorLogDetail{
		OpsErrorLog:         service.OpsErrorLog{ID: 7, RequestID: "request-7"},
		FailoverDiagnostics: `{"request":{"input":"admin-only-context"}}`,
	}}
	h := NewOpsHandler(service.NewOpsService(repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil))
	role, method := service.RoleAdmin, service.AuditAuthMethodJWT
	call := func(handler gin.HandlerFunc) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/?include_detail=true", nil)
		c.Set(string(middleware.ContextKeyUserRole), role)
		c.Set("auth_method", method)
		c.Params = gin.Params{{Key: "id", Value: "7"}}
		handler(c)
		require.Equal(t, http.StatusOK, rec.Code)
		return rec
	}
	linked := call(h.ListRequestErrorUpstreamErrors)
	require.Contains(t, linked.Body.String(), "request-7")
	require.NotContains(t, linked.Body.String(), "admin-only-context")
	single := call(h.GetErrorLogByID)
	require.Equal(t, "private, no-store", single.Header().Get("Cache-Control"))
	require.Equal(t, repo.detail.FailoverDiagnostics, gjson.Get(single.Body.String(), "data.failover_diagnostics").String())
	require.Equal(t, int64(7), gjson.Get(single.Body.String(), "data.id").Int())
	method = service.AuditAuthMethodAdminAPIKey
	require.NotContains(t, call(h.GetErrorLogByID).Body.String(), "admin-only-context")
	role, method = service.RoleUser, service.AuditAuthMethodJWT
	require.NotContains(t, call(h.GetErrorLogByID).Body.String(), "admin-only-context")
	role = service.RoleAdmin
	repo.detail.FailoverDiagnostics = ""
	require.NotContains(t, call(h.GetErrorLogByID).Body.String(), "failover_diagnostics")
}
