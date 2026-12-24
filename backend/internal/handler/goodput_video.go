package handler

import (
	"context"
	"errors"
	"net/http"
	"time"

	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

func (h *OpenAIGatewayHandler) GoodPutVideoGeneration(c *gin.Context) {
	setActualUpstreamEndpoint(c, EndpointVideos)
	h.handleGrokMedia(c, service.GoodPutVideoCreate, "")
}

func (h *OpenAIGatewayHandler) GoodPutVideoStatus(c *gin.Context) {
	setActualUpstreamEndpoint(c, EndpointVideos)
	h.handleGrokMedia(c, service.GoodPutVideoStatus, c.Param("request_id"))
}

func (h *OpenAIGatewayHandler) GoodPutVideoContent(c *gin.Context) {
	setActualUpstreamEndpoint(c, EndpointVideos)
	h.handleGrokMedia(c, service.GoodPutVideoContent, c.Param("request_id"))
}

type goodPutVideoDispatch struct {
	endpoint service.GrokMediaEndpoint
	id       string
	request  *service.GoodPutVideoRequest
	pending  *service.GrokVideoPendingBilling
	job      *service.DurableVideoJob
	account  *service.Account
	key      *service.APIKey
	subject  middleware.AuthSubject
	log      *zap.Logger
}

func (h *OpenAIGatewayHandler) forwardGoodPutVideo(ctx context.Context, c *gin.Context, opts goodPutVideoDispatch) {
	if opts.request != nil {
		task, err := h.gatewayService.SubmitGoodPutVideoJob(ctx, opts.key, opts.account, opts.request)
		if err != nil {
			h.writeGoodPutVideoError(c, opts.log, err)
			return
		}
		info := opts.request.Info()
		model := info.Model
		if task.LogFailure(model, opts.account.ID) {
			SetCLIActivityMeta(c, func(m *CLIActivityMeta) { m.ErrorDetail = task.FailureDetail() })
		}
		h.gatewayService.ReportOpenAIAccountScheduleResult(opts.account, model, true, nil)
		c.Header("Cache-Control", "private, no-store")
		h.gatewayService.BindGoodPutStudioPoster(ctx, opts.account, task)
		c.JSON(http.StatusAccepted, task.Public(model, task.BillableSeconds(model, info.DurationSeconds, info.Resolution)))
		return
	}
	pending := opts.pending
	task, err := h.gatewayService.GetGoodPutVideoTask(ctx, opts.account, pending.UpstreamTaskID)
	if err != nil {
		h.writeGoodPutVideoError(c, opts.log, err)
		return
	}
	if task.ID() != opts.id {
		videoError(c, http.StatusBadGateway, "upstream_error", service.VideoPollMessage)
		return
	}
	if task.LogFailure(pending.Model, opts.account.ID) {
		SetCLIActivityMeta(c, func(m *CLIActivityMeta) { m.ErrorDetail = task.FailureDetail() })
	}
	billedSeconds := task.BillableSeconds(pending.Model, pending.VideoDurationSeconds, pending.VideoResolution)
	if opts.job != nil && opts.job.State == "completed" {
		billedSeconds = opts.job.BilledSeconds
		if billedSeconds == 0 && !service.IsGoodPutWanVideoModel(pending.Model) {
			// Before actual-usage settlement, completed rows required an exact match.
			billedSeconds = opts.job.Seconds
		}
	}
	if task.Completed() && opts.job == nil && billedSeconds > 0 {
		result := &service.OpenAIForwardResult{
			ResponseID: task.ID(), Model: pending.Model, BillingModel: pending.BillingModel, UpstreamModel: pending.UpstreamModel,
			VideoDurationSeconds: billedSeconds, VideoResolution: pending.VideoResolution, VideoCount: 1,
			Duration: service.GrokVideoE2EDuration(pending.CreatedAt, time.Now()),
		}
		if bill := prepareGrokVideoCompletionBilling(ctx, h, opts.log, opts.key, opts.subject, task.ID(), result); bill != nil {
			recordGrokMediaUsage(c, h, opts.log, opts.key, opts.subject, nil, opts.account, bill, bill.Model, nil, task.ID(), true)
		}
	}
	h.gatewayService.ReportOpenAIAccountScheduleResult(opts.account, pending.Model, true, nil)
	c.Header("Cache-Control", "private, no-store")
	if opts.endpoint == service.GoodPutVideoContent {
		if !task.Completed() {
			videoError(c, http.StatusConflict, "video_not_ready", service.VideoPollMessage)
			return
		}
		err := h.gatewayService.WriteGoodPutVideoContent(ctx, c, opts.account, task)
		h.gatewayService.RecordGoodPutContentOutcome(ctx, opts.job, err != nil)
		if err != nil {
			h.writeGoodPutVideoError(c, opts.log, err)
		}
		return
	}
	h.gatewayService.BindGoodPutStudioPoster(ctx, opts.account, task)
	c.JSON(http.StatusOK, task.Public(pending.Model, billedSeconds))
}

func (h *OpenAIGatewayHandler) writeGoodPutVideoError(c *gin.Context, log *zap.Logger, err error) {
	log.Warn("goodput_video.request_failed")
	if c.Writer.Written() {
		return
	}
	var upstream *service.GoodPutVideoError
	if errors.As(err, &upstream) {
		videoError(c, upstream.Status, upstream.Code, upstream.Message)
		return
	}
	videoError(c, http.StatusBadGateway, "upstream_error", "提交结果待核实，请查询原任务状态，切勿重复生成")
}
