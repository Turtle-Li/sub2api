package handler

import (
	"context"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *OpenAIGatewayHandler) forwardStudioWalletMuse(c *gin.Context, ctx context.Context, endpoint service.GrokMediaEndpoint, id string, j *service.DurableVideoJob, key *service.APIKey, a *service.Account, info service.GrokMediaRequestInfo, body []byte) {
	if endpoint != service.MuseVideoCreate {
		_, r, err := h.gatewayService.ForwardMuseVideo(ctx, c, a, endpoint, id, nil)
		if err == nil {
			h.gatewayService.ObserveMuseStudioJob(ctx, j, r)
		} else if !c.Writer.Written() && !service.IsResponseCommitted(c) {
			videoError(c, 502, "upstream_error", service.VideoPollMessage)
		}
		return
	}
	r, err := h.gatewayService.SubmitMuseStudioJob(ctx, c, key, a, info, body)
	if err == nil {
		c.JSON(202, r)
		return
	}
	if c.Writer.Written() || service.IsResponseCommitted(c) {
		return
	}
	switch {
	case errors.Is(err, service.ErrVideoStudioWalletUnavailable):
		videoError(c, 503, "studio_wallet_unavailable", service.VideoUnavailableMessage)
	case errors.Is(err, service.ErrGoodPutVideoFunds):
		videoError(c, 402, "insufficient_balance", "余额或可用额度不足，本次未扣费")
	case errors.Is(err, service.ErrGoodPutVideoLimit):
		videoError(c, 429, "video_wallet_limit", "已有任务正在处理或待确认，请查询原任务，切勿重复生成")
	case errors.Is(err, service.ErrGoodPutVideoGroup):
		videoError(c, 403, "group_unavailable", "当前分组未开通此视频模型")
	case errors.Is(err, service.ErrVideoStudioQuoteChanged):
		videoError(c, 409, "studio_quote_changed", "报价已变化，请重新确认")
	default:
		videoError(c, 502, "studio_receipt_uncertain", service.VideoReviewMessage)
	}
}
