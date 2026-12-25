package service

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const SettingKeyAPIKeyRoutingEnabled = "api_key_routing_enabled"

var ErrKeyRoutingPaused = infraerrors.ServiceUnavailable("KEY_ROUTING_PAUSED", "智能分组与多组路由暂不可用，请稍后重试或使用普通单组密钥")

// 独立于密钥鉴权快照，跨节点短缓存；同进程读写串行，防止旧读覆盖刚保存的开关。
type keyRoutingSwitch struct {
	mu      sync.Mutex
	until   time.Time
	enabled bool
}

func (s *SettingService) GetKeyRoutingEnabled(ctx context.Context) (bool, error) {
	raw, err := s.settingRepo.GetValue(ctx, SettingKeyAPIKeyRoutingEnabled)
	if errors.Is(err, ErrSettingNotFound) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if raw != "true" && raw != "false" {
		return false, errors.New("密钥路由开关配置无效")
	}
	return raw == "true", nil
}

func (s *SettingService) SetKeyRoutingEnabled(ctx context.Context, enabled bool) error {
	c := &s.keyRoutingSwitch
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := s.settingRepo.Set(ctx, SettingKeyAPIKeyRoutingEnabled, strconv.FormatBool(enabled)); err != nil {
		return err
	}
	c.enabled, c.until = enabled, time.Now().Add(time.Second)
	return nil
}

func (s *APIKeyService) KeyRoutingEnabled(ctx context.Context) bool {
	if s == nil {
		return false
	}
	if s.routingSettings == nil {
		// 独立构造的服务没有设置仓库；应用由 ProvideAPIKeyService 注入。
		return true
	}
	c := &s.routingSettings.keyRoutingSwitch
	c.mu.Lock()
	defer c.mu.Unlock()
	if !time.Now().Before(c.until) {
		// 读取失败时只暂停新路由，不允许按锚点分组放行。
		readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		enabled, err := s.routingSettings.GetKeyRoutingEnabled(readCtx)
		c.enabled, c.until = err == nil && enabled, time.Now().Add(time.Second)
	}
	return c.enabled
}
