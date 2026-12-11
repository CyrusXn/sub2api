package support

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/util/urlvalidator"
	"github.com/gin-gonic/gin"
)

const (
	trialEligible       = "eligible"
	trialRecharged      = "recharged"
	trialAlreadyApplied = "already_applied"
)

var (
	errTrialRecharged      = errors.New("trial unavailable: user has recharge history")
	errTrialAlreadyApplied = errors.New("trial already applied")
)

type store interface {
	create(context.Context, string, int64) error
	trialEligibility(context.Context, int64) (string, error)
	createTrial(context.Context, string, int64, string) error
	detail(context.Context, lookup) (snapshot, error)
	inbox(context.Context, int) ([]inboxItem, error)
	unread(context.Context) ([]unreadItem, error)
	markRead(context.Context, int64, int64) error
	markVisitorRead(context.Context, string, int64) error
	recall(context.Context, lookup, int64) (bool, error)
	write(context.Context, lookup, change) (conversation, int64, error)
}

type Handler struct {
	store         store
	media         sqlStore
	quickReplies  sqlStore
	ai            *assistant
	aiConfigStore assistantConfigStore
	encryptor     assistantEncryptor
	aiAllowlist   urlvalidator.ValidationOptions
	publicGroups  func(context.Context) ([]service.PlazaGroup, error)
}

func NewHandler(db *sql.DB, encryptor service.SecretEncryptor, cfg *config.Config) *Handler {
	s := sqlStore{db}
	return &Handler{store: s, media: s, quickReplies: s, ai: assistantFromEnv(), aiConfigStore: s, encryptor: encryptor, aiAllowlist: urlvalidator.ValidationOptions{
		RequireAllowlist: cfg.Security.URLAllowlist.Enabled,
		AllowedHosts:     cfg.Security.URLAllowlist.UpstreamHosts,
	}}
}

// SetPublicGroupsProvider 复用模型广场的公开目录作为本地 FAQ 数据源，不复制私有分组。
func (h *Handler) SetPublicGroupsProvider(provider func(context.Context) ([]service.PlazaGroup, error)) {
	h.publicGroups = provider
}

func (h *Handler) Status(c *gin.Context) {
	response.Success(c, gin.H{"human_open": isOpen(time.Now()), "ai_enabled": h.currentAssistant(c.Request.Context()) != nil})
}

func (h *Handler) Create(c *gin.Context) {
	h.create(c, 0)
}

// CreateAuthenticated 的 userID 只由严格 JWT 路由传入。
func (h *Handler) CreateAuthenticated(c *gin.Context, userID int64) {
	h.create(c, userID)
}

func (h *Handler) create(c *gin.Context, userID int64) {
	token, hash, err := newCredential()
	if err == nil {
		err = h.store.create(c.Request.Context(), hash, userID)
	}
	if err != nil {
		respondError(c, err)
		return
	}
	response.Created(c, gin.H{"token": token})
}

