package handler

import (
	"errors"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *OpenAIGatewayHandler) submitDigitalHumanVideo(c *gin.Context, rawBody []byte) {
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
		videoError(c, http.StatusServiceUnavailable, "video_input_upload_failed", err.Error())
	case errors.Is(err, service.ErrGoodPutVideoGroup):
		videoError(c, http.StatusForbidden, "video_group_not_enabled", err.Error())
	case errors.Is(err, service.ErrGoodPutVideoFunds):
		videoError(c, http.StatusPaymentRequired, "insufficient_balance", "余额不足，本次未提交")
	case errors.Is(err, service.ErrGoodPutVideoLimit):
		videoError(c, http.StatusTooManyRequests, "video_limit", "数字人同时最多进行 3 个生成任务，请等待已有任务完成")
	case errors.Is(err, service.ErrDigitalHumanUnavailable):
		videoError(c, http.StatusServiceUnavailable, "video_unavailable", err.Error())
	case err != nil:
		videoError(c, http.StatusServiceUnavailable, "video_unavailable", service.VideoUnavailableMessage)
	default:
		c.Header("Cache-Control", "private, no-store")
		c.JSON(http.StatusAccepted, service.DigitalHumanVideoPublic(job))
	}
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
