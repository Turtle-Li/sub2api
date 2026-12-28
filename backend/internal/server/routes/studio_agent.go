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
		// Direct endpoints: regular API keys resolve automatically to their bound group.
		direct := a.Group("", middleware.StudioAgentDirectAuth(keys, cfg, kind))
		mountStudioAgentEndpoints(direct, kind, h, body, budget)
		// Channel-scoped endpoints: preserved for backward compatibility with legacy stm1.* keys and explicit channel calls.
		a.GET("/channels", middleware.StudioAgentAuth(keys, cfg, kind, true))
		channel := a.Group("/channels/:channel", middleware.StudioAgentAuth(keys, cfg, kind, false))
		mountStudioAgentEndpoints(channel, kind, h, body, budget)
	}
}

func mountStudioAgentEndpoints(c *gin.RouterGroup, kind string, h *handler.Handlers, body gin.HandlerFunc, budget *httputil.BodyMemoryBudget) {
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
		return
	}
	g := h.OpenAIGateway
	c.GET("/models", g.VideoStudioModels)
	c.GET("/jobs", g.VideoStudioList)
	c.POST("/jobs", middleware.RequestBodyLimit(handler.VideoStudioMuseBodyLimit, budget), g.PrepareVideoStudioSubmit, g.VideoStudioSubmit)
	c.GET("/jobs/:id", g.PrepareVideoStudioRead, g.VideoStudioGet)
	c.GET("/jobs/:id/direct", g.PrepareVideoStudioRead, g.VideoStudioContentURL)
	c.GET("/jobs/:id/content-url", g.PrepareVideoStudioRead, g.VideoStudioContentURL)
	c.GET("/jobs/:id/content", g.PrepareVideoStudioRead, g.VideoStudioContent)
}
