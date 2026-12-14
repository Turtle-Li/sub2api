package handler

import (
	"errors"
	"net/http"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *OpenAIGatewayHandler) CCVideoGeneration(c *gin.Context) {
	h.handleGrokMedia(c, service.CCVideoCreate, "")
}
func (h *OpenAIGatewayHandler) forwardCCVideo(c *gin.Context, key *service.APIKey, r *service.CCVideoRequest) {
	job, err := h.gatewayService.SubmitCCVideoJob(c.Request.Context(), key, r)
	switch {
	case errors.Is(err, service.ErrCCQuoteChanged):
		h.errorResponse(c, 409, "video_quote_changed", err.Error())
	case errors.Is(err, service.ErrCCInputUnavailable):
		h.errorResponse(c, 422, "video_input_unavailable", err.Error())
	case errors.Is(err, service.ErrGoodPutVideoLimit), errors.Is(err, service.ErrGoodPutVideoFunds):
		h.errorResponse(c, 429, "video_limit", err.Error())
	case err != nil:
		h.errorResponse(c, 503, "video_unavailable", "CC video is unavailable")
	default:
		c.Header("Cache-Control", "private, no-store")
		c.JSON(http.StatusAccepted, service.CCVideoPublic(job))
	}
}
func (h *OpenAIGatewayHandler) CCVideoStatus(c *gin.Context) {
	h.readCCVideo(c, c.Param("request_id"), false)
}
func (h *OpenAIGatewayHandler) CCVideoContent(c *gin.Context) {
	h.readCCVideo(c, c.Param("request_id"), true)
}
func (h *OpenAIGatewayHandler) readCCVideo(c *gin.Context, id string, content bool) {
	key, _ := middleware.GetAPIKeyFromContext(c)
	ctx := c.Request.Context()
	job, err := h.gatewayService.FindCCVideoJob(ctx, key, id)
	if err != nil {
		h.errorResponse(c, 503, "video_unavailable", "Video storage unavailable")
		return
	}
	if job == nil {
		h.errorResponse(c, 404, "not_found_error", "Video task not found")
		return
	}
	c.Header("Cache-Control", "private, no-store")
	if !content {
		c.JSON(http.StatusOK, service.CCVideoPublic(job))
		return
	}
	if redirect := c.Query("redirect"); redirect == "1" || redirect == "true" {
		var expiry *time.Time
		if key != nil && key.ExpiresAt != nil {
			exp := *key.ExpiresAt
			expiry = &exp
		}
		if res, signErr := h.gatewayService.PresignCCVideoURL(ctx, job, expiry); signErr == nil && res != nil && res.Direct && res.URL != "" {
			c.Header("Referrer-Policy", "no-referrer")
			c.Redirect(http.StatusFound, res.URL)
			return
		}
	}
	body, n, ct, err := h.gatewayService.OpenCCVideo(ctx, job)
	if err != nil {
		h.errorResponse(c, 409, "video_not_ready", "Video content not available")
		return
	}
	defer func() { _ = body.Close() }()
	c.DataFromReader(200, n, ct, body, map[string]string{"X-Content-Type-Options": "nosniff"})
}
