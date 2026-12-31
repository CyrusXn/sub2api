package service

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/stretchr/testify/require"
)

type dashboardConcurrencyStub struct {
	active int
	err    error
}

func (r dashboardConcurrencyStub) GetTotalActiveConcurrency(context.Context) (int, error) {
	return r.active, r.err
}

func TestDashboardRealtimeMetricsOnlyReadsConcurrency(t *testing.T) {
	repo := &usageRepoStub{err: errors.New("不应查询用量"), rangeErr: errors.New("不应查询区间用量")}
	svc := NewDashboardService(repo, nil, nil, nil)
	ctx := context.Background()
	_, err := svc.GetRealtimeMetrics(ctx)
	require.Error(t, err)

	readErr := errors.New("并发读取失败")
	svc.SetConcurrencyReader(dashboardConcurrencyStub{err: readErr})
	_, err = svc.GetRealtimeMetrics(ctx)
	require.ErrorIs(t, err, readErr)

	for _, n := range []int{17, 0} {
		svc.SetConcurrencyReader(dashboardConcurrencyStub{active: n})
		metrics, err := svc.GetRealtimeMetrics(ctx)
		require.NoError(t, err)
		data, err := json.Marshal(metrics)
		require.NoError(t, err)
		var fields map[string]int
		require.NoError(t, json.Unmarshal(data, &fields))
		require.Equal(t, map[string]int{"active_requests": n}, fields)
	}
	require.Zero(t, repo.calls)
	require.Zero(t, repo.rangeCalls)
}

type usageRepoStub struct {
	UsageLogRepository
	stats        *usagestats.DashboardStats
	rangeStats   *usagestats.DashboardStats
	err          error
	rangeErr     error
	calls        int32
	rangeCalls   int32
	rangeStart   time.Time
	rangeEnd     time.Time
	onCall       chan struct{}
	waitOnCall   <-chan struct{}
	trendFilters usagestats.UsageLogFilters
	modelFilters usagestats.UsageLogFilters
	groupFilters usagestats.UsageLogFilters
}

func (s *usageRepoStub) GetUsageTrendWithUsageFilters(_ context.Context, _, _ time.Time, _ string, filters usagestats.UsageLogFilters) ([]usagestats.TrendDataPoint, error) {
	s.trendFilters = filters
	return []usagestats.TrendDataPoint{}, nil
}

func (s *usageRepoStub) GetModelStatsWithUsageFiltersBySource(_ context.Context, _, _ time.Time, filters usagestats.UsageLogFilters, _ string) ([]usagestats.ModelStat, error) {
	s.modelFilters = filters
	return []usagestats.ModelStat{}, nil
}

func (s *usageRepoStub) GetGroupStatsWithUsageFilters(_ context.Context, _, _ time.Time, filters usagestats.UsageLogFilters) ([]usagestats.GroupStat, error) {
	s.groupFilters = filters
	return []usagestats.GroupStat{}, nil
}

func (s *usageRepoStub) GetDashboardStats(ctx context.Context) (*usagestats.DashboardStats, error) {
	atomic.AddInt32(&s.calls, 1)
	if s.onCall != nil {
		select {
		case s.onCall <- struct{}{}:
		default:
		}
	}
	if s.waitOnCall != nil {
		<-s.waitOnCall
	}
	if s.err != nil {
		return nil, s.err
	}
	return s.stats, nil
}

func (s *usageRepoStub) GetDashboardStatsWithRange(ctx context.Context, start, end time.Time) (*usagestats.DashboardStats, error) {
	atomic.AddInt32(&s.rangeCalls, 1)
	s.rangeStart = start
	s.rangeEnd = end
	if s.rangeErr != nil {
		return nil, s.rangeErr
	}
	if s.rangeStats != nil {
		return s.rangeStats, nil
	}
	return s.stats, nil
}

