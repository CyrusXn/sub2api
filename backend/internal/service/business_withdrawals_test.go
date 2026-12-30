//go:build unit

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSyncBusinessWithdrawalsLogsInBeforeFetchingPaidEntries(t *testing.T) {
	loginCompleted := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/auth/login":
			require.Equal(t, http.MethodPost, r.Method)
			var body map[string]string
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			require.Equal(t, "merchant@example.test", body["email"])
			require.Equal(t, "test-password", body["password"])
			loginCompleted = true
			http.SetCookie(w, &http.Cookie{Name: "server_session_66e4c026", Value: "fresh-session"})
			fmt.Fprint(w, `{"code":0,"data":{"access_token":"fresh-token","expires_in":3600}}`)
		case "/api/v1/merchant/withdrawals":
			require.True(t, loginCompleted, "提现查询必须在登录成功后执行")
			require.Equal(t, "Bearer fresh-token", r.Header.Get("Authorization"))
			cookie, err := r.Cookie("server_session_66e4c026")
			require.NoError(t, err)
			require.Equal(t, "fresh-session", cookie.Value)
			fmt.Fprint(w, `{"code":0,"data":{"pages":1,"items":[{"id":7,"merchant_id":26,"status":"paid","amount":"800.000000","created_at":"2026-12-04T10:00:00+08:00"}]}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	path := filepath.Join(t.TempDir(), "credentials.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"email":"merchant@example.test","password":"test-password"}`), 0600))
	creds, err := readWithdrawalCredentials(path)
	require.NoError(t, err)
	var stored []BusinessWithdrawal
	err = syncBusinessWithdrawalsWithEndpoints(context.Background(), server.Client(), server.URL+"/api/v1/auth/login", server.URL+"/api/v1/merchant/withdrawals", func(_ context.Context, entries []BusinessWithdrawal) error {
		stored = append(stored, entries...)
		return nil
	}, creds)
	require.NoError(t, err)
	require.Len(t, stored, 1)
	require.Equal(t, int64(7), stored[0].ID)
	require.Equal(t, "800.000000", stored[0].Amount)
}

func TestSyncBusinessWithdrawalsStopsWhenLoginRequiresTwoFactor(t *testing.T) {
	withdrawalCalled := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/auth/login" {
			fmt.Fprint(w, `{"code":0,"data":{"requires_2fa":true,"temp_token":"temporary"}}`)
			return
		}
		withdrawalCalled = true
		http.Error(w, "unexpected", http.StatusInternalServerError)
	}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "credentials.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"email":"merchant@example.test","password":"test-password"}`), 0600))
	creds, err := readWithdrawalCredentials(path)
	require.NoError(t, err)
	stored := false
	err = syncBusinessWithdrawalsWithEndpoints(context.Background(), server.Client(), server.URL+"/api/v1/auth/login", server.URL+"/api/v1/merchant/withdrawals", func(context.Context, []BusinessWithdrawal) error {
		stored = true
		return nil
	}, creds)
	require.ErrorIs(t, err, errWithdrawalAuth)
	require.False(t, withdrawalCalled)
	require.False(t, stored)
	require.NotContains(t, err.Error(), "temporary")
}

func TestBusinessWithdrawalSyncDayUsesShanghaiDateAndSkipsAlreadySyncedDay(t *testing.T) {
	now := time.Date(2026, 12, 4, 0, 5, 0, 0, time.FixedZone("UTC-7", -7*3600))
	require.Equal(t, "2026-12-04", businessWithdrawalSyncDay(now))
	require.False(t, shouldSyncBusinessWithdrawals("2026-12-04", now))
	require.True(t, shouldSyncBusinessWithdrawals("2026-12-03", now))
}

func TestBusinessWithdrawalLoginSharesSitePause(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; w.WriteHeader(http.StatusForbidden) }))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "merchant.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"email":"merchant@example.test","password":"test-password"}`), 0600))
	host := mustUpstreamHost(merchantLoginURL)
	repo := &upstreamSiteCredentialRepoStub{credentials: map[string]*UpstreamSiteCredential{host: {Host: host}}}
	s := &DashboardAggregationService{siteCredentials: repo}
	for range 2 {
		require.ErrorIs(t, s.syncBusinessWithdrawals(context.Background(), server.Client(), nil, path, server.URL, server.URL), errWithdrawalAuth)
	}
	require.Equal(t, 1, calls)
	require.Len(t, repo.notices, 1)
	require.Contains(t, repo.notices[0], "403")
	require.Equal(t, "paused", repo.credentials[host].LoginGuard)
	delete(repo.credentials, host)
	require.ErrorIs(t, s.syncBusinessWithdrawals(context.Background(), server.Client(), nil, path, server.URL, server.URL), errWithdrawalConfig)
	require.Equal(t, 1, calls)
}

