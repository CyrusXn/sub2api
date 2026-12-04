package migrations

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFishSubscriptionRetirementPreservesHistoricalLedgerAndKeepsCashView(t *testing.T) {
	content, err := FS.ReadFile("282_retire_fish_subscription_accounting.sql")
	require.NoError(t, err)
	sql := strings.Join(strings.Fields(string(content)), " ")
	require.Contains(t, sql, "CREATE OR REPLACE VIEW balance_center_asset_values")
	require.NotContains(t, sql, "DROP COLUMN")
	require.NotContains(t, sql, "DROP VIEW")
	require.Contains(t, sql, "0::numeric AS subscription_balance")
	require.Contains(t, sql, "cash_balance AS total_balance")
	require.NotContains(t, sql, "DELETE FROM dashboard_business_asset_daily")
}
