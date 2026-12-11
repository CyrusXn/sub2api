package handler

import (
	"errors"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *ChannelMonitorV2Handler) PublicGroupCards(c *gin.Context) {
	hours, ok := map[string]int{"3h": 3, "24h": 24, "3d": 72, "7d": 168}[c.DefaultQuery("range", "3h")]
	if !ok {
		response.BadRequest(c, "无效的监控时间范围")
		return
	}
	cards, err := h.service.PublicGroupMonitorCards(c.Request.Context(), hours)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"items": cards})
}

func (h *ChannelMonitorV2Handler) ListPublicGroupConfig(c *gin.Context) {
	configs, err := h.service.PublicGroupMonitorConfig(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"items": configs})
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
