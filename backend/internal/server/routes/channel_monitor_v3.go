package routes

import (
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

func registerChannelMonitorV3PublicRoutes(v1 *gin.RouterGroup, h *handler.Handlers, settings *service.SettingService, limiter *middleware.PanelRateLimiter, bridges ...*middleware.ExtBridgeProxy) {
	monitor := v1.Group("/public/channel-monitor-v3")
	monitor.Use(limiter.PublicIP(), middleware.BackendModeUserGuard(settings), channelMonitorModeV3Guard(settings))
	if bridge := firstExtBridge(bridges); bridge != nil && bridge.ModuleState(service.ExtMonitorV3Module) == "ext" {
		forward := bridge.Middleware(service.ExtMonitorV3Module, false)
		monitor.GET("/status", forward)
		monitor.GET("/incidents", forward)
		return
	}
	monitor.GET("/status", h.ChannelMonitorV3.PublicStatus)
	monitor.GET("/incidents", h.ChannelMonitorV3.PublicIncidents)
}

func registerChannelMonitorV3UserRoutes(auth *gin.RouterGroup, h *handler.Handlers, settings *service.SettingService, limiter *middleware.PanelRateLimiter, bridges ...*middleware.ExtBridgeProxy) {
	monitor := auth.Group("/channel-monitor-v3")
	monitor.Use(limiter.Heavy(), channelMonitorModeV3Guard(settings))
	if bridge := firstExtBridge(bridges); bridge != nil && bridge.ModuleState(service.ExtMonitorV3Module) == "ext" {
		forward := bridge.Middleware(service.ExtMonitorV3Module, true)
		monitor.GET("/status", forward)
		monitor.GET("/incidents", forward)
		return
	}
	monitor.GET("/status", h.ChannelMonitorV3.Status)
	monitor.GET("/incidents", h.ChannelMonitorV3.Incidents)
}

func registerChannelMonitorV3AdminRoutes(admin *gin.RouterGroup, h *handler.Handlers, bridges ...*middleware.ExtBridgeProxy) {
	monitor := admin.Group("/channel-monitor-v3")
	read := func(local gin.HandlerFunc) []gin.HandlerFunc { return []gin.HandlerFunc{local} }
	write, mode := read, read(h.ChannelMonitorV3.SetMode)
	if bridge := firstExtBridge(bridges); bridge != nil {
		switch bridge.ModuleState(service.ExtMonitorV3Module) {
		case "ext":
			read = func(gin.HandlerFunc) []gin.HandlerFunc {
				return []gin.HandlerFunc{middleware.RequireFullExtAdminJWT, bridge.Middleware(service.ExtMonitorV3Module, true)}
			}
			write = read
		case "frozen":
			write = func(gin.HandlerFunc) []gin.HandlerFunc {
				return []gin.HandlerFunc{bridge.Middleware(service.ExtMonitorV3Module, true)}
			}
			mode = write(nil)
		}
	}
	monitor.PUT("/mode", mode...)
	monitor.GET("/settings", read(h.ChannelMonitorV3.GetSettings)...)
	monitor.PUT("/config", write(h.ChannelMonitorV3.UpdateConfig)...)
	monitor.POST("/categories", write(h.ChannelMonitorV3.CreateCategory)...)
	monitor.PUT("/categories/:id", write(h.ChannelMonitorV3.UpdateCategory)...)
	monitor.DELETE("/categories/:id", write(h.ChannelMonitorV3.DeleteCategory)...)
	monitor.POST("/components", write(h.ChannelMonitorV3.CreateComponent)...)
	monitor.PUT("/components/:id", write(h.ChannelMonitorV3.UpdateComponent)...)
	monitor.DELETE("/components/:id", write(h.ChannelMonitorV3.DeleteComponent)...)
	monitor.POST("/reorder", write(h.ChannelMonitorV3.Reorder)...)
	monitor.GET("/status", read(h.ChannelMonitorV3.Status)...)
	monitor.GET("/incidents", read(h.ChannelMonitorV3.Incidents)...)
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
