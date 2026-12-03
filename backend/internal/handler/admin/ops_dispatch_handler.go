package admin

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// GetDispatchOverview returns a lightweight live overview of custom internal dispatchers
// (3-tier image upscale, BatchImage queue/providers, and credential/node health).
// GET /api/v1/admin/ops/dispatch/overview
func (h *OpsHandler) GetDispatchOverview(c *gin.Context) {
	if h.opsService == nil {
		response.Error(c, http.StatusServiceUnavailable, "Ops service not available")
		return
	}
	rangeParam := strings.TrimSpace(c.DefaultQuery("range", "1h"))
	overview, err := h.opsService.GetDispatchOverview(c.Request.Context(), rangeParam)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	response.Success(c, overview)
}

// GetDispatchEvents returns sanitized recent upscale routing traces and batch image failures.
// GET /api/v1/admin/ops/dispatch/events
func (h *OpsHandler) GetDispatchEvents(c *gin.Context) {
	if h.opsService == nil {
		response.Error(c, http.StatusServiceUnavailable, "Ops service not available")
		return
	}
	limit := 100
	if rawLimit := strings.TrimSpace(c.Query("limit")); rawLimit != "" {
		if parsed, err := strconv.Atoi(rawLimit); err == nil && parsed > 0 && parsed <= 200 {
			limit = parsed
		}
	}
	filter := service.OpsDispatchEventsFilter{
		Domain:    strings.TrimSpace(c.DefaultQuery("domain", "all")),
		Status:    strings.TrimSpace(c.DefaultQuery("status", "all")),
		Layer:     strings.TrimSpace(c.Query("layer")),
		WorkClass: strings.TrimSpace(c.Query("work_class")),
		ErrorCode: strings.TrimSpace(c.Query("error_code")),
		Limit:     limit,
	}
	events, err := h.opsService.GetDispatchEvents(c.Request.Context(), filter)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	response.Success(c, events)
}
