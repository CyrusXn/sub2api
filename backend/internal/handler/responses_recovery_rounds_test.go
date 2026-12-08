//go:build unit

package handler

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestResponsesRecoveryRoundsRetryAfter(t *testing.T) {
	var rounds responsesRecoveryRounds
	excluded := map[int64]struct{}{1: {}, 2: {}, 3: {}, 4: {}}
	record := func(id int64, err *service.UpstreamFailoverError) {
		rounds.record(&service.Account{ID: id, Status: service.StatusActive, Schedulable: true}, err, nil, "model")
	}
	record(1, &service.UpstreamFailoverError{StatusCode: 429, ResponseHeaders: http.Header{"Retry-After-Ms": {"600"}}})
	record(2, &service.UpstreamFailoverError{StatusCode: 429, ResponseHeaders: http.Header{"Retry-After": {"120"}}})
	record(3, &service.UpstreamFailoverError{StatusCode: 502, Stage: service.GatewayFailureStageAccountAuth})
	// 4 只被本地策略排除，从未发给上游。
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.False(t, rounds.next(ctx, service.ErrNoAvailableAccounts, excluded))
	require.Len(t, excluded, 4)
	start := time.Now()
	require.True(t, rounds.next(context.Background(), service.ErrNoAvailableAccounts, excluded))
	require.GreaterOrEqual(t, time.Since(start), 590*time.Millisecond)
	require.Equal(t, map[int64]struct{}{2: {}, 3: {}, 4: {}}, excluded)
	require.False(t, rounds.next(context.Background(), service.ErrNoAvailableAccounts, excluded))
}

type recoveryRoundAccountStore struct {
	service.AccountRepository
	states []*service.Account
}

func (r recoveryRoundAccountStore) GetByIDs(context.Context, []int64) ([]*service.Account, error) {
	return r.states, nil
}

func TestResponsesRecoveryRoundsRefreshesCompatCooldown(t *testing.T) {
	short, long := time.Now().Add(650*time.Millisecond), time.Now().Add(time.Minute)
	claude := service.Account{ID: 11, Platform: service.PlatformAnthropic, Status: service.StatusActive, Schedulable: true}
	gemini := service.Account{ID: 12, Platform: service.PlatformGemini, Status: service.StatusActive, Schedulable: true}
	claudeFresh, geminiFresh := claude, gemini
	claudeFresh.RateLimitResetAt, geminiFresh.TempUnschedulableUntil = &short, &long
	repo := recoveryRoundAccountStore{states: []*service.Account{&claudeFresh, &geminiFresh}}
	gateway := service.NewGatewayService(repo, nil, nil, nil, nil, nil, nil, nil, &config.Config{}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	rounds := responsesRecoveryRounds{compatGateway: gateway}
	excluded := map[int64]struct{}{11: {}, 12: {}}
	rounds.record(&claude, &service.UpstreamFailoverError{StatusCode: 429}, nil, "claude-test")
	rounds.record(&gemini, &service.UpstreamFailoverError{StatusCode: 503}, nil, "gemini-test")
	require.True(t, rounds.next(context.Background(), service.ErrNoAvailableAccounts, excluded))
	require.False(t, time.Now().Before(short), "不能提前重试仍在限流中的 Claude")
	require.Equal(t, map[int64]struct{}{12: {}}, excluded, "不得放回仍在长冷却中的 Gemini")
	require.False(t, rounds.next(context.Background(), service.ErrNoAvailableAccounts, excluded))
}
