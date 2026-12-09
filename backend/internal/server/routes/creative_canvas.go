package routes

import (
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/gin-gonic/gin"
)

func registerCreativeCanvasRoutes(auth *gin.RouterGroup, h *handler.CreativeCanvasHandler) {
	g := auth.Group("/creative-canvases")
	g.GET("", h.List)
	g.POST("", h.Create)
	g.GET("/director/capabilities", h.DirectorCapabilities)
	g.GET("/:id", h.Get)
	g.POST("/:id/duplicate", h.Duplicate)
	g.POST("/:id/storyboard", h.ApplyStoryboard)
	g.POST("/:id/director/patch", h.ApplyDirectorPatch)
	g.PUT("/:id", h.Put)
	g.DELETE("/:id", h.Delete)
	g.POST("/:id/nodes/:node/attempts", h.Bind)
}

func registerCanvasExportRoutes(auth *gin.RouterGroup, h *handler.CanvasExportHandler) {
	if h == nil {
		return
	}
	g := auth.Group("/creative-canvases")
	g.GET("/export-capabilities", h.Capabilities)
	g.GET("/overlays", h.ListOverlays)
	g.POST("/overlays", h.UploadOverlay)
	g.GET("/overlays/:overlay_id/content", h.OverlayContent)
	g.DELETE("/overlays/:overlay_id", h.DeleteOverlay)
	g.POST("/:id/exports", h.CreateExport)
	g.GET("/:id/exports", h.ListExports)
	g.GET("/:id/exports/:export_id", h.GetExport)
	g.GET("/:id/exports/:export_id/content", h.ExportContent)
}
