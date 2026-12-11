package support

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/gin-gonic/gin"
)

const maxImageUpload = 3 << 20

var errImageLimit = errors.New("support image limit")
var errInvalidImage = errors.New("invalid support image")

// 仅保留已解码的像素，不保留原始文件、脚本、EXIF 或其他附加内容。
func sanitizeImage(r io.Reader) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r, maxImageUpload+1))
	if err != nil || len(raw) > maxImageUpload {
		return nil, errInvalidImage
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "png" && format != "jpeg") || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 4096 || cfg.Height > 4096 || cfg.Width*cfg.Height > 8_000_000 {
		return nil, errInvalidImage
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, errInvalidImage
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 82}); err != nil || buf.Len() > 1<<20 {
		return nil, errInvalidImage
	}
	return buf.Bytes(), nil
}

func (s sqlStore) image(ctx context.Context, key lookup, id int64) ([]byte, error) {
	where, arg := "c.credential_hash=$1 AND NOT (m.recalled AND m.role='staff')", any(key.hash)
	if key.id > 0 {
		where, arg = "c.id=$1", key.id
	}
	var data []byte
	err := s.db.QueryRowContext(ctx, `SELECT i.content FROM support_message_images i
 JOIN support_messages m ON m.id=i.message_id JOIN support_conversations c ON c.id=m.conversation_id
 WHERE `+where+` AND c.mode='human' AND m.id=$2 AND m.id>=c.human_start_id AND c.`+liveConversation, arg, id).Scan(&data)
	return data, err
}

func (h *Handler) Image(staff bool) gin.HandlerFunc {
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
			response.NotFound(c, "图片不存在")
			return
		}
		data, err := h.media.image(c.Request.Context(), key, id)
		if err != nil {
			respondError(c, err)
			return
		}
		c.Header("X-Content-Type-Options", "nosniff")
		c.Data(http.StatusOK, "image/jpeg", data)
	}
}

func (h *Handler) SendImage(staff bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		getKey, role := visitorKey, "visitor"
		if staff {
			getKey, role = adminKey, "staff"
		}
		key, ok := getKey(c)
		if !ok {
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxImageUpload+(16<<10))
		if err := c.Request.ParseMultipartForm(maxImageUpload + (16 << 10)); err != nil {
			response.BadRequest(c, "图片格式无效或体积过大")
			return
		}
		defer c.Request.MultipartForm.RemoveAll()
		file, _, err := c.Request.FormFile("image")
		if err != nil {
			response.BadRequest(c, "请选择图片")
			return
		}
		defer file.Close()
		body := c.PostForm("body")
		if body == "" {
			body = "[图片]"
		}
		body, valid := cleanText(body, maxBody)
		if !valid {
			response.BadRequest(c, "请输入有效的图片说明")
			return
		}
		var cursor int64
		if staff {
			cursor, err = strconv.ParseInt(c.PostForm("latest_visitor_id"), 10, 64)
			if err != nil || cursor <= 0 {
				response.BadRequest(c, "请确认最新消息")
				return
			}
		}
		data, err := sanitizeImage(file)
		if err != nil {
			response.BadRequest(c, "请发送符合大小限制的 PNG 或 JPEG 图片")
			return
		}
		_, imageID, err := h.store.write(c.Request.Context(), key, change{role: role, body: body, image: data, expectedVisitorID: cursor})
		if errors.Is(err, errImageLimit) {
			response.Error(c, http.StatusConflict, "每个会话最多发送 10 张图片")
			return
		}
		if err != nil {
			if staff {
				respondError(c, err)
			} else {
				respondVisitorError(c, err)
			}
			return
		}
		h.respondDetailAfterImage(c, key, imageID)
	}
}
