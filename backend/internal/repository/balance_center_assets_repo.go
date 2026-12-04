package repository

import (
	"context"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *balanceCenterRepository) ListBalanceCenterAssets(ctx context.Context) ([]service.BalanceCenterAsset, error) {
	// 资产视图与经营历史共享同一现金余额口径。
	rows, err := r.db.QueryContext(ctx, `SELECT s.id,COALESCE(NULLIF(s.display_name,''),s.name),s.normalized_domain,
 (SELECT MIN(a.id) FROM balance_center_account_bindings b JOIN accounts a ON a.id=b.account_id WHERE b.site_id=s.id AND a.deleted_at IS NULL),
 c.manual_balance,v.cash_balance,v.total_balance,v.balance_known
 FROM balance_center_sites s LEFT JOIN balance_center_asset_settings c ON c.site_id=s.id
 JOIN balance_center_asset_values v ON v.site_id=s.id ORDER BY s.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]service.BalanceCenterAsset, 0)
	for rows.Next() {
		var a service.BalanceCenterAsset
		if err := rows.Scan(&a.SiteID, &a.SiteName, &a.Domain, &a.AccountID, &a.ManualBalance, &a.CashBalance, &a.TotalBalance, &a.BalanceKnown); err != nil {
			return nil, err
		}
		items = append(items, a)
	}
	return items, rows.Err()
}

func (r *balanceCenterRepository) SaveBalanceCenterAsset(ctx context.Context, a *service.BalanceCenterAsset) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO balance_center_asset_settings(site_id,manual_balance)
 VALUES($1,$2) ON CONFLICT(site_id) DO UPDATE SET manual_balance=EXCLUDED.manual_balance,updated_at=NOW()`, a.SiteID, a.ManualBalance)
	return err
}
