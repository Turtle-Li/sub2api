package routes

import (
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func channelMonitorModeV3Guard(settings *service.SettingService) gin.HandlerFunc {
	return func(c *gin.Context) {
		if settings == nil || !settings.GetChannelMonitorRuntime(c.Request.Context()).V3Active() {
			response.ErrorFrom(c, service.ErrChannelMonitorDisabled)
			c.Abort()
			return
		}
		c.Next()
	}
}

func channelMonitorV3MovedToExt(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	middleware.AbortWithError(c, http.StatusServiceUnavailable, "MODULE_MOVED_TO_EXT", "Channel monitor v3 is served by the extension service")
}

func registerChannelMonitorV3PublicRoutes(v1 *gin.RouterGroup, _ *handler.Handlers, settings *service.SettingService, limiter *middleware.PanelRateLimiter, bridges ...*middleware.ExtBridgeProxy) {
	monitor := v1.Group("/public/channel-monitor-v3")
	monitor.Use(limiter.PublicIP(), middleware.BackendModeUserGuard(settings), channelMonitorModeV3Guard(settings))
	target := channelMonitorV3MovedToExt
	if bridge := firstExtBridge(bridges); bridge != nil && bridge.ModuleState(service.ExtMonitorV3Module) == "ext" {
		target = bridge.Middleware(service.ExtMonitorV3Module, false)
	}
	monitor.GET("/status", target)
	monitor.GET("/incidents", target)
}

func registerChannelMonitorV3UserRoutes(auth *gin.RouterGroup, _ *handler.Handlers, settings *service.SettingService, limiter *middleware.PanelRateLimiter, bridges ...*middleware.ExtBridgeProxy) {
	monitor := auth.Group("/channel-monitor-v3")
	monitor.Use(limiter.Heavy(), channelMonitorModeV3Guard(settings))
	target := channelMonitorV3MovedToExt
	if bridge := firstExtBridge(bridges); bridge != nil && bridge.ModuleState(service.ExtMonitorV3Module) == "ext" {
		target = bridge.Middleware(service.ExtMonitorV3Module, true)
	}
	monitor.GET("/status", target)
	monitor.GET("/incidents", target)
}

func registerChannelMonitorV3AdminRoutes(admin *gin.RouterGroup, h *handler.Handlers, bridges ...*middleware.ExtBridgeProxy) {
	monitor := admin.Group("/channel-monitor-v3")
	read := []gin.HandlerFunc{channelMonitorV3MovedToExt}
	write := []gin.HandlerFunc{channelMonitorV3MovedToExt}
	mode := []gin.HandlerFunc{h.ChannelMonitorV3.SetMode}
	if bridge := firstExtBridge(bridges); bridge != nil {
		switch bridge.ModuleState(service.ExtMonitorV3Module) {
		case "ext":
			read = []gin.HandlerFunc{middleware.RequireFullExtAdminJWT, bridge.Middleware(service.ExtMonitorV3Module, true)}
			write = read
		case "frozen":
			write = []gin.HandlerFunc{bridge.Middleware(service.ExtMonitorV3Module, true)}
			mode = write
		}
	}
	monitor.PUT("/mode", mode...)
	monitor.GET("/settings", read...)
	monitor.PUT("/config", write...)
	monitor.POST("/categories", write...)
	monitor.PUT("/categories/:id", write...)
	monitor.DELETE("/categories/:id", write...)
	monitor.POST("/components", write...)
	monitor.PUT("/components/:id", write...)
	monitor.DELETE("/components/:id", write...)
	monitor.POST("/reorder", write...)
	monitor.GET("/status", read...)
	monitor.GET("/incidents", read...)
}

func registerInternalMonitorV3Routes(s RootScope) {
	if s.Cfg == nil || !s.Cfg.InternalAPI.Enabled || s.Handlers == nil || s.Handlers.ChannelMonitorV3 == nil {
		return
	}
	h := s.Handlers.ChannelMonitorV3
	internal := s.Engine.Group("/internal/v1/monitor/v3")
	if s.InternalDeps == nil || s.InternalDeps.HMAC == nil {
		internal.Use(func(c *gin.Context) {
			middleware.AbortInternalOperationError(c, 503, "INTERNAL_AUTH_UNAVAILABLE", "Internal authentication unavailable")
		})
	} else {
		internal.Use(s.InternalDeps.HMAC.InternalHMACAuth(middleware.InternalMonitorScope))
	}
	internal.PUT("/probe-config-sync", h.InternalProbeConfigSync)
	internal.GET("/sync", h.InternalSync)
	internal.PUT("/status-snapshot", h.InternalWriteStatusSnapshot)
	internal.POST("/alerts/notify", h.InternalNotifyAlert)
}
