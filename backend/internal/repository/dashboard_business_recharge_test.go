package repository

import (
	"context"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

func TestBusinessRechargeUsesSharedLedger(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	mock.ExpectExec(`(?s)recharge AS.*FROM dashboard_business_user_recharges.*WHERE occurred_at >= \$1 AND occurred_at < \$2.*COALESCE\(recharge.recharge_amount, 0\).*WHERE dashboard_business_daily.finalized_at IS NULL`).
		WithArgs(start, start.AddDate(0, 0, 1), sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, newDashboardAggregationRepositoryWithSQL(db).upsertBusinessDailyAggregates(context.Background(), start, start.AddDate(0, 0, 1)))
	require.NoError(t, mock.ExpectationsWereMet())
}
