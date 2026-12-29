package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type balanceCenterHandlerServiceStub struct {
	balanceCenterAdminService
	desktopAfter    *int64
	filter          service.BalanceCenterListFilter
	liandongCurl    string
	automaticCount  int
	confirmedID     int64
	confirmedAmount *float64
	batchEdits      []service.BalanceCenterRechargeEdit
	batchCalls      int
}

func (s *balanceCenterHandlerServiceStub) ListDesktopAlerts(_ context.Context, after *int64) (*service.DesktopAlertPage, error) {
	s.desktopAfter = after
	return &service.DesktopAlertPage{Cursor: 7, Items: []service.MobileAlert{}}, nil
}

func TestBalanceCenterDesktopAlertsCursor(t *testing.T) {
	stub := &balanceCenterHandlerServiceStub{}
	h := &BalanceCenterHandler{service: stub}
	router := gin.New()
	router.GET("/desktop-alerts", h.DesktopAlerts)
	for _, query := range []string{"", "?after=0", "?after=5", "?after=-1", "?after=bad"} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/desktop-alerts"+query, nil))
		if query == "?after=-1" || query == "?after=bad" {
			require.Equal(t, http.StatusBadRequest, w.Code)
			continue
		}
		require.Equal(t, http.StatusOK, w.Code)
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		require.Contains(t, w.Body.String(), `"cursor":7`)
		if query == "" {
			require.Nil(t, stub.desktopAfter)
		} else {
			require.NotNil(t, stub.desktopAfter)
			require.Equal(t, query, "?after="+strconv.FormatInt(*stub.desktopAfter, 10))
		}
	}
}

func (s *balanceCenterHandlerServiceStub) ConfirmPendingRecharge(_ context.Context, id int64, amount *float64) error {
	s.confirmedID, s.confirmedAmount = id, amount
	return nil
}

func (s *balanceCenterHandlerServiceStub) ConfirmAllPendingRecharges(_ context.Context, edits []service.BalanceCenterRechargeEdit) (int64, error) {
	s.batchEdits = edits
	s.batchCalls++
	return 2, nil
}

func TestBalanceCenterHandlerRechargeReviewPassesEditedAmounts(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		path, body string
		status     int
		batch      bool
		amount     float64
	}{
		{path: "/5/confirm", body: `{"amount":200}`, status: http.StatusOK, amount: 200},
		{path: "/5/confirm", status: http.StatusOK},
		{path: "/5/confirm", body: `{"amount":"invalid"}`, status: http.StatusBadRequest},
		{path: "/confirm-all", body: `{"edits":[{"id":5,"amount":200}]}`, status: http.StatusOK, batch: true, amount: 200},
		{path: "/confirm-all", status: http.StatusOK, batch: true},
		{path: "/confirm-all", body: `{"edits":{}}`, status: http.StatusBadRequest, batch: true},
	} {
		stub := &balanceCenterHandlerServiceStub{}
		h := &BalanceCenterHandler{service: stub}
		router := gin.New()
		router.POST("/:id/confirm", h.ConfirmPendingRecharge)
		router.POST("/confirm-all", h.ConfirmAllPendingRecharges)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body)))
		require.Equal(t, tc.status, recorder.Code, "%s %s", tc.path, tc.body)
		switch {
		case tc.status != http.StatusOK:
			require.Zero(t, stub.batchCalls)
			require.Zero(t, stub.confirmedID)
		case tc.batch:
			require.Equal(t, 1, stub.batchCalls)
			if tc.amount > 0 {
				require.Equal(t, []service.BalanceCenterRechargeEdit{{ID: 5, Amount: tc.amount}}, stub.batchEdits)
			} else {
				require.Empty(t, stub.batchEdits)
			}
		default:
			require.Equal(t, int64(5), stub.confirmedID)
			if tc.amount > 0 {
				require.Equal(t, &tc.amount, stub.confirmedAmount)
			} else {
				require.Nil(t, stub.confirmedAmount)
			}
		}
	}
}

func (s *balanceCenterHandlerServiceStub) GetRechargeSummary(_ context.Context, filter service.BalanceCenterListFilter) (*service.BalanceCenterRechargeSummary, error) {
	s.filter = filter
	return &service.BalanceCenterRechargeSummary{Items: []service.BalanceCenterRechargeEvent{}, Sites: []service.BalanceCenterRechargeSiteSummary{}}, nil
}

