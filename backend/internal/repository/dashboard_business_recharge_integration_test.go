//go:build integration

package repository

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/stretchr/testify/require"
)

// 临时表遮蔽同名正式表，所有变更随测试事务回滚。
const businessRechargeFixtureSQL = `
CREATE TEMP TABLE users (id bigint PRIMARY KEY, email text, created_at timestamptz DEFAULT '2026-10-31 00:00:00+08', deleted_at timestamptz, username text, balance numeric DEFAULT 0, total_recharged numeric DEFAULT 0);
CREATE TEMP TABLE accounts (id bigint PRIMARY KEY, rate_multiplier numeric, extra jsonb);
CREATE TEMP TABLE redeem_codes (id bigint PRIMARY KEY, used_by bigint, used_at timestamptz, status text, type text, value numeric);
CREATE TEMP TABLE usage_logs (
 id bigint PRIMARY KEY, user_id bigint, account_id bigint, created_at timestamptz,
 actual_cost numeric DEFAULT 0, total_cost numeric DEFAULT 0, account_stats_cost numeric,
 account_rate_multiplier numeric, upstream_cost_base numeric, upstream_group_rate_multiplier numeric
);
CREATE TEMP TABLE usage_dashboard_daily (
 bucket_date date PRIMARY KEY, total_requests bigint DEFAULT 0,
 input_tokens bigint DEFAULT 0, output_tokens bigint DEFAULT 0,
 cache_creation_tokens bigint DEFAULT 0, cache_read_tokens bigint DEFAULT 0,
 total_cost numeric DEFAULT 0, actual_cost numeric DEFAULT 0, account_cost numeric DEFAULT 0,
 total_duration_ms bigint DEFAULT 0, active_users bigint DEFAULT 0
);
CREATE TEMP TABLE usage_dashboard_daily_users (bucket_date date, user_id bigint, PRIMARY KEY (bucket_date, user_id));
CREATE TEMP TABLE usage_dashboard_hourly (bucket_start timestamptz PRIMARY KEY, total_requests bigint, active_users bigint);
CREATE TEMP TABLE usage_dashboard_hourly_users (bucket_start timestamptz, user_id bigint, PRIMARY KEY (bucket_start, user_id));
CREATE TEMP TABLE dashboard_business_daily (
 bucket_date date PRIMARY KEY, recharge_amount numeric DEFAULT 0,
 total_requests bigint DEFAULT 0, input_tokens bigint DEFAULT 0, output_tokens bigint DEFAULT 0,
 cache_creation_tokens bigint DEFAULT 0, cache_read_tokens bigint DEFAULT 0,
 total_cost numeric DEFAULT 0, actual_cost numeric DEFAULT 0, account_cost numeric DEFAULT 0,
 admin_actual_cost numeric DEFAULT 0, admin_account_cost numeric DEFAULT 0,
 upstream_cost numeric DEFAULT 0, admin_upstream_cost numeric DEFAULT 0,
 total_duration_ms bigint DEFAULT 0, computed_at timestamptz, finalized_at timestamptz
);
INSERT INTO users (id, email) VALUES (1, ' CYRUSXN@163.COM '), (2, 'normal@example.com'), (3, 'admin@example.com'), (4, 'cyrusxn+test@163.com');
INSERT INTO redeem_codes VALUES
 (1, 1, '2026-11-01 00:00:00+08', 'used', 'admin_balance', 1000),
 (2, 2, '2026-11-01 00:00:00+08', 'used', 'balance', 50),
 (3, 3, '2026-11-01 00:00:00+08', 'used', 'balance', 500),
 (4, 2, '2026-11-01 00:00:00+08', 'used', 'balance', 1),
 (5, 1, '2026-11-02 00:00:00+08', 'used', 'balance', 300),
 (6, 4, '2026-11-01 00:00:00+08', 'used', 'balance', 10);
INSERT INTO usage_logs (id, user_id, created_at, actual_cost) VALUES
 (1, 1, '2026-11-01 23:59:59.999999+08', 0.5),
 (2, 1, '2026-11-02 00:00:00+08', 2.5),
 (3, 2, '2026-11-01 12:00:00+08', 30);
INSERT INTO dashboard_business_daily (bucket_date, recharge_amount, total_requests, actual_cost, finalized_at) VALUES
 ('2026-09-01', 1234, 99, 99, '2026-10-01 00:00:00+08'),
 ('2026-11-01', 1060, 2, 30.5, '2026-11-03 00:00:00+08'),
 ('2026-11-02', 300, 1, 2.5, NULL),
 ('2026-11-03', 999, 0, 0, NULL);
INSERT INTO usage_dashboard_daily (bucket_date, total_requests, actual_cost) VALUES
 ('2026-11-01', 2, 30.5), ('2026-11-02', 1, 2.5);
`

