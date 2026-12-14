package service

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/stretchr/testify/require"
)

type announcementRepoStub struct {
	item   *Announcement
	active []Announcement
}

func (s *announcementRepoStub) Create(_ context.Context, a *Announcement) error {
	s.item = a
	return nil
}

func (s *announcementRepoStub) GetByID(_ context.Context, _ int64) (*Announcement, error) {
	if s.item == nil {
		return nil, ErrAnnouncementNotFound
	}
	return s.item, nil
}

func (s *announcementRepoStub) Update(_ context.Context, a *Announcement) error {
	s.item = a
	return nil
}

func (*announcementRepoStub) Delete(context.Context, int64) error {
	return nil
}

func (*announcementRepoStub) List(context.Context, pagination.PaginationParams, AnnouncementListFilters) ([]Announcement, *pagination.PaginationResult, error) {
	return nil, nil, nil
}

func (s *announcementRepoStub) ListActive(context.Context, time.Time, bool) ([]Announcement, error) {
	return s.active, nil
}

func (s *announcementRepoStub) ListActivePublic(context.Context, time.Time, int) ([]Announcement, error) {
	return s.active, nil
}

type announcementUserRepoStub struct{ UserRepository }

func (announcementUserRepoStub) GetByID(context.Context, int64) (*User, error) {
	return &User{ID: 1}, nil
}

func TestAnnouncementServiceMarkReadRejectsHiddenMonitoringAlert(t *testing.T) {
	repo := &announcementRepoStub{item: &Announcement{
		ID: 1, Title: MonitorAlertAnnouncementTitlePrefix + "测试分组", Status: AnnouncementStatusActive,
	}}
	svc := NewAnnouncementService(repo, nil, announcementUserRepoStub{}, nil)
	require.ErrorIs(t, svc.MarkRead(context.Background(), 1, 1), ErrAnnouncementNotFound)
}

func TestAnnouncementServiceListPublicOnlyExplicitActiveUndirected(t *testing.T) {
	now := time.Now()
	future := now.Add(time.Hour)
	expired := now.Add(-time.Hour)
	public := AnnouncementTargeting{PublicOnHome: true}
	targeted := AnnouncementTargeting{PublicOnHome: true, AnyOf: []AnnouncementConditionGroup{{AllOf: []AnnouncementCondition{{
		Type: AnnouncementConditionTypeBalance, Operator: AnnouncementOperatorGTE, Value: 0,
	}}}}}
	svc := NewAnnouncementService(&announcementRepoStub{active: []Announcement{
		{ID: 7, Status: AnnouncementStatusActive, Targeting: targeted},
		{ID: 6, Status: AnnouncementStatusActive},
		{ID: 5, Status: AnnouncementStatusDraft, Targeting: public},
		{ID: 4, Status: AnnouncementStatusArchived, Targeting: public},
		{ID: 3, Status: AnnouncementStatusActive, Targeting: public, StartsAt: &future},
		{ID: 2, Status: AnnouncementStatusActive, Targeting: public, EndsAt: &expired},
		{ID: 1, Status: AnnouncementStatusActive, Targeting: public, Title: "公开公告"},
	}}, nil, nil, nil)
	items, err := svc.ListPublic(context.Background(), true)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, int64(1), items[0].ID)
	_, err = targeted.NormalizeAndValidate()
	require.ErrorIs(t, err, ErrAnnouncementInvalidTarget)
	normalized, err := public.NormalizeAndValidate()
	require.NoError(t, err)
	require.True(t, normalized.PublicOnHome)
}

func TestAnnouncementServiceCreateRejectsEqualStartEndTimes(t *testing.T) {
	repo := &announcementRepoStub{}
	svc := NewAnnouncementService(repo, nil, nil, nil)
	now := time.Unix(1776790020, 0)

	_, err := svc.Create(context.Background(), &CreateAnnouncementInput{
		Title:      "公告",
		Content:    "内容",
		Status:     AnnouncementStatusActive,
		NotifyMode: AnnouncementNotifyModePopup,
		StartsAt:   &now,
		EndsAt:     &now,
	})
	require.ErrorIs(t, err, ErrAnnouncementInvalidSchedule)
}

func TestAnnouncementServiceUpdateRejectsEqualStartEndTimes(t *testing.T) {
	repo := &announcementRepoStub{
		item: &Announcement{
			ID:         1,
			Title:      "公告",
			Content:    "内容",
			Status:     AnnouncementStatusActive,
			NotifyMode: AnnouncementNotifyModePopup,
		},
	}
	svc := NewAnnouncementService(repo, nil, nil, nil)
	now := time.Unix(1776790020, 0)
	startsAt := &now
	endsAt := &now

	_, err := svc.Update(context.Background(), 1, &UpdateAnnouncementInput{
		StartsAt: &startsAt,
		EndsAt:   &endsAt,
	})
	require.ErrorIs(t, err, ErrAnnouncementInvalidSchedule)
}
