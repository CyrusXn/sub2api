package service

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestUpstreamLoginGuardStopsSharedLogin(t *testing.T) {
	for _, tc := range []struct {
		host string
		want int
	}{{"sub2api.zquant.site", 0}, {"SUB2API.ZQUANT.SITE.", 0}, {"site.example", 1}} {
		t.Run(tc.host, func(t *testing.T) {
			u := &webAccountRateHTTPStub{loginStatus: http.StatusForbidden}
			s := newUpstreamBillingProbeTestService(&upstreamBillingProbeAccountRepo{}, u, &upstreamBillingProbeSettingRepo{})
			attachUpstreamSiteCredential(s, tc.host)
			other := newUpstreamBillingProbeTestService(&upstreamBillingProbeAccountRepo{}, u, &upstreamBillingProbeSettingRepo{})
			other.SetUpstreamSiteCredentialService(s.upstreamSites)
			instances := []*UpstreamBillingProbeService{s, other}
			var wg sync.WaitGroup
			base := "https://" + tc.host
			for i := 1; i <= 48; i++ {
				wg.Add(1)
				go func(id int) {
					defer wg.Done()
					a := &Account{ID: int64(id), Concurrency: 1}
					instances[id%2].fetchConfiguredWebAccountBalance(context.Background(), a, base+"/v1", "", nil, time.Now())
				}(i)
			}
			wg.Wait()
			_, err := s.fetchUpstreamSiteWebBalance(context.Background(), UpstreamSiteBalanceObservation{Host: tc.host, BaseURL: base}, &Account{ID: 77}, "", nil, time.Now().Add(48*time.Hour))
			require.Error(t, err)
			require.Len(t, u.requestPaths(), tc.want)
			require.Len(t, s.upstreamSites.repo.(*upstreamSiteCredentialRepoStub).notices, tc.want)
		})
	}
}

func TestUpstreamLoginGuardRejectsExpiredSessionWithoutRelogin(t *testing.T) {
	ctx := context.Background()
	u := &webAccountRateHTTPStub{keysResponse: `{"code":401,"message":"未登录"}`}
	s := newUpstreamBillingProbeTestService(&upstreamBillingProbeAccountRepo{}, u, &upstreamBillingProbeSettingRepo{})
	attachUpstreamSiteCredential(s, "site.example")
	for i, want := range []string{"web_auth_failed", "web_login_paused"} {
		_, _, _, reason, _ := s.fetchWebAccountBillingData(ctx, &Account{ID: 1}, "https://site.example", "", "", nil, time.Now().Add(time.Duration(i)*time.Hour))
		require.Equal(t, want, reason)
	}
	require.Equal(t, []string{"POST /api/v1/auth/login", "GET /api/v1/keys"}, u.requestPaths())
	require.Empty(t, s.webTokens)
	require.Len(t, s.upstreamSites.repo.(*upstreamSiteCredentialRepoStub).notices, 1)
}

