package routes

import (
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func firstExtBridge(bridges []*middleware.ExtBridgeProxy) *middleware.ExtBridgeProxy {
	if len(bridges) != 0 {
		return bridges[0]
	}
	return nil
}

func rewardsBridge(h *handler.RewardsHandler, bridges []*middleware.ExtBridgeProxy) (string, *middleware.ExtBridgeProxy) {
	if bridge := firstExtBridge(bridges); bridge != nil {
		return bridge.ModuleState("rewards"), bridge
	}
	return h.RewardsModuleState(), nil
}

func rewardsGroup(group *gin.RouterGroup, state string, limit int64) *gin.RouterGroup {
	if state == "frozen" {
		group = group.Group("/rewards", func(c *gin.Context) {
			switch c.Request.Method {
			case http.MethodGet, http.MethodHead, http.MethodOptions:
				c.Next()
			default:
				middleware.AbortWithError(c, 503, "MAINTENANCE_WINDOW", "Rewards are read-only during maintenance")
			}
		})
		group.Use(middleware.RequestBodyLimit(limit))
		return group
	}
	return group.Group("/rewards", middleware.RequestBodyLimit(limit))
}

func rewardsForward(bridge *middleware.ExtBridgeProxy) gin.HandlerFunc {
	if bridge != nil {
		return bridge.Middleware("rewards", true)
	}
	return func(c *gin.Context) {
		middleware.AbortWithError(c, 503, "EXT_BRIDGE_UNAVAILABLE", "Extension service unavailable")
	}
}

func registerRewardsUserRoutes(authenticated *gin.RouterGroup, h *handler.RewardsHandler, bridges ...*middleware.ExtBridgeProxy) {
	if h == nil {
		return
	}
	state, bridge := rewardsBridge(h, bridges)
	r := rewardsGroup(authenticated, state, 16<<10)
	endpoint := h.User
	if state == "ext" {
		endpoint = func(string) gin.HandlerFunc { return rewardsForward(bridge) }
	}
	for _, path := range []string{"overview", "credits", "lottery", "farm", "minigames", "cards"} {
		r.GET("/"+path, endpoint(path))
	}
	for _, path := range []string{"challenge", "checkin", "lottery/draw", "farm/plant", "farm/water", "farm/harvest", "farm/clear-pest", "farm/exchange", "minigames/score", "minigames/claim",
		"cards/mark-seen", "cards/packs/open", "cards/salvage", "cards/holo", "cards/showcase"} {
		r.POST("/"+path, endpoint(path))
	}
}

func registerRewardsAdminRoutes(admin *gin.RouterGroup, h *handler.RewardsHandler, bridges ...*middleware.ExtBridgeProxy) {
	if h == nil {
		return
	}
	state, bridge := rewardsBridge(h, bridges)
	r := rewardsGroup(admin, state, 256<<10)
	moved := func(action string) []gin.HandlerFunc { return []gin.HandlerFunc{h.Admin(action)} }
	stats := h.Admin("stats")
	if state == "ext" {
		moved = func(string) []gin.HandlerFunc {
			return []gin.HandlerFunc{middleware.RequireExtRewardsAdminJWT, rewardsForward(bridge)}
		}
		stats = h.ExtAdminStats(bridge)
	}
	r.GET("/config", moved("config/get")...)
	r.PUT("/config", moved("config/put")...)
	r.GET("/stats", stats)
	r.GET("/buckets", h.Admin("buckets"))
	r.POST("/buckets/:id/revoke", h.Admin("buckets/revoke"))
	r.POST("/grants", h.Admin("grants"))
	r.GET("/cards/catalog", moved("cards/catalog")...)
	r.POST("/cards/catalog", moved("cards/catalog/create")...)
	r.PUT("/cards/catalog/:card_id", moved("cards/catalog/update")...)
	r.GET("/cards/stats", moved("cards/stats")...)
	r.GET("/cards/users/:user_id", moved("cards/users")...)
	r.POST("/cards/grants", moved("cards/grants")...)
}

func registerInternalRewardsRoutes(s RootScope) {
	if s.Cfg == nil || !s.Cfg.InternalAPI.Enabled || s.Handlers == nil || s.Handlers.Rewards == nil {
		return
	}
	h := s.Handlers.Rewards
	internal := s.Engine.Group("/internal/v1")
	if s.InternalDeps == nil || s.InternalDeps.HMAC == nil {
		internal.Use(func(c *gin.Context) {
			middleware.AbortInternalRewardsError(c, 503, "INTERNAL_AUTH_UNAVAILABLE", "Internal authentication unavailable")
		})
	} else {
		internal.Use(s.InternalDeps.HMAC.InternalHMACAuth(middleware.InternalRewardsScope))
	}
	internal.POST(service.ExtBonusGrantPath[len("/internal/v1"):], h.InternalBonusGrant)
	internal.GET("/wallet/bonus-credits/user/:id", h.InternalBonusCredits)
	internal.POST("/auth/verify-captcha", h.InternalVerifyCaptcha)
	internal.GET("/auth/captcha-status", h.InternalCaptchaStatus)
	internal.POST("/users/lookup", h.InternalUsersLookup)
	internal.PUT("/rewards/policy-sync", h.InternalPolicySync)
}