type batchAPIKeyUsageRepoStub struct {
	UsageLogRepository
	rawCalls   int32
	adminCalls int32
	rawStats   map[int64]*usagestats.BatchAPIKeyUsageStats
	adminStats map[int64]*usagestats.BatchAPIKeyUsageStats
	rawErr     error
	adminErr   error
}

func (s *batchAPIKeyUsageRepoStub) GetBatchAPIKeyUsageStats(ctx context.Context, apiKeyIDs []int64, startTime, endTime time.Time) (map[int64]*usagestats.BatchAPIKeyUsageStats, error) {
	atomic.AddInt32(&s.rawCalls, 1)
	if s.rawErr != nil {
		return nil, s.rawErr
	}
	return s.rawStats, nil
}

func (s *batchAPIKeyUsageRepoStub) GetAdminBatchAPIKeyUsageStats(ctx context.Context, apiKeyIDs []int64, startTime, endTime time.Time) (map[int64]*usagestats.BatchAPIKeyUsageStats, error) {
	atomic.AddInt32(&s.adminCalls, 1)
	if s.adminErr != nil {
		return nil, s.adminErr
	}
	return s.adminStats, nil
}

type rawBatchAPIKeyUsageRepoStub struct {
	UsageLogRepository
	rawCalls int32
	stats    map[int64]*usagestats.BatchAPIKeyUsageStats
}

func (s *rawBatchAPIKeyUsageRepoStub) GetBatchAPIKeyUsageStats(ctx context.Context, apiKeyIDs []int64, startTime, endTime time.Time) (map[int64]*usagestats.BatchAPIKeyUsageStats, error) {
	atomic.AddInt32(&s.rawCalls, 1)
	return s.stats, nil
}

type dashboardCacheStub struct {
	get       func(ctx context.Context) (string, error)
	set       func(ctx context.Context, data string, ttl time.Duration) error
	del       func(ctx context.Context) error
	getCalls  int32
	setCalls  int32
	delCalls  int32
	lastSetMu sync.Mutex
	lastSet   string
}

func (c *dashboardCacheStub) GetDashboardStats(ctx context.Context) (string, error) {
	atomic.AddInt32(&c.getCalls, 1)
	if c.get != nil {
		return c.get(ctx)
	}
	return "", ErrDashboardStatsCacheMiss
}

func (c *dashboardCacheStub) SetDashboardStats(ctx context.Context, data string, ttl time.Duration) error {
	atomic.AddInt32(&c.setCalls, 1)
	c.lastSetMu.Lock()
	c.lastSet = data
	c.lastSetMu.Unlock()
	if c.set != nil {
		return c.set(ctx, data, ttl)
	}
	return nil
}

func (c *dashboardCacheStub) DeleteDashboardStats(ctx context.Context) error {
	atomic.AddInt32(&c.delCalls, 1)
	if c.del != nil {
		return c.del(ctx)
	}
	return nil
}

type dashboardAggregationRepoStub struct {
	watermark time.Time
	err       error
}

func (s *dashboardAggregationRepoStub) AggregateRange(ctx context.Context, start, end time.Time) error {
	return nil
}

func (s *dashboardAggregationRepoStub) RecomputeRange(ctx context.Context, start, end time.Time) error {
	return nil
}

func (s *dashboardAggregationRepoStub) GetAggregationWatermark(ctx context.Context) (time.Time, error) {
	if s.err != nil {
		return time.Time{}, s.err
	}
	return s.watermark, nil
}

func (s *dashboardAggregationRepoStub) UpdateAggregationWatermark(ctx context.Context, aggregatedAt time.Time) error {
	return nil
}

func (s *dashboardAggregationRepoStub) CleanupAggregates(ctx context.Context, hourlyCutoff, dailyCutoff time.Time) error {
	return nil
}

func (s *dashboardAggregationRepoStub) CleanupUsageLogs(ctx context.Context, cutoff time.Time) error {
	return nil
}

