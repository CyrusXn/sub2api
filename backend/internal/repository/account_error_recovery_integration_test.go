//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAccountErrorRecoveryChecksFreshBalanceModelResultAndManualPause(t *testing.T) {
	tx := testEntTx(t)
	ctx := dbent.NewTxContext(context.Background(), tx)
	repo := newAccountRepositoryWithSQL(tx.Client(), tx, nil)
	now := time.Now().UTC()
	for _, tc := range []struct {
		name        string
		pause       string
		startOn     bool
		due         bool
		positive    bool
		useProbe    bool
		modelPassed bool
		wantActive  bool
	}{
		{name: "recovered", startOn: true, due: true, positive: true, useProbe: true, modelPassed: true, wantActive: true},
		{name: "balance alone", startOn: true, due: true, positive: true, useProbe: true},
		{name: "wait", startOn: true, positive: true, useProbe: true, modelPassed: true},
		{name: "manual pause", pause: "before", startOn: true, due: true, positive: true, useProbe: true, modelPassed: true},
		{name: "manually paused during probe", pause: "during", startOn: true, due: true, positive: true, useProbe: true, modelPassed: true},
		{name: "new error during probe", pause: "new error", startOn: true, due: true, positive: true, useProbe: true, modelPassed: true},
		{name: "already paused", due: true, positive: true, useProbe: true, modelPassed: true},
		{name: "empty", startOn: true, due: true, useProbe: true, modelPassed: true},
		{name: "probe disabled", startOn: true, due: true, positive: true, modelPassed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := mustCreateAccount(t, tx.Client(), &service.Account{Name: tc.name, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: tc.startOn,
				Extra: map[string]any{service.UpstreamBillingProbeEnabledExtraKey: tc.useProbe}})
			require.NoError(t, repo.SetError(ctx, a.ID, "Custom error code 503: unavailable"))
			if tc.pause == "before" {
				require.NoError(t, repo.SetSchedulable(ctx, a.ID, false))
			}
			if tc.due {
				_, err := tx.ExecContext(ctx, `UPDATE accounts SET error_recovery_after = $2 WHERE id = $1 AND error_recovery_after IS NOT NULL`, a.ID, now.Add(-time.Minute))
				require.NoError(t, err)
			}
			a, err := repo.GetByID(ctx, a.ID)
			require.NoError(t, err)
			switch tc.pause {
			case "during":
				require.NoError(t, repo.SetSchedulable(ctx, a.ID, false))
			case "new error":
				// 重复错误保留恢复资格，但版本变化后本轮旧结果不能重新启用。
				_, err := tx.ExecContext(ctx, `UPDATE accounts SET updated_at = updated_at + INTERVAL '1 microsecond' WHERE id = $1`, a.ID)
				require.NoError(t, err)
			}
			amount := 0.0
			if tc.positive {
				amount = 45.76
			}
			snapshot := &service.UpstreamBillingProbeSnapshot{Status: service.UpstreamBillingProbeStatusOK, LastAttemptAt: now, RecoveryModelVerified: tc.modelPassed,
				Balance: &service.UpstreamAccountBalanceSnapshot{Status: service.UpstreamBillingProbeStatusOK, Amount: &amount, ReceivedAt: &now}}
			require.NoError(t, repo.UpdateUpstreamBillingProbeSnapshot(ctx, a, snapshot, nil, service.BillingGroupInfo{}))
			a, err = repo.GetByID(ctx, a.ID)
			require.NoError(t, err)
			require.Equal(t, tc.wantActive, a.Schedulable)
			if tc.wantActive {
				require.Equal(t, service.StatusActive, a.Status)
				require.Empty(t, a.ErrorMessage)
			} else {
				require.Equal(t, service.StatusError, a.Status)
				require.NotEmpty(t, a.ErrorMessage)
			}
		})
	}
}

func TestAccountSchedulingManualEnableClearsOnlyErrorStatus(t *testing.T) {
	tx := testEntTx(t)
	ctx := dbent.NewTxContext(context.Background(), tx)
	repo := newAccountRepositoryWithSQL(tx.Client(), tx, nil)
	create := func(name, status, message string) int64 {
		a := mustCreateAccount(t, tx.Client(), &service.Account{Name: name, Status: status, Schedulable: false})
		_, err := tx.ExecContext(ctx, `UPDATE accounts SET error_message=$2 WHERE id=$1`, a.ID, message)
		require.NoError(t, err)
		return a.ID
	}
	direct := create("single", service.StatusError, "old error")
	bulk := create("batch", service.StatusError, "old error")
	inactive := create("inactive", service.StatusDisabled, "")
	require.NoError(t, repo.SetSchedulable(ctx, direct, true))
	enabled := true
	n, err := repo.BulkUpdate(ctx, []int64{bulk, inactive}, service.AccountBulkUpdate{Schedulable: &enabled})
	require.NoError(t, err)
	require.EqualValues(t, 2, n)
	for _, id := range []int64{direct, bulk, inactive} {
		a, err := repo.GetByID(ctx, id)
		require.NoError(t, err)
		require.True(t, a.Schedulable)
		require.Empty(t, a.ErrorMessage)
		if id == inactive {
			require.Equal(t, service.StatusDisabled, a.Status)
		} else {
			require.Equal(t, service.StatusActive, a.Status)
		}
	}
}