const businessRechargeUnrelatedMissingHistorySQL = `
INSERT INTO dashboard_business_daily (bucket_date, recharge_amount, total_requests) VALUES ('2026-10-31', 88, 5);
INSERT INTO usage_dashboard_daily (bucket_date, total_requests, active_users) VALUES ('2026-10-31', 5, 1);
INSERT INTO usage_dashboard_daily_users VALUES ('2026-10-31', 2);
INSERT INTO usage_dashboard_hourly VALUES ('2026-10-31 10:00:00+08', 3, 1), ('2026-10-31 11:00:00+08', 2, 1);
INSERT INTO usage_dashboard_hourly_users VALUES ('2026-10-31 10:00:00+08', 2), ('2026-10-31 11:00:00+08', 2);
`

func TestBusinessRechargeMigrationUsesCompleteHistoricalActivityIndex(t *testing.T) {
	for _, tc := range []struct {
		name    string
		change  string
		blocked bool
	}{
		{name: "其他用户缺失且完整小时索引证明测试账号未使用"},
		{name: "日活索引残缺但小时记录显示测试账号曾使用则拒绝回填", change: `INSERT INTO usage_dashboard_hourly_users VALUES ('2026-10-31 10:00:00+08', 1); UPDATE usage_dashboard_hourly SET active_users=2 WHERE bucket_start='2026-10-31 10:00:00+08'`, blocked: true},
		{name: "小时活跃索引缺失则拒绝回填", change: `DELETE FROM usage_dashboard_hourly_users WHERE bucket_start='2026-10-31 10:00:00+08'`, blocked: true},
		{name: "小时汇总请求少于固化历史则拒绝回填", change: `UPDATE usage_dashboard_hourly SET total_requests=1 WHERE bucket_start='2026-10-31 10:00:00+08'`, blocked: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			tx, err := integrationDB.BeginTx(ctx, nil)
			require.NoError(t, err)
			defer tx.Rollback()
			_, err = tx.ExecContext(ctx, businessRechargeFixtureSQL+businessRechargeUnrelatedMissingHistorySQL+tc.change)
			require.NoError(t, err)
			migration, err := migrations.FS.ReadFile("266_business_test_account_recharge.sql")
			require.NoError(t, err)
			_, err = tx.ExecContext(ctx, string(migration))
			if tc.blocked {
				require.ErrorContains(t, err, "经营历史使用明细不完整")
			} else {
				require.NoError(t, err)
				var amount float64
				require.NoError(t, tx.QueryRowContext(ctx, `SELECT recharge_amount FROM dashboard_business_daily WHERE bucket_date='2026-10-31'`).Scan(&amount))
				require.Equal(t, float64(88), amount)
			}
		})
	}
}

