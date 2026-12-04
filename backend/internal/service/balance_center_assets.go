package service

import (
	"context"
	"errors"
	"math"
)

// BalanceCenterAsset 仅描述上游现金余额；已停用的鱼鱼订阅不再作为资产或成本来源。
type BalanceCenterAsset struct {
	SiteID        int64    `json:"site_id"`
	SiteName      string   `json:"site_name"`
	Domain        string   `json:"domain"`
	AccountID     *int64   `json:"account_id"`
	ManualBalance *float64 `json:"manual_balance"`
	CashBalance   *float64 `json:"cash_balance"`
	TotalBalance  *float64 `json:"total_balance"`
	BalanceKnown  bool     `json:"balance_known"`
}

type BalanceCenterAssetRepository interface {
	ListBalanceCenterAssets(context.Context) ([]BalanceCenterAsset, error)
	SaveBalanceCenterAsset(context.Context, *BalanceCenterAsset) error
}

func (s *BalanceCenterService) assetRepository() (BalanceCenterAssetRepository, error) {
	r, ok := s.repository.(BalanceCenterAssetRepository)
	if !ok {
		return nil, errors.New("资产仓储不可用")
	}
	return r, nil
}

func (s *BalanceCenterService) ListAssets(ctx context.Context) ([]BalanceCenterAsset, error) {
	r, err := s.assetRepository()
	if err != nil {
		return nil, err
	}
	return r.ListBalanceCenterAssets(ctx)
}

func (s *BalanceCenterService) GetAsset(ctx context.Context, id int64) (*BalanceCenterAsset, error) {
	items, err := s.ListAssets(ctx)
	if err != nil {
		return nil, err
	}
	for i := range items {
		if items[i].SiteID == id {
			return &items[i], nil
		}
	}
	return nil, errors.New("站点资产不存在")
}

func (s *BalanceCenterService) SaveAsset(ctx context.Context, a *BalanceCenterAsset) error {
	if a == nil || a.SiteID <= 0 {
		return errors.New("资产配置无效")
	}
	if a.ManualBalance != nil && (math.IsNaN(*a.ManualBalance) || math.IsInf(*a.ManualBalance, 0) || *a.ManualBalance < 0) {
		return errors.New("手工现金余额必须是非负数")
	}
	if _, err := s.GetAsset(ctx, a.SiteID); err != nil {
		return err
	}
	r, err := s.assetRepository()
	if err != nil {
		return err
	}
	return r.SaveBalanceCenterAsset(ctx, a)
}
