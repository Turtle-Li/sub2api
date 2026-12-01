package routes

import (
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// The public surface is intentionally enumerated. In particular it is not a generic proxy.
func registerStudioAgentRoutes(r *gin.Engine, h *handler.Handlers, keys *service.APIKeyService, cfg *config.Config, body gin.HandlerFunc, budget *httputil.BodyMemoryBudget, common ...gin.HandlerFunc) {
	if keys == nil || h.APIKey == nil {
		return
	}
	for _, kind := range []string{"image", "video"} {
		a := r.Group("/v1/media/"+kind, common...)
		a.GET("/channels", middleware.StudioAgentAuth(keys, cfg, kind, true))
		c := a.Group("/channels/:channel", middleware.StudioAgentAuth(keys, cfg, kind, false))
		c.GET("/usage", h.APIKey.StudioAgentUsage)
		if kind == "image" {
			b := h.BatchImage
			c.GET("/models", b.Models)
			c.GET("/jobs", b.List)
			c.POST("/jobs", body, middleware.GroupModelAllowlist(), middleware.RejectConflictingRequestFields(), b.Submit)
			c.GET("/jobs/:id", b.Get)
			c.GET("/jobs/:id/items", b.Items)
			c.GET("/jobs/:id/items/:custom_id/content", b.ItemContent)
			c.GET("/jobs/:id/result-files", b.ResultFiles)
			continue
		}
		g := h.OpenAIGateway
		c.GET("/models", g.VideoStudioModels)
		c.GET("/jobs", g.VideoStudioList)
		c.POST("/jobs", middleware.RequestBodyLimit(handler.VideoStudioBodyLimit, budget), g.PrepareVideoStudioSubmit, g.VideoStudioSubmit)
		c.GET("/jobs/:id", g.PrepareVideoStudioRead, g.VideoStudioGet)
		c.GET("/jobs/:id/content", g.PrepareVideoStudioRead, g.VideoStudioContent)
	}
}