func TestUpstreamLoginGuardPauseSurvivesRestartUntilPasswordReset(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	a := &Account{ID: 1}
	base := "https://site.example"
	u := &webAccountRateHTTPStub{loginStatus: 400, loginResponse: `{"reason":"TURNSTILE_VERIFICATION_FAILED","message":"private details"}`}
	s := newUpstreamBillingProbeTestService(&upstreamBillingProbeAccountRepo{}, u, &upstreamBillingProbeSettingRepo{})
	attachUpstreamSiteCredential(s, "site.example")
	r := s.upstreamSites.repo.(*upstreamSiteCredentialRepoStub)
	s.fetchConfiguredWebAccountBalance(ctx, a, base, "", nil, now)
	require.Len(t, r.notices, 1)
	require.Contains(t, r.notices[0], "400")
	require.Contains(t, r.notices[0], "安全验证")
	require.NotContains(t, r.notices[0], "private details")
	restarted := newUpstreamBillingProbeTestService(&upstreamBillingProbeAccountRepo{}, u, &upstreamBillingProbeSettingRepo{})
	restarted.SetUpstreamSiteCredentialService(NewUpstreamSiteCredentialService(r, upstreamSiteCredentialEncryptorStub{}))
	input := UpstreamSiteCredentialInput{BaseURL: base, Username: "admin@example.com", DisplayName: "rename"}
	summary, err := restarted.upstreamSites.Upsert(ctx, input)
	require.NoError(t, err)
	require.True(t, summary.LoginPaused)
	restarted.fetchWebAccountBillingData(ctx, a, base, "", "", nil, now.Add(72*time.Hour))
	require.Len(t, u.requestPaths(), 1)
	input.Password = "secret"
	summary, err = restarted.upstreamSites.Upsert(ctx, input)
	require.NoError(t, err)
	require.False(t, summary.LoginPaused)
	u.loginStatus = 0
	balance := restarted.fetchConfiguredWebAccountBalance(ctx, a, base, "", nil, now)
	require.NotNil(t, balance)
	require.Equal(t, UpstreamBillingProbeStatusOK, balance.Status)
	require.Len(t, r.notices, 1)
}

func TestUpstreamLoginGuardNewAPIAndUnavailableGuard(t *testing.T) {
	u := &newAPIWebAccountHTTPStub{rejectWebLogin: true}
	s := newUpstreamBillingProbeTestService(&upstreamBillingProbeAccountRepo{}, u, &upstreamBillingProbeSettingRepo{})
	attachUpstreamSiteCredential(s, "api.aigclink.xyz")
	r := s.upstreamSites.repo.(*upstreamSiteCredentialRepoStub)
	r.guardErr = context.DeadlineExceeded
	check := func() {
		s.fetchConfiguredWebAccountBalance(context.Background(), &Account{ID: 3}, "https://api.aigclink.xyz", "", nil, time.Now())
	}
	check()
	require.Empty(t, u.requestPaths())
	r.guardErr = nil
	check()
	check()
	require.Equal(t, []string{"POST /api/user/login"}, u.requestPaths())
	require.Len(t, r.notices, 1)
}

func TestUpstreamLoginGuardRejectsStaleAndDuplicateResults(t *testing.T) {
	ctx := context.Background()
	r := &upstreamSiteCredentialRepoStub{}
	s := NewUpstreamSiteCredentialService(r, upstreamSiteCredentialEncryptorStub{})
	input := UpstreamSiteCredentialInput{BaseURL: "https://site.example", Username: "admin@example.com", Password: "test-only"}
	_, err := s.Upsert(ctx, input)
	require.NoError(t, err)
	c, err := s.Resolve(ctx, input.BaseURL)
	require.NoError(t, err)
	ok, err := r.BeginLogin(ctx, c.Host, c.Version, "active")
	require.NoError(t, err)
	require.True(t, ok)
	// 在飞登录期间，另一个请求发现同版会话已失效；迟到的成功不能解除暂停。
	for _, step := range []struct {
		attempt, notice string
		want            bool
	}{{"", "rejected", true}, {"active", "", false}, {"", "rejected", false}} {
		ok, err = r.FinishLogin(ctx, c.Host, c.Version, step.attempt, step.notice)
		require.NoError(t, err)
		require.Equal(t, step.want, ok)
	}
	_, err = s.Upsert(ctx, input)
	require.NoError(t, err)
	ok, err = r.FinishLogin(ctx, c.Host, c.Version, "", "stale")
	require.NoError(t, err)
	require.False(t, ok)
	require.Equal(t, []string{"rejected"}, r.notices)
	_, err = s.Resolve(ctx, input.BaseURL)
	require.NoError(t, err)
	input.BaseURL = "https://SUB2API.ZQUANT.SITE./v1"
	_, err = s.Upsert(ctx, input)
	require.ErrorIs(t, err, ErrUpstreamSiteCredentialInvalid)
}
