//go:build unit

package handler

import (
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestShowKeyGuide(t *testing.T) {
	now := time.Now()
	user := &service.User{Role: service.RoleUser}
	require.True(t, showKeyGuide(user, now))
	last := now.Add(-30 * 24 * time.Hour)
	user.LastLoginAt = &last
	require.True(t, showKeyGuide(user, now))
	last = last.Add(time.Second)
	require.False(t, showKeyGuide(user, now))
	user.Role = service.RoleAdmin
	user.LastLoginAt = nil
	require.False(t, showKeyGuide(user, now))
}
