package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type homeAnnouncementRepo struct {
	service.AnnouncementRepository
	items []service.Announcement
}

func (r homeAnnouncementRepo) ListActivePublic(context.Context, time.Time, int) ([]service.Announcement, error) {
	return r.items, nil
}

func TestAnnouncementAnonymousHomeResponse(t *testing.T) {
	created := time.Now().Add(-2 * time.Hour).UTC()
	published := created.Add(time.Hour)
	public := service.AnnouncementTargeting{PublicOnHome: true}
	repo := homeAnnouncementRepo{items: []service.Announcement{
		{ID: 1, Title: "站内公告", Status: service.AnnouncementStatusActive},
		{ID: 2, Title: "定向公告", Status: service.AnnouncementStatusActive,
			Targeting: service.AnnouncementTargeting{PublicOnHome: true, AnyOf: []service.AnnouncementConditionGroup{{}}}},
		{ID: 3, Title: "草稿", Status: service.AnnouncementStatusDraft, Targeting: public},
		{ID: 4, Title: "公开公告", Content: "**正文**", Status: service.AnnouncementStatusActive,
			Targeting: public, CreatedAt: created, StartsAt: &published},
	}}
	h := NewAnnouncementHandler(service.NewAnnouncementService(repo, nil, nil, nil))
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/api/v1/public-announcements", h.ListPublic)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/public-announcements", nil))
	require.Equal(t, http.StatusOK, w.Code)
	var body struct {
		Data []map[string]any `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Equal(t, []map[string]any{{
		"id": float64(4), "title": "公开公告", "content": "**正文**", "published_at": published.Format(time.RFC3339Nano),
	}}, body.Data)
}
