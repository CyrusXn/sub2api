// Package support 实现独立于账户与计费的站内客服。
package support

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"time"
)

const (
	modeAssistant     = "assistant"
	modeHuman         = "human"
	maxBody           = 1600
	maxStoredMessages = 300
)

var (
	beijing                = time.FixedZone("北京时间", 8*60*60)
	errConversationFull    = errors.New("support conversation full")
	errConversationChanged = errors.New("support conversation changed")
	errInvalidReadCursor   = errors.New("invalid support read cursor")
)

// 国务院办公厅公布的 2026、2027 年调休日历：节假日优先于星期判断，调休工作日覆盖周末。
// 每年官方公布新日历后必须补充下一年度，避免只按周一至周五判断造成错排。
var holidayWorkdayOverrides = map[string]bool{
	"2026-01-01": false, "2026-01-02": false, "2026-01-03": false,
	"2026-01-04": true,
	"2026-02-14": true, "2026-02-15": false, "2026-02-16": false, "2026-02-17": false,
	"2026-02-18": false, "2026-02-19": false, "2026-02-20": false, "2026-02-21": false,
	"2026-02-22": false, "2026-02-23": false, "2026-02-28": true,
	"2026-04-04": false, "2026-04-05": false, "2026-04-06": false,
	"2026-05-01": false, "2026-05-02": false, "2026-05-03": false, "2026-05-04": false,
	"2026-05-05": false, "2026-05-09": true,
	"2026-06-19": false, "2026-06-20": false, "2026-06-21": false,
	"2026-09-20": true, "2026-09-25": false, "2026-09-26": false, "2026-09-27": false,
	"2026-10-01": false, "2026-10-02": false, "2026-10-03": false, "2026-10-04": false,
	"2026-10-05": false, "2026-10-06": false, "2026-10-07": false, "2026-10-10": true,

	"2027-01-01": false, "2027-01-02": false, "2027-01-03": false, "2027-01-31": true,
	"2027-02-05": false, "2027-02-06": false, "2027-02-07": false, "2027-02-08": false,
	"2027-02-09": false, "2027-02-10": false, "2027-02-11": false, "2027-02-12": false,
	"2027-02-13": false, "2027-02-14": true,
	"2027-04-03": false, "2027-04-04": false, "2027-04-05": false,
	"2027-05-01": false, "2027-05-02": false, "2027-05-03": false, "2027-05-04": false,
	"2027-05-05": false, "2027-05-08": true,
	"2027-06-09": false, "2027-09-15": false, "2027-09-26": true,
	"2027-10-01": false, "2027-10-02": false, "2027-10-03": false, "2027-10-04": false,
	"2027-10-05": false, "2027-10-06": false, "2027-10-07": false, "2027-10-09": true,
}

func isOpen(now time.Time) bool {
	local := now.In(beijing)
	date := local.Format("2006-01-02")
	workday, configured := holidayWorkdayOverrides[date]
	if configured {
		if !workday {
			return false
		}
	} else if local.Weekday() == time.Saturday || local.Weekday() == time.Sunday {
		return false
	}
	minute := local.Hour()*60 + local.Minute()
	return minute >= 9*60 && minute < 11*60+30 || minute >= 14*60 && minute < 17*60+30
}

func newCredential() (string, string, error) {
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", "", err
	}
	token := base64.RawURLEncoding.EncodeToString(buf[:])
	return token, credentialDigest(token), nil
}

func credentialDigest(token string) string {
	if len(token) != 43 {
		return ""
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(raw) != 32 {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func limitText(text string, maxChars int) string {
	for i := range text {
		if maxChars == 0 {
			return text[:i]
		}
		maxChars--
	}
	return text
}

type conversation struct {
	ID              int64     `json:"id"`
	Mode            string    `json:"mode"`
	Kind            string    `json:"kind"`
	Contact         string    `json:"contact,omitempty"`
	NeedsReply      bool      `json:"needs_reply"`
	LatestVisitorID int64     `json:"latest_visitor_id"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type message struct {
	ID         int64     `json:"id"`
	Role       string    `json:"role"`
	Body       string    `json:"body"`
	CreatedAt  time.Time `json:"created_at"`
	AIAllowed  bool      `json:"-"`
	HasImage   bool      `json:"has_image,omitempty"`
	ImageCount int       `json:"image_count,omitempty"`
	Recalled   bool      `json:"recalled,omitempty"`
}

func (s *conversation) handoff() bool {
	if s.Mode == modeHuman {
		return false
	}
	// 转接本身不是一条咨询；等访客实际发送消息后才进入待回复状态。
	s.Mode, s.NeedsReply = modeHuman, false
	return true
}

type snapshot struct {
	conversation
	*staffFields
	Messages    []message `json:"messages"`
	SentImageID int64     `json:"sent_image_id,omitempty"`
}

type staffFields struct {
	Account            string `json:"account"`
	Username           string `json:"username"`
	UnreadCount        int    `json:"unread_count"`
	VisitorReadStaffID *int64 `json:"visitor_read_staff_id,omitempty"`
}

type inboxItem struct {
	conversation
	staffFields
}

type unreadItem struct {
	ID              int64     `json:"id"`
	Mode            string    `json:"mode"`
	Kind            string    `json:"kind"`
	NeedsReply      bool      `json:"needs_reply"`
	LatestVisitorID int64     `json:"latest_visitor_id"`
	UpdatedAt       time.Time `json:"updated_at"`
	UnreadCount     int       `json:"unread_count"`
}

func (s *snapshot) visitor() snapshot {
	// 游客凭证不授予员工字段的访问权限。
	out := *s
	out.Contact = ""
	out.staffFields = nil
	// 客服撤回的内容不再发送给访客；保留员工快照和原发送者的重新编辑能力。
	cloned := false
	for i, item := range s.Messages {
		if item.Role == "staff" && item.Recalled {
			if !cloned {
				out.Messages, cloned = slices.Clone(s.Messages), true
			}
			out.Messages[i].Body, out.Messages[i].HasImage, out.Messages[i].ImageCount = "", false, 0
		}
	}
	return out
}

func cleanText(text string, maxChars int) (string, bool) {
	text = strings.TrimSpace(text)
	return text, text != "" && !strings.ContainsRune(text, 0) && limitText(text, maxChars) == text
}

func scanConversation(row interface{ Scan(...any) error }) (s conversation, err error) {
	err = row.Scan(&s.ID, &s.Mode, &s.Kind, &s.Contact, &s.NeedsReply, &s.LatestVisitorID, &s.UpdatedAt)
	return s, err
}

func mapError(err error) (int, string) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return 404, "会话不存在或已过期"
	case errors.Is(err, errConversationFull):
		return 409, "本次会话已达到消息上限，请开启新会话"
	case errors.Is(err, errConversationChanged):
		return 409, "访客刚发来新消息，请查看后重新发送"
	default:
		return 500, "客服暂时不可用，请稍后重试"
	}
}
