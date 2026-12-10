package support

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/gin-gonic/gin"
)

const quickReplySetting = "support_quick_replies"

type quickReply struct {
	Label string `json:"label"`
	Body  string `json:"body"`
}

func (h *Handler) QuickReplies(c *gin.Context) {
	var value string
	err := h.quickReplies.db.QueryRowContext(c.Request.Context(), `SELECT value FROM settings WHERE key=$1`, quickReplySetting).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		response.Success(c, gin.H{"items": nil})
		return
	}
	var items []quickReply
	if err != nil || json.Unmarshal([]byte(value), &items) != nil {
		response.InternalError(c, "无法读取快捷回复")
		return
	}
	response.Success(c, gin.H{"items": items})
}

func (h *Handler) SaveQuickReplies(c *gin.Context) {
	var req struct {
		Items []quickReply `json:"items"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 128<<10)
	if c.ShouldBindJSON(&req) != nil || req.Items == nil || len(req.Items) > 20 {
		response.BadRequest(c, "一次最多保存 20 条快捷回复")
		return
	}
	for i, item := range req.Items {
		label, validLabel := cleanText(item.Label, 24)
		body, validBody := cleanText(item.Body, 800)
		if !validLabel || !validBody {
			response.BadRequest(c, "请填写快捷回复名称和话术（名称 24 字、话术 800 字以内）")
			return
		}
		req.Items[i] = quickReply{label, body}
	}
	value, err := json.Marshal(req.Items)
	if err == nil {
		_, err = h.quickReplies.db.ExecContext(c.Request.Context(), `INSERT INTO settings (key, value, updated_at) VALUES ($1,$2,NOW()) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=EXCLUDED.updated_at`, quickReplySetting, string(value))
	}
	if err != nil {
		response.InternalError(c, "快捷回复保存失败")
		return
	}
	response.Success(c, gin.H{"items": req.Items})
}