var (
	trialQQ     = regexp.MustCompile(`^[1-9][0-9]{4,9}$`)
	trialWeChat = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{5,19}$`)
)

func (h *Handler) CreateTrial(c *gin.Context, userID int64) {
	var req struct {
		ContactType string `json:"contact_type"`
		Contact     string `json:"contact"`
	}
	if !bind(c, &req) {
		return
	}
	var contact string
	switch {
	case req.ContactType == "qq" && trialQQ.MatchString(req.Contact):
		contact = "QQ：" + req.Contact
	case req.ContactType == "wechat" && trialWeChat.MatchString(req.Contact):
		contact = "微信：" + req.Contact
	default:
		response.BadRequest(c, "请填写有效的 QQ 号或微信号")
		return
	}
	// 试用申领仅供员工处理，不把这条独立会话的凭证交给浏览器。
	_, hash, err := newCredential()
	if err == nil {
		err = h.store.createTrial(c.Request.Context(), hash, userID, contact)
	}
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, nil)
}

func (h *Handler) TrialEligibility(c *gin.Context, userID int64) {
	eligibility, err := h.store.trialEligibility(c.Request.Context(), userID)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, gin.H{"eligibility": eligibility})
}

func respondError(c *gin.Context, err error) {
	if errors.Is(err, errTrialAlreadyApplied) {
		response.ErrorWithDetails(c, http.StatusConflict, "该账号已提交过体验额度申请", "SUPPORT_TRIAL_ALREADY_APPLIED", nil)
		return
	}
	if errors.Is(err, errTrialRecharged) {
		response.ErrorWithDetails(c, http.StatusConflict, "已有充值记录的账号不能申请新用户体验额度", "SUPPORT_TRIAL_RECHARGED", nil)
		return
	}
	code, text := mapError(err)
	response.Error(c, code, text)
}

func respondVisitorError(c *gin.Context, err error) {
	if errors.Is(err, errAssistantContentRestricted) {
		response.ErrorWithDetails(c, http.StatusBadRequest, "AI 客服无法处理这类内容，请咨询站内服务相关问题", "SUPPORT_AI_CONTENT_RESTRICTED", nil)
		return
	}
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
	h.respondDetailAfterImage(c, key, 0)
}

func (h *Handler) respondDetailAfterImage(c *gin.Context, key lookup, imageID int64) {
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
	out.SentImageID = imageID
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

func (h *Handler) Recall(staff bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		getKey := visitorKey
		if staff {
			getKey = adminKey
		}
		key, ok := getKey(c)
		if !ok {
			return
		}
		id, err := strconv.ParseInt(c.Param("message"), 10, 64)
		if err != nil || id < 1 {
			response.BadRequest(c, "请提供有效的消息编号")
			return
		}
		recalled, err := h.store.recall(c.Request.Context(), key, id)
		if err != nil {
			respondError(c, err)
			return
		}
		if !recalled {
			response.NotFound(c, "消息不存在或不可撤回")
			return
		}
		response.Success(c, gin.H{"recalled": true})
	}
}

func (h *Handler) MarkVisitorRead(c *gin.Context) {
	key, ok := visitorKey(c)
	if !ok {
		return
	}
	var req struct {
		LatestStaffID int64 `json:"latest_staff_id"`
	}
	if !bind(c, &req) {
		return
	}
	if req.LatestStaffID <= 0 {
		response.BadRequest(c, "请提供已查看的客服消息编号")
		return
	}
	if err := h.store.markVisitorRead(c.Request.Context(), key.hash, req.LatestStaffID); err != nil {
		if errors.Is(err, errInvalidReadCursor) {
			response.BadRequest(c, "该消息不能标记为已读")
			return
		}
		respondVisitorError(c, err)
		return
	}
	response.Success(c, gin.H{"acknowledged": true})
}

func bind(c *gin.Context, req any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 12<<10)
	if err := c.ShouldBindJSON(req); err != nil {
		response.BadRequest(c, "请求格式错误或内容过长")
		return false
	}
	return true
}

func (h *Handler) Send(allowAI func(context.Context, int64) bool) gin.HandlerFunc {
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
		// 先提交消息；只为助手会话检索资料，人工消息永远不会进入模型上下文。
		conv, id, err := h.store.write(ctx, key, change{role: "visitor", body: body, aiAllowed: req.AllowAI})
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			respondVisitorError(c, err)
			return
		}
		if conv.Mode == modeAssistant {
			var facts []catalogFact
			if catalogIntent(body) && !privateOrCaseIntent(body) && h.publicGroups != nil {
				if groups, err := h.publicGroups(ctx); err == nil {
					facts = searchCatalog(body, groups)
				}
			}
			answer, usedAI := unknownKnowledgeReply, false
			if recommendationIntent(body) {
				// 型号和档位必须由公开目录确定，不能交给生成模型改选。
				answer = recommendationReply(body, facts)
			} else if knowledge := knowledgeContext(body, facts); knowledge != "" {
				if local, ok := quickKnowledgeAnswer(body); ok && !catalogIntent(body) {
					answer = local
				} else if len(facts) == 0 {
					answer = knowledge
				}
				if req.AllowAI {
					if len(facts) > 0 {
						answer = helpReply
					}
					if ai := h.currentAssistant(ctx); ai != nil && allowAI != nil {
						if current, err := h.store.detail(ctx, key); err == nil && current.Mode == modeAssistant && current.LatestVisitorID == id {
							if turns := assistantTurns(current.Messages, id); len(turns) > 0 && ctx.Err() == nil && allowAI(ctx, conv.ID) {
								generated := ai.reply(ctx, turns, knowledge)
								if generated != helpReply {
									answer, usedAI = generated, true
								}
							}
						}
					}
				}
			} else if !req.AllowAI && !catalogIntent(body) && !privateOrCaseIntent(body) {
				answer = helpReply
			}
			if ctx.Err() != nil {
				return
			}
			// 不因 AI 写入失败而把已提交的访客消息误报成发送失败。
			_, _, _ = h.store.write(ctx, key, change{role: "assistant", body: answer, expectedVisitorID: id, aiAllowed: usedAI})
		}
		if ctx.Err() == nil {
			h.respondDetail(c, key)
		}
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
	body := "已转接人工客服，请在下方发送消息。客服回复后可在此对话查看。"
	switch req.Kind {
	case "general":
		if req.Contact != "" {
			response.BadRequest(c, "普通咨询无需填写联系方式")
			return
		}
	case "trial":
		response.BadRequest(c, "请登录后通过体验额度表单提交申请")
		return
	default:
		response.BadRequest(c, "无效的咨询类型")
		return
	}
	if !isOpen(time.Now()) {
		body += " 当前不在人工接待时段，可在此发送消息等候回复，也可联系微信客服 ncwqwert。"
	}
	_, _, err := h.store.write(c.Request.Context(), key, change{role: "system", body: body})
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

func (h *Handler) Unread(c *gin.Context) {
	items, err := h.store.unread(c.Request.Context())
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, gin.H{"items": items})
}

func (h *Handler) MarkRead(c *gin.Context) {
	key, ok := adminKey(c)
	if !ok {
		return
	}
	var req struct {
		LatestVisitorID int64 `json:"latest_visitor_id"`
	}
	if !bind(c, &req) {
		return
	}
	if req.LatestVisitorID <= 0 {
		response.BadRequest(c, "请提供已查看的访客消息编号")
		return
	}
	if err := h.store.markRead(c.Request.Context(), key.id, req.LatestVisitorID); err != nil {
		if err == errInvalidReadCursor {
			response.BadRequest(c, "该消息不能标记为已读")
			return
		}
		respondError(c, err)
		return
	}
	response.Success(c, nil)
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
