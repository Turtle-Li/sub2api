package routes

import (
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/forkext/httproutes"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type ForkInternalServerDeps struct {
	HMAC *middleware.InternalHMAC
	Auth *handler.InternalAuthHandler
}

type RootScope struct {
	Engine           *gin.Engine
	V1               *gin.RouterGroup
	Handlers         *handler.Handlers
	JWTAuth          middleware.JWTAuthMiddleware
	AdminAuth        middleware.AdminAuthMiddleware
	AuditLog         middleware.AuditLogMiddleware
	SettingService   *service.SettingService
	PanelRateLimiter *middleware.PanelRateLimiter
	Cfg              *config.Config
	InternalDeps     *ForkInternalServerDeps
}

type PublicV1Scope struct {
	V1               *gin.RouterGroup
	Handlers         *handler.Handlers
	SettingService   *service.SettingService
	PanelRateLimiter *middleware.PanelRateLimiter
}

type UserScope struct {
	Authenticated       *gin.RouterGroup
	Handlers            *handler.Handlers
	SettingService      *service.SettingService
	PanelRateLimiter    *middleware.PanelRateLimiter
	APIKeyService       *service.APIKeyService
	SubscriptionService *service.SubscriptionService
	Cfg                 *config.Config
}

type AdminScope struct {
	Admin    *gin.RouterGroup
	Handlers *handler.Handlers
}

var forkRootRoutes = httproutes.Registry[RootScope]{
	{Name: "shop", Register: func(s RootScope) {
		RegisterShopRoutes(s.V1, s.Handlers.Shop, s.JWTAuth, s.AdminAuth, s.AuditLog, s.SettingService, s.PanelRateLimiter)
	}},
	{Name: "internal_v1", Register: func(s RootScope) {
		if s.Cfg == nil || !s.Cfg.InternalAPI.Enabled || s.InternalDeps == nil {
			return
		}
		deps := s.InternalDeps
		if deps.Auth == nil || deps.HMAC == nil {
			s.Engine.POST("/internal/v1/auth/introspect", func(c *gin.Context) {
				middleware.AbortWithError(c, http.StatusServiceUnavailable, "INTERNAL_AUTH_UNAVAILABLE", "Internal authentication unavailable")
			})
			return
		}
		s.Engine.POST("/internal/v1/auth/introspect", deps.HMAC.InternalHMACAuth("auth:introspect"), deps.Auth.Introspect)
	}},
}

var forkPublicV1Routes = httproutes.Registry[PublicV1Scope]{
	{Name: "channel_monitor_v3_public", Register: func(s PublicV1Scope) {
		registerChannelMonitorV3PublicRoutes(s.V1, s.Handlers, s.SettingService, s.PanelRateLimiter)
	}},
}

var forkUserRoutes = httproutes.Registry[UserScope]{
	{Name: "rewards_user", Register: func(s UserScope) { registerRewardsUserRoutes(s.Authenticated, s.Handlers.Rewards) }},
	{Name: "image_studio", Register: func(s UserScope) {
		registerImageStudioRoutes(s.Authenticated, s.Handlers, s.APIKeyService, s.SubscriptionService, s.Cfg, s.SettingService)
	}},
	{Name: "video_studio", Register: func(s UserScope) {
		registerVideoStudioRoutes(s.Authenticated, s.Handlers, s.APIKeyService, s.SubscriptionService, s.Cfg, s.SettingService)
	}},
	{Name: "studio_agent_user", Register: registerForkStudioAgentRoutes},
	{Name: "creative_canvas", Register: func(s UserScope) {
		if s.Handlers.CreativeCanvas != nil {
			registerCreativeCanvasRoutes(s.Authenticated, s.Handlers.CreativeCanvas)
		}
	}},
	{Name: "channel_monitor_v3_user", Register: func(s UserScope) {
		registerChannelMonitorV3UserRoutes(s.Authenticated, s.Handlers, s.SettingService, s.PanelRateLimiter)
	}},
}

var forkAdminRoutes = httproutes.Registry[AdminScope]{
	{Name: "rewards_admin", Register: func(s AdminScope) { registerRewardsAdminRoutes(s.Admin, s.Handlers.Rewards) }},
	{Name: "channel_monitor_v3_admin", Register: func(s AdminScope) { registerChannelMonitorV3AdminRoutes(s.Admin, s.Handlers) }},
}

func RegisterForkRootRoutes(s RootScope)         { forkRootRoutes.Apply(s) }
func registerForkPublicV1Routes(s PublicV1Scope) { forkPublicV1Routes.Apply(s) }
func registerForkUserRoutes(s UserScope)         { forkUserRoutes.Apply(s) }
func registerForkAdminRoutes(s AdminScope)       { forkAdminRoutes.Apply(s) }

func registerForkStudioAgentRoutes(s UserScope) {
	if s.Handlers.APIKey == nil {
		return
	}
	if s.SettingService != nil {
		s.Handlers.APIKey.SetImageStudioWalletSettings(s.SettingService)
	}
	a := s.Authenticated.Group("/studio-agent/:kind", middleware.RequestBodyLimit(4096))
	a.GET("/settings", s.Handlers.APIKey.StudioAgentManage)
	a.POST("/keys", s.Handlers.APIKey.StudioAgentManage)
	a.DELETE("/keys/:id", s.Handlers.APIKey.StudioAgentManage)
}