func TestBusinessRechargeMigrationAndAggregation(t *testing.T) {
	previousTimezone := timezone.Name()
	require.NoError(t, timezone.Init("Asia/Shanghai"))
	t.Cleanup(func() { require.NoError(t, timezone.Init(previousTimezone)) })
	ctx := context.Background()
	tx, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, businessRechargeFixtureSQL)
	require.NoError(t, err)
	migration, err := migrations.FS.ReadFile("266_business_test_account_recharge.sql")
	require.NoError(t, err)
	for range 2 {
		_, err = tx.ExecContext(ctx, string(migration))
		require.NoError(t, err)
	}
	assertRecharge := func(date string, expected float64) {
		t.Helper()
		var amount float64
		require.NoError(t, tx.QueryRowContext(ctx, `SELECT recharge_amount FROM dashboard_business_daily WHERE bucket_date = $1::date`, date).Scan(&amount))
		require.InDelta(t, expected, amount, 1e-8)
	}
	assertRecharge("2026-11-01", 60.5)
	assertRecharge("2026-11-02", 2.5)
	assertRecharge("2026-11-03", 999)
	assertRecharge("2026-09-01", 1234)
	var originalRecharge float64
	require.NoError(t, tx.QueryRowContext(ctx, `SELECT value FROM redeem_codes WHERE id = 1`).Scan(&originalRecharge))
	require.Equal(t, float64(1000), originalRecharge)
	var finalized bool
	require.NoError(t, tx.QueryRowContext(ctx, `SELECT finalized_at IS NOT NULL FROM dashboard_business_daily WHERE bucket_date = '2026-11-01'`).Scan(&finalized))
	require.True(t, finalized)

	// 保留旧迁移断言，同时验证新口径不会将特殊账号消费算成充值。
	installBusinessRechargeTestView(t, ctx, tx)
	_, err = tx.ExecContext(ctx, `UPDATE dashboard_business_daily SET finalized_at = NULL WHERE bucket_date >= '2026-11-01'`)
	require.NoError(t, err)
	repo := newDashboardAggregationRepositoryWithSQL(tx)
	loc := time.FixedZone("CST", 8*60*60)
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, loc)
	require.NoError(t, repo.upsertBusinessDailyAggregates(ctx, start, start.AddDate(0, 0, 2)))
	assertRecharge("2026-11-01", 60)
	assertRecharge("2026-11-02", 0)
	_, err = tx.ExecContext(ctx, `UPDATE dashboard_business_daily SET finalized_at = NOW() WHERE bucket_date = '2026-11-01'`)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `DELETE FROM usage_logs WHERE id = 1`)
	require.NoError(t, err)
	require.NoError(t, repo.upsertBusinessDailyAggregates(ctx, start, start.AddDate(0, 0, 1)))
	assertRecharge("2026-11-01", 60)
	_, err = tx.ExecContext(ctx, string(migration))
	require.ErrorContains(t, err, "经营历史使用明细不完整")
}

