package routes

import (
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
)

func registerSupportKBGapPublicRoutes(v1 *gin.RouterGroup, h *handler.TeamWorkspaceHandler, limiter *middleware.PanelRateLimiter) {
	if v1 == nil || h == nil {
		return
	}
	grp := v1.Group("/support/kb-gaps", middleware.RequestBodyLimit(32*1024))
	if limiter != nil {
		grp.Use(limiter.PublicIP())
	}
	grp.POST("/ingest", h.IngestSupportKBGap)
}

func registerSupportKBGapAdminRoutes(admin *gin.RouterGroup, h *handler.TeamWorkspaceHandler) {
	if admin == nil || h == nil {
		return
	}
	gaps := admin.Group("/support-kb/gaps")
	gaps.GET("", h.AdminListSupportKBGaps)
	gaps.POST("", h.AdminCreateSupportKBGap)
	gaps.PATCH("/:id", h.AdminReviewSupportKBGap)
	gaps.DELETE("/:id", h.AdminDeleteSupportKBGap)
}
