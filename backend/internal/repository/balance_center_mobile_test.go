package repository

import (
	"context"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestDesktopAlertsBaselineAndIncrementalSiteEvents(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	repo := &balanceCenterRepository{db: db}
	const visible = `upstream_host IS NOT NULL AND kind IN ('low_balance', 'upstream_balance_empty', 'multiplier_changed')`
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT COALESCE(MAX(id), 0) FROM mobile_alerts WHERE ` + visible)).
		WillReturnRows(sqlmock.NewRows([]string{"cursor"}).AddRow(0))
	page, err := repo.ListDesktopAlerts(context.Background(), nil)
	require.NoError(t, err)
	require.Zero(t, page.Cursor)
	require.Equal(t, []service.MobileAlert{}, page.Items)
	mock.ExpectQuery(regexp.QuoteMeta(`WHERE id > $1 AND ` + visible + ` AND created_at >= now() - interval '15 minutes' ORDER BY id LIMIT 20`)).
		WithArgs(int64(0)).WillReturnRows(sqlmock.NewRows([]string{"id", "kind", "title", "body", "created_at"}).
		AddRow(4, "low_balance", "余额不足", "", time.Now()).AddRow(7, "multiplier_changed", "倍率变化", "0.1 → 0.2", time.Now()))
	page, err = repo.ListDesktopAlerts(context.Background(), &page.Cursor)
	require.NoError(t, err)
	require.Equal(t, int64(7), page.Cursor)
	require.Len(t, page.Items, 2)
	require.Equal(t, "0.1 → 0.2", page.Items[1].Body)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestListMobileAlertsSeparatesSiteAlertsFromEmailMirrors(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	repo := &balanceCenterRepository{db: db}
	const prefix = "SELECT id, kind, title, body, created_at FROM mobile_alerts WHERE "
	for _, tc := range []struct {
		after     int64
		condition string
		mirror    bool
		filter    string
	}{
		{0, "created_at >= now() - interval '24 hours'", false, "upstream_host IS NOT NULL"},
		{42, "id > $1", false, "upstream_host IS NOT NULL"},
		{0, "created_at >= now() - interval '24 hours'", true, "kind = 'email_mirror'"},
		{42, "id > $1", true, "kind = 'email_mirror'"},
	} {
		query := mock.ExpectQuery(regexp.QuoteMeta(prefix + tc.condition + " AND " + tc.filter + " ORDER BY id LIMIT 100"))
		if tc.after != 0 {
			query.WithArgs(tc.after)
		}
		query.WillReturnRows(sqlmock.NewRows([]string{"id", "kind", "title", "body", "created_at"}))
		_, err := repo.ListMobileAlerts(context.Background(), tc.after, tc.mirror)
		require.NoError(t, err)
	}
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestMobileRateEventAdvancesStateOnlyAfterSave(t *testing.T) {
	for _, name := range []string{"commit", "rollback", "initialize"} {
		t.Run(name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer db.Close()
			accountID, balance, multiplier := int64(3), 1.0, 0.2
			snapshot := &service.BalanceCenterSnapshot{
				ID: 22, AccountID: &accountID, AccountName: "示例账号", SiteName: "示例站点",
				ConvertedBalance: &balance, RateMultiplier: &multiplier, NormalizedDomain: "test.example",
				InitializeMultiplier: name == "initialize",
			}
			mock.ExpectBegin()
			mock.ExpectExec("INSERT INTO mobile_balance_alert_states").WithArgs("account:3").WillReturnResult(sqlmock.NewResult(0, 0))
			mock.ExpectQuery("FROM mobile_balance_alert_states WHERE identity_key = .1 FOR UPDATE").WithArgs("account:3").
				WillReturnRows(sqlmock.NewRows([]string{"snapshot_id", "low_balance_active", "low_balance_threshold", "multiplier_baseline"}).
					AddRow(int64(21), false, nil, 0.1))
			if name == "rollback" {
				mock.ExpectExec("SELECT append_mobile_upstream_rate").WithArgs("test.example", "0.1 → 0.2").WillReturnError(errors.New("写入失败"))
				mock.ExpectRollback()
			} else {
				if !snapshot.InitializeMultiplier {
					mock.ExpectExec("SELECT append_mobile_upstream_rate").WithArgs("test.example", "0.1 → 0.2").WillReturnResult(sqlmock.NewResult(0, 1))
				}
				mock.ExpectExec("UPDATE mobile_balance_alert_states").WithArgs("account:3", int64(22), false, nil, 0.2).
					WillReturnResult(sqlmock.NewResult(0, 1))
				mock.ExpectCommit()
			}
			err = (&balanceCenterRepository{db: db}).CaptureMobileBalanceAlerts(context.Background(), snapshot, 5)
			if name == "rollback" {
				require.ErrorContains(t, err, "写入失败")
			} else {
				require.NoError(t, err)
			}
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
