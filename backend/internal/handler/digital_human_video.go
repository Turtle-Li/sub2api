package handler

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *OpenAIGatewayHandler) DigitalHumanUpload(c *gin.Context) {
	ticket := middleware.DigitalHumanTicket(c.Request.Context())
	if ticket == "" {
		ticket = c.Param("ticket")
	}
	receipt, status := h.gatewayService.IngestDigitalHumanUpload(c.Request.Context(), ticket, c.Request.Body, c.Request.ContentLength)
	if status != http.StatusOK {
		c.AbortWithStatus(status)
		return
	}
	c.JSON(status, receipt)
}

func (h *OpenAIGatewayHandler) DigitalHumanVideoGeneration(c *gin.Context, rawBody []byte) {
	key, ok := middleware.GetAPIKeyFromContext(c)
	if !ok || key == nil {
		videoError(c, http.StatusUnauthorized, "authentication_error", "Invalid API key")
		return
	}
	req, err := service.ParseDigitalHumanVideoRequest(c.Request.Context(), rawBody)
	if err != nil {
		videoError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}
	job, err := h.gatewayService.SubmitDigitalHumanVideoJob(c.Request.Context(), key, req)
	switch {
	case errors.Is(err, service.ErrDigitalHumanInvalid):
		videoError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
	case errors.Is(err, service.ErrDigitalHumanQuote):
		videoError(c, http.StatusConflict, "video_quote_changed", err.Error())
	case errors.Is(err, service.ErrDigitalHumanInputStage):
		videoError(c, http.StatusUnprocessableEntity, "video_input_unavailable", err.Error())
	case errors.Is(err, service.ErrDigitalHumanInputUpload):
		videoError(c, http.StatusServiceUnavailable, "video_input_upload_failed", service.ErrDigitalHumanInputUpload.Error())
	case errors.Is(err, service.ErrGoodPutVideoGroup):
		videoError(c, http.StatusForbidden, "video_group_not_enabled", err.Error())
	case errors.Is(err, service.ErrGoodPutVideoFunds):
		videoError(c, http.StatusPaymentRequired, "insufficient_balance", "余额不足，本次未提交")
	case errors.Is(err, service.ErrGoodPutVideoLimit):
		videoError(c, http.StatusTooManyRequests, "video_limit", "数字人同时最多进行 3 个生成任务，请等待已有任务完成")
	case errors.Is(err, service.ErrDigitalHumanUnavailable):
		videoError(c, http.StatusServiceUnavailable, "video_unavailable", err.Error())
	case err != nil:
		slog.Warn("digital_human.submit_failed", "user_id", key.UserID, "model", req.Model, "err", service.CCVideoSubmitDiagnostic(err))
		videoError(c, http.StatusServiceUnavailable, "video_unavailable", service.VideoUnavailableMessage)
	default:
		c.Header("Cache-Control", "private, no-store")
		c.JSON(http.StatusAccepted, service.DigitalHumanVideoPublic(job))
	}
}

func (h *OpenAIGatewayHandler) DigitalHumanVideoStatus(c *gin.Context) {
	h.readDigitalHumanVideo(c, c.Param("request_id"))
}

func (h *OpenAIGatewayHandler) DigitalHumanVideoContent(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	key, _ := middleware.GetAPIKeyFromContext(c)
	ctx := c.Request.Context()
	job, err := h.gatewayService.FindDigitalHumanVideoJob(ctx, key, c.Param("request_id"))
	if err != nil {
		videoContentError(c, err)
		return
	}
	if job == nil {
		videoError(c, 404, "not_found_error", "未找到该数字人任务")
		return
	}
	if job.State == "failed" || job.State == "expired" {
		videoContentError(c, service.ErrStudioThumbnailObjectMissing)
		return
	}
	if job.State != "completed" {
		videoContentError(c, service.ErrVideoContentPending)
		return
	}
	// The bound archive row owns deletion and retention, even for direct API jobs.
	store, ok := h.apiKeyService.VideoStudioStore().(service.VideoStudioBoundLister)
	if !ok {
		videoContentError(c, service.ErrMediaCloudUnavailable)
		return
	}
	id := firstNonEmpty(job.StudioRequestID, job.ID)
	j, err := store.FindBoundVideoStudioJob(ctx, job.UserID, job.APIKeyID, job.GroupID, id)
	if err != nil && !errors.Is(err, service.ErrVideoStudioNotFound) {
		videoContentError(c, err)
		return
	}
	j = j.Visible(time.Now())
	if err != nil || j.Status == "expired" || j.Receipt != job.PublicID || j.MediaObjectKey == "" || j.MediaObjectKey != job.MediaObjectKey {
		videoContentError(c, service.ErrStudioThumbnailObjectMissing)
		return
	}
	reader, n, ct, err := h.gatewayService.OpenArchivedVideoStudioContent(ctx, j)
	if err != nil {
		videoContentError(c, err)
		return
	}
	defer func() { _ = reader.Close() }()
	c.DataFromReader(http.StatusOK, n, firstNonEmpty(ct, "video/mp4"), reader, map[string]string{"X-Content-Type-Options": "nosniff"})
}

func (h *OpenAIGatewayHandler) readDigitalHumanVideo(c *gin.Context, publicID string) {
	key, _ := middleware.GetAPIKeyFromContext(c)
	job, err := h.gatewayService.FindDigitalHumanVideoJob(c.Request.Context(), key, publicID)
	if err != nil {
		videoError(c, http.StatusServiceUnavailable, "video_unavailable", service.VideoPollMessage)
		return
	}
	if job == nil {
		videoError(c, http.StatusNotFound, "not_found_error", "未找到该数字人任务")
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, service.DigitalHumanVideoPublic(job))
}
