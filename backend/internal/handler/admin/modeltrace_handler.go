package admin

import (
	"net/http"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// ModelTraceHandler handles admin operations for ModelTrace model monitoring.
type ModelTraceHandler struct {
	modelTraceSvc *service.ModelTraceService
}

// NewModelTraceHandler creates a new ModelTraceHandler.
func NewModelTraceHandler(modelTraceSvc *service.ModelTraceService) *ModelTraceHandler {
	return &ModelTraceHandler{modelTraceSvc: modelTraceSvc}
}

// ListMonitors GET /admin/modeltrace/monitors
func (h *ModelTraceHandler) ListMonitors(c *gin.Context) {
	monitors, err := h.modelTraceSvc.ListMonitors(c.Request.Context())
	if err != nil {
		response.InternalError(c, err.Error())
		return
	}
	c.JSON(http.StatusOK, monitors)
}

// GetGlobalConfig GET /admin/modeltrace/global-config
func (h *ModelTraceHandler) GetGlobalConfig(c *gin.Context) {
	cfg := h.modelTraceSvc.GetGlobalConfig(c.Request.Context())
	c.JSON(http.StatusOK, cfg)
}

// UpdateGlobalConfig PUT /admin/modeltrace/global-config
func (h *ModelTraceHandler) UpdateGlobalConfig(c *gin.Context) {
	var cfg service.ModelTraceGlobalConfig
	if err := c.ShouldBindJSON(&cfg); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if err := h.modelTraceSvc.UpdateGlobalConfig(c.Request.Context(), cfg); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "config": h.modelTraceSvc.GetGlobalConfig(c.Request.Context())})
}

// UpdateAccountConfig PUT /admin/modeltrace/accounts/:id
func (h *ModelTraceHandler) UpdateAccountConfig(c *gin.Context) {
	accountID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || accountID <= 0 {
		response.BadRequest(c, "invalid account id")
		return
	}

	var req service.UpdateAccountModelTraceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}

	if err := h.modelTraceSvc.UpdateAccountConfig(c.Request.Context(), accountID, req); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// RemoveAccountMonitor DELETE /admin/modeltrace/accounts/:id
func (h *ModelTraceHandler) RemoveAccountMonitor(c *gin.Context) {
	accountID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || accountID <= 0 {
		response.BadRequest(c, "invalid account id")
		return
	}

	if err := h.modelTraceSvc.RemoveAccountMonitor(c.Request.Context(), accountID); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// ProbeModel POST /admin/modeltrace/accounts/:id/models/:model/run
func (h *ModelTraceHandler) ProbeModel(c *gin.Context) {
	accountID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || accountID <= 0 {
		response.BadRequest(c, "invalid account id")
		return
	}
	modelID := c.Param("model")
	if modelID == "" {
		modelID = c.Query("model")
	}
	if modelID == "" {
		response.BadRequest(c, "model id required")
		return
	}

	task, err := h.modelTraceSvc.SubmitProbe(c.Request.Context(), accountID, modelID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.JSON(http.StatusAccepted, task)
}

// GetExternalChallenges GET /admin/modeltrace/external/challenges
func (h *ModelTraceHandler) GetExternalChallenges(c *gin.Context) {
	count := 0
	if raw := c.Query("count"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 3 {
			response.BadRequest(c, "count must be between 1 and 3")
			return
		}
		count = parsed
	}
	result, err := h.modelTraceSvc.GenerateExternalChallenges(c.Request.Context(), count)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

// AnalyzeExternalProbe POST /admin/modeltrace/external/analyze
func (h *ModelTraceHandler) AnalyzeExternalProbe(c *gin.Context) {
	var req service.ModelTraceExternalAnalyzeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	result, err := h.modelTraceSvc.AnalyzeExternalProbe(c.Request.Context(), req)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

// ListExternalMonitors GET /admin/modeltrace/external/monitors
func (h *ModelTraceHandler) ListExternalMonitors(c *gin.Context) {
	monitors, err := h.modelTraceSvc.ListExternalMonitors(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"monitors": monitors})
}

// DeleteExternalMonitor DELETE /admin/modeltrace/external/monitors/:target_key
func (h *ModelTraceHandler) DeleteExternalMonitor(c *gin.Context) {
	if err := h.modelTraceSvc.DeleteExternalMonitor(c.Request.Context(), c.Param("target_key")); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}
