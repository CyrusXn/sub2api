package repository

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/enttest"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

func TestAnnouncementRepositoryListActive_OnlyReturnsUserNotices(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	_, err = db.ExecContext(ctx, "PRAGMA foreign_keys = ON")
	require.NoError(t, err)
	client := enttest.NewClient(t, enttest.WithOptions(dbent.Driver(entsql.OpenDB(dialect.SQLite, db))))
	t.Cleanup(func() { _ = client.Close() })
	repo := NewAnnouncementRepository(client)

	now := time.Now().UTC()
	future := now.Add(time.Hour)
	insert := func(title, status string, startsAt, endsAt *time.Time) int64 {
		t.Helper()
		a := &service.Announcement{
			Title: title, Content: title, Status: status, NotifyMode: service.AnnouncementNotifyModeSilent,
			StartsAt: startsAt, EndsAt: endsAt,
		}
		require.NoError(t, repo.Create(ctx, a))
		return a.ID
	}
	oldNotice := insert("原公告", service.AnnouncementStatusActive, nil, nil)
	for i := 0; i < 205; i++ {
		insert("渠道监控告警：测试分组", service.AnnouncementStatusActive, nil, nil)
	}
	newNotice := insert("关于渠道监控告警：通知说明", service.AnnouncementStatusActive, nil, nil)
	newAlert := insert("渠道监控告警：新分组", service.AnnouncementStatusActive, nil, nil)
	insert("草稿", service.AnnouncementStatusDraft, nil, nil)
	insert("归档", service.AnnouncementStatusArchived, nil, nil)
	insert("未生效", service.AnnouncementStatusActive, &future, nil)
	insert("已过期", service.AnnouncementStatusActive, nil, &now)

	items, err := repo.ListActive(ctx, now, false)
	require.NoError(t, err)
	got := make([]int64, 0, len(items))
	for _, item := range items {
		got = append(got, item.ID)
	}
	require.Equal(t, []int64{newNotice, oldNotice}, got)
	adminItems, err := repo.ListActive(ctx, now, true)
	require.NoError(t, err)
	require.Len(t, adminItems, activeAnnouncementLimit+2)
	require.Equal(t, newAlert, adminItems[2].ID)
	// 过滤仅作用于用户端查询，不删除历史记录或影响管理员读取。
	alert, err := repo.GetByID(ctx, newAlert)
	require.NoError(t, err)
	require.Equal(t, "渠道监控告警：新分组", alert.Title)
}
