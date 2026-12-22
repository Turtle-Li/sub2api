package service

import "github.com/gin-gonic/gin"

const (
	VideoUnavailableMessage = "视频生成服务暂时波动，本次未扣费，请稍后重试"
	VideoBusyMessage        = "上游通道繁忙，本次未扣费，请稍后重试"
	VideoOverloadedMessage  = "当前模型繁忙，请稍后再试"
	VideoPreparationMessage = "视频提交前准备失败，本次未扣费，请稍后重试"
	VideoReviewMessage      = "提交结果待核实，费用暂冻结未扣款，请查询原任务状态，切勿重复生成"
	VideoPollMessage        = "成片暂未就绪，请稍后查询原任务，切勿重复提交"
	VideoPriceMessage       = "暂时无法确认视频价格，本次未扣费，请稍后重试"
	VideoFailedMessage      = "视频生成失败，本次未扣费，请检查素材和参数后重试"
)

func videoReview(out gin.H) {
	out["error"] = gin.H{"code": "outcome_unconfirmed", "message": VideoReviewMessage}
	out["message"] = VideoReviewMessage
	out["retry_policy"], out["resubmit_allowed"] = "poll_only", false
	out["billing_status"], out["charged"] = "held", false
}
