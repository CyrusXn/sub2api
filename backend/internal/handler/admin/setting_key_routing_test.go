package admin

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type routingSettingRepo struct{ settingHandlerRepoStub }

func (r *routingSettingRepo) Set(ctx context.Context, key, value string) error {
	return r.SetMultiple(ctx, map[string]string{key: value})
}

func TestKeyRoutingAdminSwitch(t *testing.T) {
	repo := &routingSettingRepo{}
	h := &SettingHandler{settingService: service.NewSettingService(repo, nil)}
	r := gin.New()
	r.PUT("/", h.UpdateKeyRoutingSettings)
	r.GET("/", h.GetKeyRoutingSettings)
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`{}`, 400}, {`{"enabled":null}`, 400}, {`{"enabled":"false"}`, 400},
		{`{"enabled":false}`, 200}, {`{"enabled":true}`, 200},
	} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("PUT", "/", strings.NewReader(tc.body)))
		require.Equal(t, tc.status, w.Code, tc.body)
		if tc.status == 400 {
			require.Nil(t, repo.lastUpdates)
			continue
		}
		read := httptest.NewRecorder()
		r.ServeHTTP(read, httptest.NewRequest("GET", "/", nil))
		require.Equal(t, 200, read.Code)
		require.Contains(t, read.Body.String(), tc.body)
	}
}
