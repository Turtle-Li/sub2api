package routes

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
)

func registerVideoBreakdownRoutes(s UserScope) {
	h := s.Handlers.VideoBreakdown
	if h == nil {
		return
	}
	limit := int64(512 << 20)
	if s.Cfg != nil && s.Cfg.Gateway.RequestBodyMemoryBudgetBytes > 0 {
		limit = min(limit, s.Cfg.Gateway.RequestBodyMemoryBudgetBytes)
	}
	g := s.Authenticated.Group("/video-breakdown")
	g.GET("/capabilities", h.Capabilities)
	g.POST("/quote", h.Quote)
	g.POST("/jobs", middleware.RequestBodyLimit(h.BodyLimit(), httputil.NewBodyMemoryBudget(limit)), h.Submit)
	g.GET("/jobs", h.List)
	g.GET("/jobs/:id", h.Get)
	g.GET("/jobs/:id/markdown", h.Markdown)
	g.POST("/jobs/:id/clone-plan", h.ClonePlan)
	g.POST("/jobs/:id/to-canvas", h.ToCanvas)
}
