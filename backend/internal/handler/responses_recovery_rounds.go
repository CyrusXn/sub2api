package handler

import (
	"context"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const responsesRecoveryMaxRounds = 3 // 首轮遍历 + 两轮补试，不限制每轮能尝试几个账号。

func beginResponsesRecoveryAttempt(recovery *service.ResponsesTextRecovery, c *gin.Context, ctx context.Context, cfg *config.Config, account *service.Account) (context.Context, func(error) error) {
	if recovery != nil && cfg != nil {
		switch account.Platform {
		case service.PlatformOpenAI, service.PlatformGrok, service.PlatformAnthropic, service.PlatformGemini:
			return recovery.BeginAttempt(c, ctx, account, time.Duration(cfg.Gateway.ResponsesTextRecoveryFirstTextTimeoutSeconds)*time.Second,
				time.Duration(cfg.Gateway.ResponsesTextRecoveryIdleTimeoutSeconds)*time.Second)
		}
	}
	return ctx, func(err error) error { return err }
}

func isResponsesRecoveryTimeout(err error) bool {
	var failure *service.UpstreamFailoverError
	return errors.As(err, &failure) && service.IsResponsesRecoveryTimeout(failure)
}

type responsesRecoveryRounds struct {
	retries       int
	failed        map[int64]responsesRecoveryRetry
	compatGateway *service.GatewayService
}

type responsesRecoveryRetry struct {
	account *service.Account
	gateway *service.OpenAIGatewayService
	model   string
	readyAt time.Time
}

func (r *responsesRecoveryRounds) record(account *service.Account, failure *service.UpstreamFailoverError, gateway *service.OpenAIGatewayService, model string) {
	delay, retryable := service.ResponsesRecoveryRoundRetryDelay(failure)
	if !retryable || !account.IsActive() || !account.Schedulable {
		return
	}
	if r.failed == nil {
		r.failed = make(map[int64]responsesRecoveryRetry)
	}
	r.failed[account.ID] = responsesRecoveryRetry{account, gateway, model, time.Now().Add(delay)}
}

func (r *responsesRecoveryRounds) next(ctx context.Context, selectErr error, excluded map[int64]struct{}) bool {
	if r.retries >= responsesRecoveryMaxRounds-1 || !errors.Is(selectErr, service.ErrNoAvailableAccounts) || ctx.Err() != nil {
		return false
	}
	now := time.Now()
	cutoff := now.Add(maxRequestScopedRetryDelay)
	if deadline, ok := ctx.Deadline(); ok && deadline.Before(cutoff) {
		cutoff = deadline
	}
	readyIDs := make([]int64, 0, len(r.failed))
	restartAt := now.Add(sameAccountRetryDelay << r.retries)
	var compatIDs []int64
	if r.compatGateway != nil {
		for id, retry := range r.failed {
			if _, wasExcluded := excluded[id]; wasExcluded && retry.readyAt.Before(cutoff) && retry.account.Platform != service.PlatformOpenAI && retry.account.Platform != service.PlatformGrok {
				compatIDs = append(compatIDs, id)
			}
		}
	}
	// Claude/Gemini 可直接持久化冷却，失败时的账号快照不一定已更新。
	var fresh map[int64]*service.Account
	if len(compatIDs) > 0 {
		lookupCtx, cancel := context.WithDeadline(ctx, cutoff)
		fresh = r.compatGateway.ResponsesRecoveryAccountStates(lookupCtx, compatIDs)
		cancel()
	}
	for id, retry := range r.failed {
		if _, wasExcluded := excluded[id]; !wasExcluded {
			continue
		}
		ready := retry.readyAt
		account := retry.account
		if fresh != nil && account.Platform != service.PlatformOpenAI && account.Platform != service.PlatformGrok {
			account = fresh[id]
			if account == nil || !account.IsActive() || !account.Schedulable {
				continue
			}
		}
		if cooled := retry.gateway.ResponsesRecoveryCooldownUntil(account, retry.model); cooled.After(ready) {
			ready = cooled
		}
		if !ready.Before(cutoff) {
			continue
		}
		readyIDs = append(readyIDs, id)
		if ready.After(restartAt) {
			restartAt = ready
		}
	}
	// 一轮内放回短冷却账号；不提前解除 Retry-After，也不等长冷却堵住连接。
	if len(readyIDs) == 0 || !restartAt.Before(cutoff) {
		return false
	}
	if !sleepWithContext(ctx, time.Until(restartAt)) || ctx.Err() != nil {
		return false
	}
	r.retries++
	for _, id := range readyIDs {
		delete(excluded, id)
		delete(r.failed, id)
	}
	return true
}
