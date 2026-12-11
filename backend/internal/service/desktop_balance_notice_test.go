package service

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestDesktopBalanceStagesUseSiteCNYRechargeRate(t *testing.T) {
	for _, tc := range []struct {
		balance float64
		stage   int
	}{{1.4, 0}, {1.39, 1}, {0.7, 1}, {0.69, 2}, {0.01, 2}, {0, 3}, {-1, 3}} {
		require.Equal(t, tc.stage, desktopBalanceStage(tc.balance, 0.14), "balance: %v", tc.balance)
	}
}

func TestDesktopBalanceRejectionsCountEachRequestAcrossNodes(t *testing.T) {
	mr := miniredis.RunT(t)
	newClient := func() *redis.Client {
		client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
		t.Cleanup(func() { _ = client.Close() })
		return client
	}
	ctx := context.Background()
	nodes := []BalanceNotifyService{{redisClient: newClient()}, {redisClient: newClient()}}
	const userID int64 = 42
	// 桌面事件不依赖邮件地址、SMTP 或主节点角色。
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			nodes[i%len(nodes)].NotifyUserInsufficientBalance(ctx, &User{ID: userID}, 0)
		}()
	}
	wg.Wait()
	first, err := nodes[0].DesktopBalanceNotice(ctx, userID, 0)
	require.NoError(t, err)
	require.NotEmpty(t, first.Epoch)
	require.EqualValues(t, 50, first.Rejections)
	other, err := nodes[1].DesktopBalanceNotice(ctx, userID+1, 11)
	require.NoError(t, err)
	require.Equal(t, DesktopBalanceNotice{}, other)

	mr.FastForward(8 * 24 * time.Hour)
	nodes[1].NotifyUserInsufficientBalance(ctx, &User{ID: userID}, 0)
	second, err := nodes[0].DesktopBalanceNotice(ctx, userID, 0)
	require.NoError(t, err)
	require.NotEqual(t, first.Epoch, second.Epoch)
	require.EqualValues(t, 1, second.Rejections)
}
