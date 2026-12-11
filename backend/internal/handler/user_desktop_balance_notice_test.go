//go:build unit

package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type desktopBalanceReaderFunc func(context.Context, int64) (service.DesktopBalanceNotice, error)

func (f desktopBalanceReaderFunc) GetDesktopBalanceNotice(ctx context.Context, id int64) (service.DesktopBalanceNotice, error) {
	return f(ctx, id)
}

func TestDesktopBalanceNoticeReadsOnlyAuthenticatedUser(t *testing.T) {
	var usersRead []int64
	h := &UserHandler{desktopBalanceReader: desktopBalanceReaderFunc(func(_ context.Context, id int64) (service.DesktopBalanceNotice, error) {
		usersRead = append(usersRead, id)
		return service.DesktopBalanceNotice{Stage: 3, Epoch: "test", Rejections: 50}, nil
	})}
	for _, authenticated := range []bool{false, true} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/user/desktop-balance-notice?user_id=99", nil)
		if authenticated {
			c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 42})
		}
		h.GetDesktopBalanceNotice(c)
		if !authenticated {
			require.Equal(t, http.StatusUnauthorized, w.Code)
			require.Empty(t, usersRead)
			continue
		}
		require.Equal(t, http.StatusOK, w.Code)
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		require.JSONEq(t, `{"code":0,"message":"success","data":{"stage":3,"epoch":"test","rejections":50}}`, w.Body.String())
	}
	require.Equal(t, []int64{42}, usersRead)
}
