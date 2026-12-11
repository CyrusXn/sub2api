package service

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/shopspring/decimal"
)

// DesktopBalanceNotice 不返回密钥、请求内容或邮箱；epoch 用于在计数过期后重新对齐浏览器游标。
type DesktopBalanceNotice struct {
	Stage      int    `json:"stage"`
	Epoch      string `json:"epoch"`
	Rejections int64  `json:"rejections"`
}

const desktopBalanceRejectionRetention = 7 * 24 * time.Hour

// 不存每条请求的正文；计数原子 +1，仍可让客户端逐条提醒，且空间不随请求量增长。
var countDesktopBalanceRejection = redis.NewScript(`
redis.call('HSETNX', KEYS[1], 'epoch', ARGV[1])
redis.call('HINCRBY', KEYS[1], 'rejections', 1)
redis.call('EXPIRE', KEYS[1], ARGV[2])
return 1
`)

func desktopBalanceKey(userID int64) string {
	return "desktop:balance:rejections:" + strconv.FormatInt(userID, 10)
}

func (s *BalanceNotifyService) recordDesktopBalanceRejection(ctx context.Context, userID int64) {
	if s.redisClient == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 200*time.Millisecond)
	defer cancel()
	if err := countDesktopBalanceRejection.Run(ctx, s.redisClient, []string{desktopBalanceKey(userID)}, uuid.NewString(), int64(desktopBalanceRejectionRetention.Seconds())).Err(); err != nil {
		slog.Warn("余额不足桌面提醒计数失败", "user_id", userID)
	}
}

func desktopBalanceStage(balance, cnyRechargeMultiplier float64) int {
	if balance <= 0 {
		return 3
	}
	// 站内余额以 USD 记账；人民币阈值使用站内基础充值倍率，不混用订阅汇率和活动赠金。
	credit := decimal.NewFromFloat(balance)
	rate := decimal.NewFromFloat(normalizeBalanceRechargeMultiplier(cnyRechargeMultiplier))
	if credit.LessThan(rate.Mul(decimal.NewFromInt(5))) {
		return 2
	}
	if credit.LessThan(rate.Mul(decimal.NewFromInt(10))) {
		return 1
	}
	return 0
}

func (s *BalanceNotifyService) DesktopBalanceNotice(ctx context.Context, userID int64, balance float64) (DesktopBalanceNotice, error) {
	var notice DesktopBalanceNotice
	rate := defaultBalanceRechargeMultiplier
	if s != nil && s.settingRepo != nil && balance > 0 {
		value, err := s.settingRepo.GetValue(ctx, SettingBalanceRechargeMult)
		if err != nil && !errors.Is(err, ErrSettingNotFound) {
			return notice, err
		}
		rate = pcParseFloat(value, defaultBalanceRechargeMultiplier)
	}
	notice.Stage = desktopBalanceStage(balance, rate)
	if s == nil || s.redisClient == nil {
		return notice, nil
	}
	values, err := s.redisClient.HMGet(ctx, desktopBalanceKey(userID), "epoch", "rejections").Result()
	if err != nil {
		return notice, err
	}
	notice.Epoch, _ = values[0].(string)
	if count, ok := values[1].(string); ok {
		notice.Rejections, err = strconv.ParseInt(count, 10, 64)
	}
	return notice, err
}

func (s *BillingCacheService) GetDesktopBalanceNotice(ctx context.Context, userID int64) (DesktopBalanceNotice, error) {
	balance, err := s.GetUserBalance(ctx, userID)
	if err != nil {
		return DesktopBalanceNotice{}, err
	}
	notice, err := s.balanceNotifyService.DesktopBalanceNotice(ctx, userID, balance)
	if s.balanceBelowEligibilityThreshold(balance) {
		notice.Stage = 3
	}
	return notice, err
}
