package routes

import (
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
)

func registerRewardsUserRoutes(authenticated *gin.RouterGroup, h *handler.RewardsHandler) {
	if h == nil {
		return
	}
	r := authenticated.Group("/rewards", middleware.RequestBodyLimit(16<<10))
	for _, path := range []string{"overview", "credits", "lottery", "farm", "minigames", "cards"} {
		r.GET("/"+path, h.User(path))
	}
	for _, path := range []string{"challenge", "checkin", "lottery/draw", "farm/plant", "farm/water", "farm/harvest", "farm/clear-pest", "farm/exchange", "minigames/score", "minigames/claim",
		"cards/mark-seen", "cards/packs/open", "cards/salvage", "cards/holo", "cards/showcase"} {
		r.POST("/"+path, h.User(path))
	}
}

func registerRewardsAdminRoutes(admin *gin.RouterGroup, h *handler.RewardsHandler) {
	if h == nil {
		return
	}
	r := admin.Group("/rewards", middleware.RequestBodyLimit(256<<10))
	r.GET("/config", h.Admin("config/get"))
	r.PUT("/config", h.Admin("config/put"))
	r.GET("/stats", h.Admin("stats"))
	r.GET("/buckets", h.Admin("buckets"))
	r.POST("/buckets/:id/revoke", h.Admin("buckets/revoke"))
	r.POST("/grants", h.Admin("grants"))
	r.GET("/cards/catalog", h.Admin("cards/catalog"))
	r.POST("/cards/catalog", h.Admin("cards/catalog/create"))
	r.PUT("/cards/catalog/:card_id", h.Admin("cards/catalog/update"))
	r.GET("/cards/stats", h.Admin("cards/stats"))
	r.GET("/cards/users/:user_id", h.Admin("cards/users"))
	r.POST("/cards/grants", h.Admin("cards/grants"))
}