func (s *dashboardAggregationRepoStub) CleanupUsageBillingDedup(ctx context.Context, cutoff time.Time) error {
	return nil
}

func (s *dashboardAggregationRepoStub) EnsureUsageLogsPartitions(ctx context.Context, now time.Time) error {
	return nil
}

func (c *dashboardCacheStub) readLastEntry(t *testing.T) dashboardStatsCacheEntry {
	t.Helper()
	c.lastSetMu.Lock()
	data := c.lastSet
	c.lastSetMu.Unlock()

	var entry dashboardStatsCacheEntry
	err := json.Unmarshal([]byte(data), &entry)
	require.NoError(t, err)
	return entry
}

func TestDashboardService_AdminChartsUseAdminViewFilters(t *testing.T) {
	repo := &usageRepoStub{}
	svc := NewDashboardService(repo, nil, nil, nil)
	start := time.Now().Add(-time.Hour)
	end := time.Now()

	_, err := svc.GetUsageTrendWithFilters(context.Background(), start, end, "hour", 1, 2, 3, 4, "gpt-5", nil, nil, nil)
	require.NoError(t, err)
	_, err = svc.GetModelStatsWithFiltersBySource(context.Background(), start, end, 1, 2, 3, 4, nil, nil, nil, usagestats.ModelSourceRequested)
	require.NoError(t, err)
	_, err = svc.GetGroupStatsWithFilters(context.Background(), start, end, 1, 2, 3, 4, nil, nil, nil)
	require.NoError(t, err)

	require.True(t, repo.trendFilters.AdminView)
	require.True(t, repo.modelFilters.AdminView)
	require.True(t, repo.groupFilters.AdminView)
}

func TestDashboardService_BatchAPIKeyUsagePrefersAdminStats(t *testing.T) {
	repo := &batchAPIKeyUsageRepoStub{
		rawStats: map[int64]*usagestats.BatchAPIKeyUsageStats{
			10: {APIKeyID: 10, TotalActualCost: 1},
		},
		adminStats: map[int64]*usagestats.BatchAPIKeyUsageStats{
			10: {APIKeyID: 10, TotalActualCost: 3},
		},
	}
	svc := NewDashboardService(repo, nil, nil, nil)

	got, err := svc.GetBatchAPIKeyUsageStats(context.Background(), []int64{10}, time.Time{}, time.Time{})
	require.NoError(t, err)
	require.Equal(t, 3.0, got[10].TotalActualCost)
	require.Equal(t, int32(0), atomic.LoadInt32(&repo.rawCalls), "管理端已有专用倍率口径时不应额外读取普通口径")
	require.Equal(t, int32(1), atomic.LoadInt32(&repo.adminCalls))
}

func TestDashboardService_BatchAPIKeyUsageFallsBackToRawStats(t *testing.T) {
	repo := &rawBatchAPIKeyUsageRepoStub{
		stats: map[int64]*usagestats.BatchAPIKeyUsageStats{
			10: {APIKeyID: 10, TotalActualCost: 1},
		},
	}
	svc := NewDashboardService(repo, nil, nil, nil)

	got, err := svc.GetBatchAPIKeyUsageStats(context.Background(), []int64{10}, time.Time{}, time.Time{})
	require.NoError(t, err)
	require.Equal(t, 1.0, got[10].TotalActualCost)
	require.Equal(t, int32(1), atomic.LoadInt32(&repo.rawCalls))
}

func TestDashboardService_InvalidateStatsCacheDeletesCache(t *testing.T) {
	cache := &dashboardCacheStub{}
	svc := NewDashboardService(&usageRepoStub{}, nil, cache, &config.Config{Dashboard: config.DashboardCacheConfig{Enabled: true}})

	svc.InvalidateStatsCache()

	require.Equal(t, int32(1), atomic.LoadInt32(&cache.delCalls))
}

