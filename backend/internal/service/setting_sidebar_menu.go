package service

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	SettingKeySidebarPersonalVisibility = "sidebar_personal_visibility"
	SettingKeySidebarAdminVisibility    = "sidebar_admin_visibility"
)

var sidebarMenuKeyPattern = regexp.MustCompile(`^/([a-zA-Z0-9_-]+/)*[a-zA-Z0-9_-]+(#group)?$`)

type SidebarMenuVisibility map[string]string

func ParseSidebarMenuVisibility(raw string) SidebarMenuVisibility {
	var rules SidebarMenuVisibility
	if json.Unmarshal([]byte(raw), &rules) != nil || rules == nil {
		return SidebarMenuVisibility{}
	}
	return rules
}

// 仅修改当前编辑的菜单范围，避免覆盖另一组或触发通用设置的其他写入。
func (s *SettingService) UpdateSidebarMenuVisibility(ctx context.Context, scope string, rules SidebarMenuVisibility) error {
	key := SettingKeySidebarPersonalVisibility
	if scope == "admin" {
		key = SettingKeySidebarAdminVisibility
	} else if scope != "personal" {
		return infraerrors.BadRequest("SIDEBAR_MENU_SCOPE", "Invalid sidebar menu scope")
	}
	if len(rules) > 200 {
		return infraerrors.BadRequest("SIDEBAR_MENU_RULES", "Too many sidebar menu rules")
	}
	for path, mode := range rules {
		if len(path) > 128 || !sidebarMenuKeyPattern.MatchString(path) || path == "/admin/settings" ||
			(scope == "personal" && (path == "/admin" || strings.HasPrefix(path, "/admin/"))) ||
			(mode != "all" && !(scope == "personal" && (mode == "user" || (mode == "show" && path == "/channel-status")))) {
			return infraerrors.BadRequest("SIDEBAR_MENU_RULES", "Invalid sidebar menu rule")
		}
	}
	encoded, err := json.Marshal(rules)
	if err != nil {
		return err
	}
	if err = s.settingRepo.Set(ctx, key, string(encoded)); err != nil {
		return err
	}
	if s.onUpdate != nil {
		s.onUpdate()
	}
	return nil
}
