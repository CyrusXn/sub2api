package repository

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *dashboardAggregationRepository) StoreBusinessWithdrawals(ctx context.Context, entries []service.BusinessWithdrawal) error {
	raw, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	var matched int
	err = scanSingleRow(ctx, r.sql, `WITH target AS (
  SELECT id FROM users WHERE deleted_at IS NULL AND LOWER(TRIM(email)) = 'cyrusxn@163.com'
 ), inserted AS (
  INSERT INTO business_merchant_withdrawals(withdrawal_id,user_id,occurred_at,amount)
  SELECT i.id, t.id, i.created_at, i.amount FROM target t
  CROSS JOIN jsonb_to_recordset($1::jsonb) AS i(id bigint, created_at timestamptz, amount numeric)
  WHERE (SELECT COUNT(*) FROM target) = 1
  ON CONFLICT (withdrawal_id) DO NOTHING
 ) SELECT COUNT(*) FROM target`, []any{string(raw)}, &matched)
	if err != nil {
		return err
	}
	if matched != 1 {
		return errors.New("未找到唯一提现收入归属账号")
	}
	return nil
}

func (r *dashboardAggregationRepository) ListBusinessUserEntries(ctx context.Context, start, end time.Time, balances bool, limit, offset int) (*service.BusinessUserEntries, error) {
	query := `SELECT r.entry_id, r.source, COALESCE(u.email,''), COALESCE(u.username,''), r.occurred_at, r.amount,
   COUNT(*) OVER(), SUM(r.amount) OVER()
  FROM dashboard_business_user_recharges r LEFT JOIN users u ON u.id = r.user_id
  WHERE r.occurred_at >= $1 AND r.occurred_at < $2
  ORDER BY r.occurred_at DESC, r.source, r.entry_id DESC LIMIT $3 OFFSET $4`
	args := []any{start, end, limit, offset}
	if balances {
		query = `SELECT id, 'balance', email, COALESCE(username,''), NULL::timestamptz, balance,
    COUNT(*) OVER(), SUM(balance) OVER()
   FROM dashboard_business_user_balances ORDER BY balance DESC,id LIMIT $1 OFFSET $2`
		args = []any{limit, offset}
	}
	rows, err := r.sql.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := &service.BusinessUserEntries{Items: make([]service.BusinessUserEntry, 0)}
	for rows.Next() {
		var entry service.BusinessUserEntry
		if err := rows.Scan(&entry.ID, &entry.Source, &entry.Email, &entry.Username, &entry.OccurredAt, &entry.Amount, &result.Count, &result.Total); err != nil {
			return nil, err
		}
		result.Items = append(result.Items, entry)
	}
	return result, rows.Err()
}