func TestDashboardService_InvalidateStatsCachePreventsStaleRefreshWriteback(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	repo := &usageRepoStub{
		stats:      &usagestats.DashboardStats{TotalUsers: 7},
		onCall:     started,
		waitOnCall: release,
	}
	cache := &dashboardCacheStub{}
	svc := NewDashboardService(repo, &dashboardAggregationRepoStub{}, cache, &config.Config{
		Dashboard:    config.DashboardCacheConfig{Enabled: true},
		DashboardAgg: config.DashboardAggregationConfig{Enabled: true},
	})

	done := make(chan error, 1)
	go func() {
		_, err := svc.GetDashboardStats(context.Background())
		done <- err
	}()

	<-started
	svc.InvalidateStatsCache()
	close(release)

	require.NoError(t, <-done)
	require.Equal(t, int32(1), atomic.LoadInt32(&cache.delCalls))
	require.Equal(t, int32(0), atomic.LoadInt32(&cache.setCalls), "失效前开始的旧统计刷新不应重新写回缓存")
}

func TestDashboardService_CacheHitFresh(t *testing.T) {
	stats := &usagestats.DashboardStats{
		TotalUsers:     10,
		StatsUpdatedAt: time.Unix(0, 0).UTC().Format(time.RFC3339),
		StatsStale:     true,
	}
	entry := dashboardStatsCacheEntry{
		Stats:     stats,
		UpdatedAt: time.Now().Unix(),
	}
	payload, err := json.Marshal(entry)
	require.NoError(t, err)

	cache := &dashboardCacheStub{
		get: func(ctx context.Context) (string, error) {
			return string(payload), nil
		},
	}
	repo := &usageRepoStub{
		stats: &usagestats.DashboardStats{TotalUsers: 99},
	}
	aggRepo := &dashboardAggregationRepoStub{watermark: time.Unix(0, 0).UTC()}
	cfg := &config.Config{
		Dashboard: config.DashboardCacheConfig{Enabled: true},
		DashboardAgg: config.DashboardAggregationConfig{
			Enabled: true,
		},
	}
	svc := NewDashboardService(repo, aggRepo, cache, cfg)

	got, err := svc.GetDashboardStats(context.Background())
	require.NoError(t, err)
	require.Equal(t, stats, got)
	require.Equal(t, int32(0), atomic.LoadInt32(&repo.calls))
	require.Equal(t, int32(1), atomic.LoadInt32(&cache.getCalls))
	require.Equal(t, int32(0), atomic.LoadInt32(&cache.setCalls))
}

func TestDashboardService_CacheMiss_StoresCache(t *testing.T) {
	stats := &usagestats.DashboardStats{
		TotalUsers:     7,
		StatsUpdatedAt: time.Unix(0, 0).UTC().Format(time.RFC3339),
		StatsStale:     true,
	}
	cache := &dashboardCacheStub{
		get: func(ctx context.Context) (string, error) {
			return "", ErrDashboardStatsCacheMiss
		},
	}
	repo := &usageRepoStub{stats: stats}
	aggRepo := &dashboardAggregationRepoStub{watermark: time.Unix(0, 0).UTC()}
	cfg := &config.Config{
		Dashboard: config.DashboardCacheConfig{Enabled: true},
		DashboardAgg: config.DashboardAggregationConfig{
			Enabled: true,
		},
	}
	svc := NewDashboardService(repo, aggRepo, cache, cfg)

	got, err := svc.GetDashboardStats(context.Background())
	require.NoError(t, err)
	require.Equal(t, stats, got)
	require.Equal(t, int32(1), atomic.LoadInt32(&repo.calls))
	require.Equal(t, int32(1), atomic.LoadInt32(&cache.getCalls))
	require.Equal(t, int32(1), atomic.LoadInt32(&cache.setCalls))
	entry := cache.readLastEntry(t)
	require.Equal(t, stats, entry.Stats)
	require.WithinDuration(t, time.Now(), time.Unix(entry.UpdatedAt, 0), time.Second)
}

