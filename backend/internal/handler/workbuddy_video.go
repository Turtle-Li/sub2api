package handler

import (
	"context"
	"errors"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

func (h *OpenAIGatewayHandler) KlingVideoGeneration(c *gin.Context) {
	setActualUpstreamEndpoint(c, EndpointVideos)
	h.handleGrokMedia(c, service.KlingVideoCreate, "")
}

func (h *OpenAIGatewayHandler) WorkBuddyVideoStatus(c *gin.Context) {
	setActualUpstreamEndpoint(c, EndpointVideos)
	h.handleGrokMedia(c, service.WorkBuddyVideoStatus, c.Param("request_id"))
}

func (h *OpenAIGatewayHandler) WorkBuddyVideoContent(c *gin.Context) {
	setActualUpstreamEndpoint(c, EndpointVideos)
	h.handleGrokMedia(c, service.WorkBuddyVideoContent, c.Param("request_id"))
}

func (h *OpenAIGatewayHandler) forwardWorkBuddyVideoContent(ctx context.Context, c *gin.Context, account *service.Account, job *service.DurableVideoJob, log *zap.Logger) {
	if !h.gatewayService.WorkBuddyVideoAccountMatches(account, job.Model) {
		h.errorResponse(c, http.StatusNotFound, "not_found_error", "Bound video account is unavailable")
		return
	}
	c.Header("Cache-Control", "private, no-store")
	if job.State != "completed" && job.ReviewReason != service.GoodPutReviewUsageUnverified {
		h.errorResponse(c, http.StatusConflict, "video_not_ready", "The video is not available for download")
		return
	}
	if err := h.gatewayService.WriteWorkBuddyVideoContent(ctx, c, account, job); err != nil {
		h.writeWorkBuddyVideoError(c, log, err)
	}
}

func (h *OpenAIGatewayHandler) writeWorkBuddyVideoError(c *gin.Context, log *zap.Logger, err error) {
	log.Warn("video_relay.request_failed", zap.Error(err))
	if c.Writer.Written() {
		return
	}
	var videoErr *service.GoodPutVideoError
	if errors.As(err, &videoErr) {
		h.errorResponse(c, videoErr.Status, videoErr.Code, videoErr.Message)
		return
	}
	h.errorResponse(c, http.StatusBadGateway, "upstream_error", "The video request could not be completed")
}