func TestBusinessWithdrawalsClassifiesAuthenticationFailure(t *testing.T) {
	for _, tt := range []struct {
		status int
		body   string
		auth   bool
	}{
		{http.StatusUnauthorized, "", true},
		{http.StatusForbidden, "", true},
		{http.StatusOK, `{"code":401,"message":"不要返回这段上游内容"}`, true},
		{http.StatusServiceUnavailable, "", false},
		{http.StatusOK, `{"code":0}`, false},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tt.status)
			fmt.Fprint(w, tt.body)
		}))
		_, err := fetchBusinessWithdrawals(context.Background(), srv.Client(), srv.URL, withdrawalCredentials{Token: "test"})
		srv.Close()
		require.Error(t, err)
		if tt.auth {
			require.ErrorIs(t, err, errWithdrawalAuth)
		} else {
			require.NotErrorIs(t, err, errWithdrawalAuth)
		}
		require.NotContains(t, err.Error(), "不要返回这段上游内容")
	}
}

func TestBusinessWithdrawalStatusSurvivesServiceRestart(t *testing.T) {
	t.Setenv("BUSINESS_MERCHANT_WITHDRAWAL_CREDENTIALS_FILE", "/private/test.json")
	ctx := context.Background()
	repo := &stubSettingRepo{values: map[string]string{}}
	svc := &DashboardAggregationService{settingRepo: repo}
	require.Equal(t, "pending", svc.BusinessWithdrawalStatus(ctx))
	svc.recordBusinessWithdrawalStatus(ctx, errWithdrawalAuth)
	restarted := &DashboardAggregationService{settingRepo: repo}
	require.Equal(t, "auth_failed", restarted.BusinessWithdrawalStatus(ctx))
	restarted.recordBusinessWithdrawalStatus(ctx, fmt.Errorf("network failed"))
	require.Equal(t, "auth_failed", restarted.BusinessWithdrawalStatus(ctx))
	restarted.recordBusinessWithdrawalStatus(ctx, nil)
	require.Equal(t, "ok", svc.BusinessWithdrawalStatus(ctx))
	restarted.recordBusinessWithdrawalStatus(ctx, fmt.Errorf("network failed"))
	require.Equal(t, "sync_failed", svc.BusinessWithdrawalStatus(ctx))
	restarted.recordBusinessWithdrawalStatus(ctx, errWithdrawalConfig)
	require.Equal(t, "credentials_unavailable", svc.BusinessWithdrawalStatus(ctx))
	t.Setenv("BUSINESS_MERCHANT_WITHDRAWAL_CREDENTIALS_FILE", "")
	require.Equal(t, "disabled", restarted.BusinessWithdrawalStatus(ctx))
}

func TestBusinessWithdrawalsReadsPaidAcrossPages(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Asia/Shanghai", r.URL.Query().Get("timezone"))
		require.Equal(t, "Bearer test-token", r.Header.Get("Authorization"))
		require.Equal(t, merchantWithdrawalReferer, r.Referer())
		require.Equal(t, "test-client", r.UserAgent())
		if r.URL.Query().Get("page") == "1" {
			fmt.Fprint(w, `{"code":0,"data":{"pages":2,"items":[{"id":4,"merchant_id":26,"status":"paid","amount":"600.000000","created_at":"2026-11-11T15:41:02+08:00"},{"id":5,"merchant_id":26,"status":"pending"}]}}`)
		} else {
			fmt.Fprint(w, `{"code":0,"data":{"pages":2,"items":[{"id":6,"merchant_id":26,"status":"paid","amount":"1000.000000","created_at":"2026-11-18T10:38:02+08:00"}]}}`)
		}
	}))
	defer srv.Close()
	entries, err := fetchBusinessWithdrawals(context.Background(), srv.Client(), srv.URL, withdrawalCredentials{Token: "test-token", UserAgent: "test-client"})
	require.NoError(t, err)
	require.Len(t, entries, 2)
	require.Equal(t, int64(4), entries[0].ID)
	require.Equal(t, "600.000000", entries[0].Amount)
	require.Equal(t, "2026-11-11", entries[0].OccurredAt.Format("2006-01-02"))
	require.Equal(t, int64(6), entries[1].ID)
}

func TestBusinessWithdrawalsRejectsInvalidPaidRecord(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"code":0,"data":{"pages":1,"items":[{"id":6,"merchant_id":26,"status":"paid","amount":"NaN","created_at":"2026-11-18T10:38:02+08:00"}]}}`)
	}))
	defer srv.Close()
	_, err := fetchBusinessWithdrawals(context.Background(), srv.Client(), srv.URL, withdrawalCredentials{Token: "test"})
	require.Error(t, err)
}

func TestBusinessWithdrawalsRejectsUnexpectedMerchant(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"code":0,"data":{"pages":1,"items":[{"id":4,"merchant_id":99,"status":"paid","amount":"600.000000","created_at":"2026-11-11T15:41:02+08:00"}]}}`)
	}))
	defer srv.Close()
	entries, err := fetchBusinessWithdrawals(context.Background(), srv.Client(), srv.URL, withdrawalCredentials{Token: "test"})
	require.ErrorContains(t, err, "不属于指定商户")
	require.Empty(t, entries)
}
