package handler

import (
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func museVideoInputMessage(err error) string {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "video_mode"):
		return "video_mode 仅支持 edit（编辑）或 extend（续拍），并且需要参考视频"
	case strings.Contains(msg, "duration"):
		return "请检查视频时长，duration 和 seconds 须一致且为 4–30 秒"
	case strings.Contains(msg, "prompt"):
		return "请填写视频提示词"
	case strings.Contains(msg, "reference"):
		return "请检查参考素材的格式、大小和数量"
	default:
		return "视频参数无效，请核对请求格式和可用选项"
	}
}

// Read failures never authorize another paid submission, even on HTTP 429.
func videoError(c *gin.Context, status int, code, message string) {
	videoErrorWithReceipt(c, status, code, message, nil)
}

func videoErrorWithReceipt(c *gin.Context, status int, code, message string, job *service.DurableVideoJob) {
	if c.Request.Method == http.MethodPost && code == "rate_limit_error" {
		message = service.VideoBusyMessage
	}
	if c.Request.Method != http.MethodPost && (status >= 500 || status == 429) {
		message = service.VideoPollMessage
	}
	out := gin.H{"error": gin.H{"type": code, "code": code, "message": message}}
	if job != nil && job.State == "failed" {
		out["id"] = job.PublicID
	}
	switch {
	case c.Request.Method != http.MethodPost || strings.Contains(code, "unconfirmed") || strings.Contains(code, "uncertain") || strings.HasSuffix(code, "receipt_unavailable") || code == "video_not_ready" || strings.Contains(message, "切勿重复") || message == service.VideoPollMessage:
		out["retry_policy"], out["resubmit_allowed"] = "poll_only", false
	case code == "video_input_upload_failed" || code == "video_catalog_unavailable" || message == service.VideoBusyMessage || message == service.VideoUnavailableMessage || message == service.VideoPriceMessage || message == service.VideoPreparationMessage:
		out["retry_policy"], out["charged"] = "retry_after_delay", false
	}
	c.JSON(status, out)
}
