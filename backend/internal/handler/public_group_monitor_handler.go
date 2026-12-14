package handler

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *ChannelMonitorV2Handler) PublicGroupCards(c *gin.Context) {
	h.publicGroupCards(c, false)
}

func (h *ChannelMonitorV2Handler) AdminPublicGroupCards(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	h.publicGroupCards(c, true)
}

func (h *ChannelMonitorV2Handler) publicGroupCards(c *gin.Context, includeQuizFailures bool) {
	hours, ok := map[string]int{"3h": 3, "24h": 24, "3d": 72, "7d": 168}[c.DefaultQuery("range", "3h")]
	if !ok {
		response.BadRequest(c, "无效的监控时间范围")
		return
	}
	cards, err := h.service.PublicGroupMonitorCards(c.Request.Context(), hours, includeQuizFailures)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"items": cards})
}

func (h *ChannelMonitorV2Handler) PublicGroupDetail(c *gin.Context) {
	groupID, err := strconv.ParseInt(c.Param("groupID"), 10, 64)
	if err != nil || groupID <= 0 {
		response.BadRequest(c, "无效的分组")
		return
	}
	source := c.Query("source")
	checkedAt, err := time.Parse(time.RFC3339, c.Query("checked_at"))
	if err != nil {
		response.BadRequest(c, "无效的监控时间")
		return
	}
	detail, err := h.service.PublicGroupMonitorDetail(c.Request.Context(), groupID, source, checkedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			response.NotFound(c, "监控记录不存在或已失效")
			return
		}
		if errors.Is(err, service.ErrPublicGroupMonitorConfig) {
			response.BadRequest(c, "无效的监控样本")
			return
		}
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, detail)
}

func (h *ChannelMonitorV2Handler) ListPublicGroupConfig(c *gin.Context) {
	configs, err := h.service.PublicGroupMonitorConfig(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"items": configs})
}

func (h *ChannelMonitorV2Handler) ListPublicGroupProbePriority(c *gin.Context) {
	priority, err := h.service.PublicGroupMonitorProbePriority(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"items": priority})
}

func (h *ChannelMonitorV2Handler) SavePublicGroupProbePriority(c *gin.Context) {
	var input struct {
		Platform string   `json:"platform"`
		Models   []string `json:"models" binding:"required"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		response.BadRequest(c, "无效的探针模型优先级配置")
		return
	}
	if err := h.service.SavePublicGroupMonitorProbePriority(c.Request.Context(), input.Platform, input.Models); err != nil {
		if errors.Is(err, service.ErrPublicGroupMonitorConfig) {
			response.BadRequest(c, "请选择该平台的文字模型，且不要重复添加")
			return
		}
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, nil)
}

func (h *ChannelMonitorV2Handler) PublicGroupCost(c *gin.Context) {
	start, startErr := time.Parse(time.RFC3339, c.Query("start"))
	end, endErr := time.Parse(time.RFC3339, c.Query("end"))
	if startErr != nil || endErr != nil || !end.After(start) {
		response.BadRequest(c, "无效的监控成本统计时间范围")
		return
	}
	cost, err := h.service.PublicGroupMonitorCost(c.Request.Context(), start, end, queryList(c, "source"))
	if errors.Is(err, service.ErrPublicGroupMonitorConfig) {
		response.BadRequest(c, "请选择探针请求或智力检测")
		return
	}
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, cost)
}

func (h *ChannelMonitorV2Handler) SavePublicGroupConfig(c *gin.Context) {
	var input service.PublicGroupMonitorConfig
	if err := c.ShouldBindJSON(&input); err != nil {
		response.BadRequest(c, "无效的监控配置")
		return
	}
	h.savePublicGroupConfigs(c, []service.PublicGroupMonitorConfig{input})
}

func (h *ChannelMonitorV2Handler) SavePublicGroupConfigs(c *gin.Context) {
	var input struct {
		Items []service.PublicGroupMonitorConfig `json:"items"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	if err := c.ShouldBindJSON(&input); err != nil {
		response.BadRequest(c, "无效的监控配置")
		return
	}
	h.savePublicGroupConfigs(c, input.Items)
}

func (h *ChannelMonitorV2Handler) savePublicGroupConfigs(c *gin.Context, inputs []service.PublicGroupMonitorConfig) {
	if err := h.service.SavePublicGroupMonitorConfigs(c.Request.Context(), inputs); err != nil {
		if errors.Is(err, service.ErrPublicGroupMonitorConfig) {
			response.BadRequest(c, err.Error())
		} else {
			response.ErrorFrom(c, err)
		}
		return
	}
	response.Success(c, gin.H{})
}
