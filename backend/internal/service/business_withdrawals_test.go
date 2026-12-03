//go:build unit

package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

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
