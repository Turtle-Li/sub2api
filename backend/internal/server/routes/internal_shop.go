package routes

import (
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func registerInternalShopRoutes(s RootScope) {
	if s.Cfg == nil || !s.Cfg.InternalAPI.Enabled || s.Handlers == nil || s.Handlers.Shop == nil {
		return
	}
	h := s.Handlers.Shop
	internal := s.Engine.Group(service.ExtShopInternalPrefix, shopNoStore)
	if s.InternalDeps == nil || s.InternalDeps.HMAC == nil {
		internal.Use(func(c *gin.Context) {
			middleware.AbortInternalOperationError(c, http.StatusServiceUnavailable, "INTERNAL_AUTH_UNAVAILABLE", "Internal authentication unavailable")
		})
	} else {
		internal.Use(s.InternalDeps.HMAC.InternalHMACAuth(middleware.InternalShopScope))
	}
	internal.GET("/orders/sync", h.InternalSyncOrders)
	internal.GET("/orders/:id/state", h.InternalOrderState)
	internal.POST("/orders/:id/complete", h.InternalCompleteOrder)
	internal.POST("/orders/:id/audit", h.InternalAuditOrder)
	internal.POST("/notifications/email", h.InternalEmail)
	internal.POST("/notifications/feishu", h.InternalFeishu)
}
