package handler

import (
	"context"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type ChannelMonitorV3Handler struct {
	service  *service.ChannelMonitorV3Service
	settings channelMonitorModeSetter
}

type channelMonitorModeSetter interface {
	SetChannelMonitorMode(ctx context.Context, mode string) (string, error)
}

func NewChannelMonitorV3Handler(svc *service.ChannelMonitorV3Service, settingService *service.SettingService) *ChannelMonitorV3Handler {
	return &ChannelMonitorV3Handler{service: svc, settings: settingService}
}

// SetMode switches the site between V1, V2 and V3 without a full settings save.
func (h *ChannelMonitorV3Handler) SetMode(c *gin.Context) {
	var input struct {
		Mode string `json:"mode"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		response.BadRequest(c, "invalid mode")
		return
	}
	if h.settings == nil {
		response.Error(c, http.StatusInternalServerError, "settings unavailable")
		return
	}
	mode, err := h.settings.SetChannelMonitorMode(c.Request.Context(), input.Mode)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"mode": mode})
}