func (s *balanceCenterHandlerServiceStub) ListSnapshots(_ context.Context, filter service.BalanceCenterListFilter) (*service.BalanceCenterPage[service.BalanceCenterSnapshot], error) {
	s.filter = filter
	return &service.BalanceCenterPage[service.BalanceCenterSnapshot]{Items: []service.BalanceCenterSnapshot{}, Page: filter.Page, PageSize: filter.PageSize}, nil
}

func (s *balanceCenterHandlerServiceStub) SaveLiandongSession(_ context.Context, rawCurl string) (*service.BalanceCenterLiandongSessionResult, error) {
	s.liandongCurl = rawCurl
	return &service.BalanceCenterLiandongSessionResult{Keywords: "13800000000"}, nil
}

func (s *balanceCenterHandlerServiceStub) SyncLiandong(context.Context) (*service.BalanceCenterLiandongSyncResult, error) {
	return &service.BalanceCenterLiandongSyncResult{Synced: 2}, nil
}

func (s *balanceCenterHandlerServiceStub) SyncAutomaticRecords(context.Context) (*service.BalanceCenterLiandongSyncResult, error) {
	return &service.BalanceCenterLiandongSyncResult{Synced: s.automaticCount}, nil
}

func TestBalanceCenterHandlerRejectsInvalidSnapshotTime(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/?start_time=invalid", nil)
	h := &BalanceCenterHandler{service: &balanceCenterHandlerServiceStub{}}

	h.Snapshots(c)

	require.Equal(t, http.StatusBadRequest, recorder.Code)
}

func TestBalanceCenterHandlerParsesSnapshotFilters(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/?page=2&page_size=50&site_id=3&account_id=7&status=ok", nil)
	stub := &balanceCenterHandlerServiceStub{}
	h := &BalanceCenterHandler{service: stub}

	h.Snapshots(c)

	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, int64(3), stub.filter.SiteID)
	require.Equal(t, int64(7), stub.filter.AccountID)
	require.Equal(t, "ok", stub.filter.Status)
}

func TestBalanceCenterHandlerParsesRechargeSummaryTimeFilters(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/?page=2&page_size=50&site_id=3&start_time=2026-08-01T00:00:00Z&end_time=2026-08-31T23:59:59Z", nil)
	stub := &balanceCenterHandlerServiceStub{}
	h := &BalanceCenterHandler{service: stub}

	h.RechargeSummary(c)

	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, 2, stub.filter.Page)
	require.Equal(t, 50, stub.filter.PageSize)
	require.Equal(t, int64(3), stub.filter.SiteID)
	require.Equal(t, "2026-08-01T00:00:00Z", stub.filter.StartTime.Format(time.RFC3339))
	require.Equal(t, "2026-08-31T23:59:59Z", stub.filter.EndTime.Format(time.RFC3339))
	require.Contains(t, recorder.Body.String(), `"total_amount":0`)
	require.Contains(t, recorder.Body.String(), `"sites":[]`)
}

func TestBalanceCenterHandlerRejectsInvalidRechargeSummaryTime(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/?start_time=invalid", nil)
	h := &BalanceCenterHandler{service: &balanceCenterHandlerServiceStub{}}

	h.RechargeSummary(c)

	require.Equal(t, http.StatusBadRequest, recorder.Code)
}

func TestBalanceCenterHandlerRejectsReversedRechargeSummaryTimeRange(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/?start_time=2026-08-02T00:00:00Z&end_time=2026-08-01T00:00:00Z", nil)
	h := &BalanceCenterHandler{service: &balanceCenterHandlerServiceStub{}}

	h.RechargeSummary(c)

	require.Equal(t, http.StatusBadRequest, recorder.Code)
	require.Contains(t, recorder.Body.String(), "开始时间不能晚于结束时间")
}

func TestBalanceCenterHandlerSavesLiandongSessionWithoutReturningCurl(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	payload, err := json.Marshal(map[string]string{"curl": "curl-sensitive"})
	require.NoError(t, err)
	c.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(payload))
	c.Request.Header.Set("Content-Type", "application/json")
	stub := &balanceCenterHandlerServiceStub{}
	h := &BalanceCenterHandler{service: stub}

	h.SaveLiandongSession(c)

	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, "curl-sensitive", stub.liandongCurl)
	require.NotContains(t, recorder.Body.String(), "curl-sensitive")
	require.Contains(t, recorder.Body.String(), "13800000000")
}

func TestBalanceCenterHandlerSyncsAutomaticRecords(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
	h := &BalanceCenterHandler{service: &balanceCenterHandlerServiceStub{automaticCount: 5}}

	h.SyncAutomaticRecords(c)

	require.Equal(t, http.StatusOK, recorder.Code)
	require.Contains(t, recorder.Body.String(), `"synced":5`)
}