func TestDashboardService_CacheDisabled_SkipsCache(t *testing.T) {
	stats := &usagestats.DashboardStats{
		TotalUsers:     3,
		StatsUpdatedAt: time.Unix(0, 0).UTC().Format(time.RFC3339),
		StatsStale:     true,
	}
	cache := &dashboardCacheStub{
		get: func(ctx context.Context) (string, error) {
			return "", nil
		},
	}
	repo := &usageRepoStub{stats: stats}
	aggRepo := &dashboardAggregationRepoStub{watermark: time.Unix(0, 0).UTC()}
	cfg := &config.Config{
		Dashboard: config.DashboardCacheConfig{Enabled: false},
		DashboardAgg: config.DashboardAggregationConfig{
			Enabled: true,
		},
	}
	svc := NewDashboardService(repo, aggRepo, cache, cfg)

	got, err := svc.GetDashboardStats(context.Background())
	require.NoError(t, err)
	require.Equal(t, stats, got)
	require.Equal(t, int32(1), atomic.LoadInt32(&repo.calls))
	require.Equal(t, int32(0), atomic.LoadInt32(&cache.getCalls))
	require.Equal(t, int32(0), atomic.LoadInt32(&cache.setCalls))
}

func TestDashboardService_CacheHitStale_TriggersAsyncRefresh(t *testing.T) {
	staleStats := &usagestats.DashboardStats{
		TotalUsers:     11,
		StatsUpdatedAt: time.Unix(0, 0).UTC().Format(time.RFC3339),
		StatsStale:     true,
	}
	entry := dashboardStatsCacheEntry{
		Stats:     staleStats,
		UpdatedAt: time.Now().Add(-defaultDashboardStatsFreshTTL * 2).Unix(),
	}
	payload, err := json.Marshal(entry)
	require.NoError(t, err)

	cache := &dashboardCacheStub{
		get: func(ctx context.Context) (string, error) {
			return string(payload), nil
		},
	}
	refreshCh := make(chan struct{}, 1)
	repo := &usageRepoStub{
		stats:  &usagestats.DashboardStats{TotalUsers: 22},
		onCall: refreshCh,
	}
	aggRepo := &dashboardAggregationRepoStub{watermark: time.Unix(0, 0).UTC()}
	cfg := &config.Config{
		Dashboard: config.DashboardCacheConfig{Enabled: true},
		DashboardAgg: config.DashboardAggregationConfig{
			Enabled: true,
		},
	}
	svc := NewDashboardService(repo, aggRepo, cache, cfg)

	got, err := svc.GetDashboardStats(context.Background())
	require.NoError(t, err)
	require.Equal(t, staleStats, got)

	select {
	case <-refreshCh:
	case <-time.After(1 * time.Second):
		t.Fatal("等待异步刷新超时")
	}
	require.Eventually(t, func() bool {
		return atomic.LoadInt32(&cache.setCalls) >= 1
	}, 1*time.Second, 10*time.Millisecond)
}

func TestDashboardService_CacheParseError_EvictsAndRefetches(t *testing.T) {
	cache := &dashboardCacheStub{
		get: func(ctx context.Context) (string, error) {
			return "not-json", nil
		},
	}
	stats := &usagestats.DashboardStats{TotalUsers: 9}
	repo := &usageRepoStub{stats: stats}
	aggRepo := &dashboardAggregationRepoStub{watermark: time.Unix(0, 0).UTC()}
	cfg := &config.Config{
		Dashboard: config.DashboardCacheConfig{Enabled: true},
		DashboardAgg: config.DashboardAggregationConfig{
			Enabled: true,
		},
	}
	svc := NewDashboardService(repo, aggRepo, cache, cfg)

	got, err := svc.GetDashboardStats(context.Background())
	require.NoError(t, err)
	require.Equal(t, stats, got)
	require.Equal(t, int32(1), atomic.LoadInt32(&cache.delCalls))
	require.Equal(t, int32(1), atomic.LoadInt32(&repo.calls))
}

