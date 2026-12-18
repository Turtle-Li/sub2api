package handler

import (
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// MediaPublishHandler exposes the admin unified media publish console endpoints:
//   - GET  /api/v1/admin/media-studio/readiness
//   - POST /api/v1/admin/media-studio/publish/plan
//   - POST /api/v1/admin/media-studio/publish/apply (gated by settings.media_publish_console_enabled)
type MediaPublishHandler struct {
	Dispatch       *service.DispatchRuntime
	publishService *service.MediaPublishService
}

func NewMediaPublishHandler(publishService *service.MediaPublishService) *MediaPublishHandler {
	return &MediaPublishHandler{publishService: publishService}
}

func (h *MediaPublishHandler) Readiness(c *gin.Context) {
	if h == nil || h.publishService == nil {
		response.ErrorFrom(c, service.ErrMediaPublishDisabled)
		return
	}
	res, err := h.publishService.Readiness(c.Request.Context(), c.Query("kind"), c.Query("model"))
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, res)
}

func (h *MediaPublishHandler) Plan(c *gin.Context) {
	if h == nil || h.publishService == nil {
		response.ErrorFrom(c, service.ErrMediaPublishDisabled)
		return
	}
	var req service.MediaPublishPlanRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid publish plan payload: "+err.Error())
		return
	}
	plan, err := h.publishService.Plan(c.Request.Context(), req)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, plan)
}

func (h *MediaPublishHandler) Apply(c *gin.Context) {
	if h == nil || h.publishService == nil {
		response.ErrorFrom(c, service.ErrMediaPublishDisabled)
		return
	}
	var req service.MediaPublishApplyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid publish apply payload: "+err.Error())
		return
	}
	res, err := h.publishService.Apply(c.Request.Context(), req)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.Status(http.StatusOK)
	response.Success(c, res)
}
