package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSidebarMenuVisibility(t *testing.T) {
	repo := &panelRateLimitSettingRepo{}
	svc := &SettingService{settingRepo: repo}
	ctx := context.Background()
	updates := 0
	svc.SetOnUpdateCallback(func() { updates++ })
	require.Empty(t, ParseSidebarMenuVisibility(""))
	require.NoError(t, svc.UpdateSidebarMenuVisibility(ctx, "personal", SidebarMenuVisibility{"/usage": "user", "/keys": "all"}))
	require.NoError(t, svc.UpdateSidebarMenuVisibility(ctx, "admin", SidebarMenuVisibility{"/admin/channels#group": "all"}))
	require.Error(t, svc.UpdateSidebarMenuVisibility(ctx, "admin", SidebarMenuVisibility{"/admin/settings": "all"}))
	require.Error(t, svc.UpdateSidebarMenuVisibility(ctx, "personal", SidebarMenuVisibility{"/admin/accounts": "all"}))
	require.Error(t, svc.UpdateSidebarMenuVisibility(ctx, "admin", SidebarMenuVisibility{"/keys": "user"}))
	require.Error(t, svc.UpdateSidebarMenuVisibility(ctx, "personal", SidebarMenuVisibility{"/usage": "show"}))
	require.Error(t, svc.UpdateSidebarMenuVisibility(ctx, "invalid", nil))
	require.Equal(t, SidebarMenuVisibility{"/usage": "user", "/keys": "all"}, ParseSidebarMenuVisibility(repo.values[SettingKeySidebarPersonalVisibility]))
	require.NoError(t, svc.UpdateSidebarMenuVisibility(ctx, "personal", SidebarMenuVisibility{}))
	require.Empty(t, ParseSidebarMenuVisibility(repo.values[SettingKeySidebarPersonalVisibility]))
	require.NoError(t, svc.UpdateSidebarMenuVisibility(ctx, "personal", SidebarMenuVisibility{"/channel-status": "show"}))
	require.Equal(t, SidebarMenuVisibility{"/channel-status": "show"}, ParseSidebarMenuVisibility(repo.values[SettingKeySidebarPersonalVisibility]))
	require.Equal(t, SidebarMenuVisibility{"/admin/channels#group": "all"}, ParseSidebarMenuVisibility(repo.values[SettingKeySidebarAdminVisibility]))
	require.Equal(t, 4, updates)
}