func TestDashboardService_CacheParseError_RepoFailure(t *testing.T) {
	cache := &dashboardCacheStub{
		get: func(ctx context.Context) (string, error) {
			return "not-json", nil
		},
	}
	repo := &usageRepoStub{err: errors.New("db down")}
	aggRepo := &dashboardAggregationRepoStub{watermark: time.Unix(0, 0).UTC()}
	cfg := &config.Config{
		Dashboard: config.DashboardCacheConfig{Enabled: true},
		DashboardAgg: config.DashboardAggregationConfig{
			Enabled: true,
		},
	}
	svc := NewDashboardService(repo, aggRepo, cache, cfg)

	_, err := svc.GetDashboardStats(context.Background())
	require.Error(t, err)
	require.Equal(t, int32(1), atomic.LoadInt32(&cache.delCalls))
}

func TestDashboardService_StatsUpdatedAtEpochWhenMissing(t *testing.T) {
	stats := &usagestats.DashboardStats{}
	repo := &usageRepoStub{stats: stats}
	aggRepo := &dashboardAggregationRepoStub{watermark: time.Unix(0, 0).UTC()}
	cfg := &config.Config{Dashboard: config.DashboardCacheConfig{Enabled: false}}
	svc := NewDashboardService(repo, aggRepo, nil, cfg)

	got, err := svc.GetDashboardStats(context.Background())
	require.NoError(t, err)
	require.Equal(t, "1970-01-01T00:00:00Z", got.StatsUpdatedAt)
	require.True(t, got.StatsStale)
}

func TestDashboardService_StatsStaleFalseWhenFresh(t *testing.T) {
	aggNow := time.Now().UTC().Truncate(time.Second)
	stats := &usagestats.DashboardStats{}
	repo := &usageRepoStub{stats: stats}
	aggRepo := &dashboardAggregationRepoStub{watermark: aggNow}
	cfg := &config.Config{
		Dashboard: config.DashboardCacheConfig{Enabled: false},
		DashboardAgg: config.DashboardAggregationConfig{
			Enabled:         true,
			IntervalSeconds: 60,
			LookbackSeconds: 120,
		},
	}
	svc := NewDashboardService(repo, aggRepo, nil, cfg)

	got, err := svc.GetDashboardStats(context.Background())
	require.NoError(t, err)
	require.Equal(t, aggNow.Format(time.RFC3339), got.StatsUpdatedAt)
	require.False(t, got.StatsStale)
}

func TestDashboardService_AggDisabled_UsesUsageLogsFallback(t *testing.T) {
	expected := &usagestats.DashboardStats{TotalUsers: 42}
	repo := &usageRepoStub{
		rangeStats: expected,
		err:        errors.New("should not call aggregated stats"),
	}
	cfg := &config.Config{
		Dashboard: config.DashboardCacheConfig{Enabled: false},
		DashboardAgg: config.DashboardAggregationConfig{
			Enabled: false,
			Retention: config.DashboardAggregationRetentionConfig{
				UsageLogsDays: 7,
			},
		},
	}
	svc := NewDashboardService(repo, nil, nil, cfg)

	got, err := svc.GetDashboardStats(context.Background())
	require.NoError(t, err)
	require.Equal(t, int64(42), got.TotalUsers)
	require.Equal(t, int32(0), atomic.LoadInt32(&repo.calls))
	require.Equal(t, int32(1), atomic.LoadInt32(&repo.rangeCalls))
	require.False(t, repo.rangeEnd.IsZero())
	require.Equal(t, truncateToDayUTC(repo.rangeEnd.AddDate(0, 0, -7)), repo.rangeStart)
}
