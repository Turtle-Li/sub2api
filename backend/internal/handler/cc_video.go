package handler

import (
	"errors"
	"net/http"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

func ccTierUnavailable(c *gin.Context, model string, models []service.VideoStudioModel, tier string, sizes []string) {
	c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{
		"code": 400, "reason": "VIDEO_TIER_UNAVAILABLE_UPSTREAM", "retry_policy": "do_not_retry",
		"message":         tier + " 档位在上游不可用，未扣费，请切换可用分辨率或模型",
		"available_sizes": sizes, "alternatives": service.CCVideoSuggestedAlternatives(model, models),
	})
}

func ccModelUnavailable(c *gin.Context, model string, models []service.VideoStudioModel, cooling bool) {
	body := gin.H{
		"code": 503, "reason": "VIDEO_MODEL_UNAVAILABLE_UPSTREAM", "retry_policy": "do_not_retry",
		"message":      "该模型已在上游下架，未扣费，请勿重复生成，请切换其他可用模型",
		"alternatives": service.CCVideoSuggestedAlternatives(model, models),
	}
	if cooling {
		c.Header("Retry-After", "300")
		body["reason"], body["message"] = "VIDEO_UPSTREAM_TEMPORARILY_UNAVAILABLE", "上游渠道暂不可用，未扣费，请稍后重新查询报价或切换可用模型"
		body["retry_after"], body["retry_policy"] = 300, "retry_after_delay"
	}
	c.AbortWithStatusJSON(http.StatusServiceUnavailable, body)
}

func (h *OpenAIGatewayHandler) CCVideoGeneration(c *gin.Context) {
	h.handleGrokMedia(c, service.CCVideoCreate, "")
}
func (h *OpenAIGatewayHandler) forwardCCVideo(c *gin.Context, key *service.APIKey, r *service.CCVideoRequest) {
	job, err := h.gatewayService.SubmitCCVideoJob(c.Request.Context(), key, r)
	c.Set(hybridNotSentKey, service.CCRejectedBeforeSend(job, err))
	switch {
	case errors.Is(err, service.ErrCCCatalogUnavailable):
		videoErrorWithReceipt(c, 503, "video_catalog_unavailable", service.ErrCCCatalogUnavailable.Error(), job)
	case errors.Is(err, service.ErrCCFramesAndReferencesConflict):
		videoError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
	case errors.Is(err, service.ErrCCQuoteChanged):
		videoError(c, 409, "video_quote_changed", err.Error())
	case errors.Is(err, service.ErrCCMarginFloorBlocked):
		videoError(c, http.StatusServiceUnavailable, "video_tier_temporarily_unavailable", err.Error())
	case errors.Is(err, service.ErrCCInputUnavailable):
		videoErrorWithReceipt(c, 422, "video_input_unavailable", service.ErrCCInputUnavailable.Error(), job)
	case errors.Is(err, service.ErrCCInputUpload):
		videoErrorWithReceipt(c, 503, "video_input_upload_failed", service.ErrCCInputUpload.Error(), job)
	case errors.Is(err, service.ErrGoodPutVideoFunds):
		videoError(c, 402, "insufficient_balance", "余额不足，本次未提交")
	case errors.Is(err, service.ErrGoodPutVideoLimit):
		videoError(c, 429, "video_limit", ccVideoLimitMessage)
	case err != nil:
		fields := []zap.Field{zap.String("err", service.CCVideoSubmitDiagnostic(err))}
		if key != nil {
			fields = append(fields, zap.Int64("user_id", key.UserID), zap.Int64("group_id", derefGroupID(key.GroupID)))
		}
		if r != nil {
			fields = append(fields, zap.String("model", r.Model), zap.String("size", r.Size), zap.Int("seconds", r.Seconds))
		}
		logger.L().Error("cc_video.submit_failed", fields...)
		videoError(c, 503, "video_unavailable", service.VideoUnavailableMessage)
	default:
		if middleware.GetCLIPrincipal(c) != nil {
			SetCLIActivityMeta(c, func(m *CLIActivityMeta) {
				hold := job.HoldAmount
				m.HoldAmount = &hold
				// dispatchCC returns failed only after FinishVideoJob released
				// the reservation. An unconfirmed release returns review instead.
				if job.State == "failed" {
					m.Status = service.MediaActivityStatusFailed
					m.RefundState = service.MediaActivityRefundFull
					m.ChargedAmount = new(float64)
					m.ErrorCode = firstNonEmpty(job.FailureCode, "generation_failed")
					if job.FailureCode == "upstream_overloaded" {
						m.ErrorDetail = service.VideoOverloadedMessage
					}
				}
			})
		}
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
		videoError(c, 503, "video_unavailable", service.VideoPollMessage)
		return
	}
	if job == nil {
		videoError(c, 404, "not_found_error", "未找到该视频任务")
		return
	}
	c.Header("Cache-Control", "private, no-store")
	if !content {
		c.JSON(http.StatusOK, service.CCVideoPublic(job))
		return
	}
	if job.CCDeliveryDelayed() {
		videoDeliveryDelayed(c, id)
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
		videoContentError(c, err)
		return
	}
	defer func() { _ = body.Close() }()
	c.DataFromReader(200, n, ct, body, map[string]string{"X-Content-Type-Options": "nosniff"})
}

func videoContentError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrVideoContentPending):
		c.Header("Retry-After", "5")
		videoError(c, 409, "video_not_ready", "视频正在归档，请稍后重试下载，请勿重复生成")
	case videoObjectMissing(err):
		videoError(c, 410, "video_content_gone", "视频已过期或已删除")
	default:
		videoError(c, 503, "video_unavailable", service.VideoPollMessage)
	}
}

func videoObjectMissing(err error) bool {
	return errors.Is(err, service.ErrStudioThumbnailObjectMissing) || errors.Is(err, service.ErrBatchImageDeliveryObjectMissing)
}

func videoDeliveryDelayed(c *gin.Context, id string) {
	c.Header("Retry-After", "300")
	c.Header("Cache-Control", "private, no-store")
	c.AbortWithStatusJSON(http.StatusConflict, gin.H{"code": 409, "reason": "video_delivery_delayed", "resource_id": id, "retry_policy": "poll_only", "resubmit_allowed": false, "phase": "delivery_delayed", "generation_status": "succeeded", "billing_status": "held", "charged": false, "message": service.CCVideoDelayedMessage, "error": gin.H{"type": "video_delivery_delayed", "code": "video_delivery_delayed", "message": service.CCVideoDelayedMessage}})
}
