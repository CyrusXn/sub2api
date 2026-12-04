package admin

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

type batchResetAdminService struct {
	*stubAdminService
	mu      sync.Mutex
	cleared map[int64]bool
	enabled []int64
}

func (s *batchResetAdminService) ClearAccountError(_ context.Context, id int64) (*service.Account, error) {
	if id == 2 {
		return nil, errors.New("reset failed")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cleared[id] = true
	return &service.Account{ID: id}, nil
}

func (s *batchResetAdminService) SetAccountSchedulable(_ context.Context, id int64, enable bool) (*service.Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !enable || !s.cleared[id] {
		return nil, errors.New("enable before reset")
	}
	if id == 3 {
		return nil, errors.New("enable failed")
	}
	s.enabled = append(s.enabled, id)
	return &service.Account{ID: id, Status: service.StatusActive, Schedulable: true}, nil
}

func TestAccountHandlerBatchResetAlsoEnablesScheduling(t *testing.T) {
	svc := &batchResetAdminService{stubAdminService: newStubAdminService(), cleared: map[int64]bool{}}
	handler := NewAccountHandler(svc, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	router := gin.New()
	router.POST("/batch-clear-error", handler.BatchClearError)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/batch-clear-error", strings.NewReader(`{"account_ids":[1,2,3]}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"success":1`)
	require.Contains(t, rec.Body.String(), `"failed":2`)
	require.Contains(t, rec.Body.String(), "reset failed")
	require.Contains(t, rec.Body.String(), "enable failed")
	require.Equal(t, []int64{1}, svc.enabled)
}