func TestBusinessRechargePriorDailyCorrectionDoesNotHideRealPayments(t *testing.T) {
	previousTimezone := timezone.Name()
	require.NoError(t, timezone.Init("Asia/Shanghai"))
	t.Cleanup(func() { require.NoError(t, timezone.Init(previousTimezone)) })
	ctx := context.Background()
	tx, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, businessRechargeFixtureSQL)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `
INSERT INTO users (id, email) VALUES (5, '1002137535@qq.com');
INSERT INTO redeem_codes VALUES
 (7, 5, '2026-11-02 01:00:00+08', 'used', 'admin_balance', 5000),
 (8, 5, '2026-11-03 01:00:00+08', 'used', 'admin_balance', 2000);
UPDATE dashboard_business_daily SET recharge_amount = 5300 WHERE bucket_date = '2026-11-02';
UPDATE dashboard_business_daily SET recharge_amount = 2999 WHERE bucket_date = '2026-11-03';`)
	require.NoError(t, err)
	migration, err := migrations.FS.ReadFile("268_business_credit_recharge_exclusion.sql")
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, string(migration))
	require.NoError(t, err)

	var initialDayAmount, laterDayAmount float64
	require.NoError(t, tx.QueryRowContext(ctx, `SELECT recharge_amount FROM dashboard_business_daily WHERE bucket_date='2026-11-02'`).Scan(&initialDayAmount))
	require.NoError(t, tx.QueryRowContext(ctx, `SELECT recharge_amount FROM dashboard_business_daily WHERE bucket_date='2026-11-03'`).Scan(&laterDayAmount))
	require.Equal(t, float64(300), initialDayAmount)
	require.Equal(t, float64(2999), laterDayAmount)

	_, err = tx.ExecContext(ctx, `UPDATE dashboard_business_daily SET finalized_at = NULL WHERE bucket_date >= '2026-11-02'`)
	require.NoError(t, err)
	installBusinessRechargeTestView(t, ctx, tx)
	repo := newDashboardAggregationRepositoryWithSQL(tx)
	start := time.Date(2026, 11, 2, 0, 0, 0, 0, time.FixedZone("CST", 8*60*60))
	require.NoError(t, repo.upsertBusinessDailyAggregates(ctx, start, start.AddDate(0, 0, 2)))
	require.NoError(t, tx.QueryRowContext(ctx, `SELECT recharge_amount FROM dashboard_business_daily WHERE bucket_date='2026-11-02'`).Scan(&initialDayAmount))
	// 旧日桶无需改写；新报表按凭证核算，不扩大旧迁移的历史日桶修正。
	require.NoError(t, tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount), 0) FROM dashboard_business_user_recharges WHERE occurred_at >= '2026-11-03 00:00:00+08' AND occurred_at < '2026-11-04 00:00:00+08'`).Scan(&laterDayAmount))
	require.Equal(t, float64(5000), initialDayAmount)
	require.Equal(t, float64(2000), laterDayAmount)
}

func installBusinessRechargeTestView(t *testing.T, ctx context.Context, tx *sql.Tx) {
	t.Helper()
	migration, err := migrations.FS.ReadFile("281_business_merchant_withdrawals.sql")
	require.NoError(t, err)
	query := strings.ReplaceAll(strings.Replace(string(migration), "CREATE TABLE ", "CREATE TEMP TABLE ", 1), "CREATE VIEW ", "CREATE TEMP VIEW ")
	_, err = tx.ExecContext(ctx, query)
	require.NoError(t, err)
}

func TestBusinessWithdrawalLedgerIsIdempotentAndDoesNotCreditWallet(t *testing.T) {
	ctx := context.Background()
	tx, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, businessRechargeFixtureSQL+`
 INSERT INTO users(id,email,balance,total_recharged) VALUES (5,'1002137535@qq.com',4000,5000);
 UPDATE users SET balance=123,total_recharged=1000 WHERE id=1;
 UPDATE users SET balance=20,total_recharged=50 WHERE id=2;
	 INSERT INTO redeem_codes VALUES
	 (2072,5,'2026-11-08 17:38:54.092677+08','used','admin_balance',4500),
	 (2074,5,'2026-11-09 09:36:34.205794+08','used','admin_balance',500);`)
	require.NoError(t, err)
	installBusinessRechargeTestView(t, ctx, tx)
	repo := newDashboardAggregationRepositoryWithSQL(tx)
	loc := time.FixedZone("CST", 8*3600)
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, loc)
	entries := []service.BusinessWithdrawal{{ID: 13, Amount: "300.000000", OccurredAt: start.Add(15 * time.Hour)}}
	for range 2 {
		require.NoError(t, repo.StoreBusinessWithdrawals(ctx, entries))
	}
	recharges, err := repo.ListBusinessUserEntries(ctx, start, start.AddDate(0, 0, 1), false, 50, 0)
	require.NoError(t, err)
	require.Equal(t, int64(3), recharges.Count)
	require.Equal(t, 360.0, recharges.Total)
	require.Equal(t, "merchant_withdrawal", recharges.Items[0].Source)
	balances, err := repo.ListBusinessUserEntries(ctx, start, start.AddDate(0, 0, 1), true, 50, 0)
	require.NoError(t, err)
	require.Equal(t, int64(2), balances.Count)
	require.Equal(t, 20.0, balances.Total)
	var wallet float64
	require.NoError(t, tx.QueryRowContext(ctx, "SELECT balance FROM users WHERE id=1").Scan(&wallet))
	require.Equal(t, 123.0, wallet)
}

func TestBusinessCreditExcludesOnlyTwoVouchers(t *testing.T) {
	ctx := context.Background()
	tx, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, businessRechargeFixtureSQL+`
 INSERT INTO users(id,email,balance,total_recharged) VALUES (5,'1002137535@qq.com',4200,0);
 INSERT INTO redeem_codes VALUES
 (2070,5,'2026-11-08 17:17:12.383617+08','used','admin_balance',500),
 (2072,5,'2026-11-08 17:38:54.092677+08','used','admin_balance',4500),
 (2074,5,'2026-11-09 09:36:34.205794+08','used','admin_balance',500),
 (2080,5,'2026-11-10 12:00:00+08','used','admin_balance',800);`)
	require.NoError(t, err)
	installBusinessRechargeTestView(t, ctx, tx)
	repo := newDashboardAggregationRepositoryWithSQL(tx)
	start := time.Date(2026, 11, 7, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 7)
	entries, err := repo.ListBusinessUserEntries(ctx, start, end, false, 50, 0)
	require.NoError(t, err)
	require.Equal(t, 1300.0, entries.Total)
	require.Len(t, entries.Items, 2)
	require.EqualValues(t, 2080, entries.Items[0].ID)
	require.EqualValues(t, 2070, entries.Items[1].ID)
	for _, tt := range []struct{ wallet, want float64 }{{4200, 0}, {5000, 0}, {5800, 800}} {
		_, err := tx.ExecContext(ctx, `UPDATE users SET balance=$1 WHERE id=5`, tt.wallet)
		require.NoError(t, err)
		balances, err := repo.ListBusinessUserEntries(ctx, start, end, true, 50, 0)
		require.NoError(t, err)
		require.Equal(t, tt.want, balances.Total)
		require.Len(t, balances.Items, 1)
	}
}
