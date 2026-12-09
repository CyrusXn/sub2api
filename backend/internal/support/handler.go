package support

import (
	"context"
	"database/sql"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/gin-gonic/gin"
)

type store interface {
	create(context.Context, string) error
	detail(context.Context, lookup) (snapshot, error)
	inbox(context.Context, int) ([]conversation, error)
	write(context.Context, lookup, change) (conversation, int64, error)
}

type Handler struct {
	store store
	ai    *assistant
}

func NewHandler(db *sql.DB) *Handler { return &Handler{store: sqlStore{db}, ai: assistantFromEnv()} }

func (h *Handler) Status(c *gin.Context) {
	response.Success(c, gin.H{"human_open": isOpen(time.Now()), "ai_enabled": h.ai != nil})
}

func (h *Handler) Create(c *gin.Context) {
	token, hash, err := newCredential()
	if err == nil {
		err = h.store.create(c.Request.Context(), hash)
	}
	if err != nil {
		respondError(c, err)
		return
	}
	response.Created(c, gin.H{"token": token})
}

func respondError(c *gin.Context, err error) {
	code, text := mapError(err)
	response.Error(c, code, text)
}

func respondVisitorError(c *gin.Context, err error) {
	code, text := mapError(err)
	if code == http.StatusNotFound {
		response.ErrorWithDetails(c, code, text, "SUPPORT_CONVERSATION_EXPIRED", nil)
		return
	}
	response.Error(c, code, text)
}

func visitorKey(c *gin.Context) (lookup, bool) {
	auth, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Support ")
	hash := credentialDigest(auth)
	if !ok || hash == "" {
		respondVisitorError(c, sql.ErrNoRows)
		return lookup{}, false
	}
	return lookup{hash: hash}, true
}

func adminKey(c *gin.Context) (lookup, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.NotFound(c, "会话不存在或已过期")
		return lookup{}, false
	}
	return lookup{id: id}, true
}

func (h *Handler) respondDetail(c *gin.Context, key lookup) {
	out, err := h.store.detail(c.Request.Context(), key)
	if err != nil {
		if key.id == 0 {
			// 访客写入已成功。后续读取失败不能提示会话过期或接口不存在。
			response.InternalError(c, "消息已提交，暂时无法刷新会话")
			return
		}
		respondError(c, err)
		return
	}
	if key.id == 0 {
		out = out.visitor()
	}
	response.Success(c, out)
}

func (h *Handler) VisitorDetail(c *gin.Context) {
	if key, ok := visitorKey(c); ok {
		out, err := h.store.detail(c.Request.Context(), key)
		if err != nil {
			respondVisitorError(c, err)
			return
		}
		response.Success(c, out.visitor())
	}
}

func bind(c *gin.Context, req any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 12<<10)
	if err := c.ShouldBindJSON(req); err != nil {
		response.BadRequest(c, "请求格式错误或内容过长")
		return false
	}
	return true
}

func (h *Handler) Send(allowAI func(context.Context) bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		key, ok := visitorKey(c)
		if !ok {
			return
		}
		var req struct {
			Body    string `json:"body"`
			AllowAI bool   `json:"allow_ai"`
		}
		if !bind(c, &req) {
			return
		}
		body, ok := cleanText(req.Body, maxBody)
		if !ok {
			response.BadRequest(c, "请输入 1–1600 字的消息")
			return
		}
		ctx := c.Request.Context()
		consented := req.AllowAI && h.ai != nil
		conv, id, err := h.store.write(ctx, key, change{role: "visitor", body: body, aiAllowed: consented})
		if err != nil {
			respondVisitorError(c, err)
			return
		}
		if conv.Mode == modeAssistant {
			answer := helpReply
			usedAI := false
			if consented && allowAI(ctx) {
				if current, err := h.store.detail(ctx, key); err == nil && current.Mode == modeAssistant && current.LatestVisitorID == id {
					if turns := assistantTurns(current.Messages, id); len(turns) > 0 {
						answer = h.ai.reply(ctx, turns)
						usedAI = answer != helpReply
					}
				}
			}
			// 不因 AI 写入失败而把已提交的访客消息误报成发送失败。
			_, _, _ = h.store.write(ctx, key, change{role: "assistant", body: answer, expectedVisitorID: id, aiAllowed: usedAI})
		}
		h.respondDetail(c, key)
	}
}

func (h *Handler) Handoff(c *gin.Context) {
	key, ok := visitorKey(c)
	if !ok {
		return
	}
	var req struct {
		Kind    string `json:"kind"`
		Contact string `json:"contact"`
	}
	if !bind(c, &req) {
		return
	}
	body := "已转接人工客服。客服回复后可在此对话查看。"
	contact := ""
	switch req.Kind {
	case "general":
		if req.Contact != "" {
			response.BadRequest(c, "普通咨询无需填写联系方式")
			return
		}
	case "trial":
		contact, ok = cleanText(req.Contact, 100)
		if !ok || strings.ContainsAny(contact, "\r\n") {
			response.BadRequest(c, "请填写一种有效的联系方式（不超过 100 字）")
			return
		}
		body = "已提交体验额度申请，等待人工核实。"
	default:
		response.BadRequest(c, "无效的咨询类型")
		return
	}
	if !isOpen(time.Now()) {
		body += " 当前不在人工接待时段；可先留言，或添加微信 ncwqwert。"
	}
	_, _, err := h.store.write(c.Request.Context(), key, change{role: "system", body: body, kind: req.Kind, contact: contact})
	if err != nil {
		respondVisitorError(c, err)
		return
	}
	h.respondDetail(c, key)
}

func (h *Handler) Inbox(c *gin.Context) {
	offset, err := strconv.Atoi(c.DefaultQuery("offset", "0"))
	if err != nil || offset < 0 || offset > 100000 {
		response.BadRequest(c, "无效的分页参数")
		return
	}
	items, err := h.store.inbox(c.Request.Context(), offset)
	if err != nil {
		respondError(c, err)
		return
	}
	more := len(items) > 50
	if more {
		items = items[:50]
	}
	response.Success(c, gin.H{"items": items, "has_more": more})
}

func (h *Handler) AdminDetail(c *gin.Context) {
	if key, ok := adminKey(c); ok {
		h.respondDetail(c, key)
	}
}

func (h *Handler) Reply(c *gin.Context) {
	key, ok := adminKey(c)
	if !ok {
		return
	}
	var req struct {
		Body            string `json:"body"`
		LatestVisitorID int64  `json:"latest_visitor_id"`
	}
	if !bind(c, &req) {
		return
	}
	body, ok := cleanText(req.Body, maxBody)
	if !ok || req.LatestVisitorID <= 0 {
		response.BadRequest(c, "请输入 1–1600 字的回复并确认最新消息")
		return
	}
	_, _, err := h.store.write(c.Request.Context(), key, change{role: "staff", body: body, expectedVisitorID: req.LatestVisitorID})
	if err != nil {
		respondError(c, err)
		return
	}
	h.respondDetail(c, key)
}
