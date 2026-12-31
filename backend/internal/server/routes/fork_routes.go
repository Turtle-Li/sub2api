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
	HMAC            *middleware.InternalHMAC
	Auth            *handler.InternalAuthHandler
	ExtBridge       *middleware.ExtBridgeProxy
	ModelPlazaMedia *handler.ModelPlazaMediaHandler
	ModelCatalog    *handler.ForkModelCatalogHandler
	MediaPublish    *handler.MediaPublishHandler
}

type RootScope struct {
	Engine           *gin.Engine
	V1               *gin.RouterGroup
	Handlers         *handler.Handlers
	JWTAuth          middleware.JWTAuthMiddleware
	OptionalJWTAuth  middleware.OptionalJWTAuthMiddleware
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
	ExtBridge        *middleware.ExtBridgeProxy
}

type UserScope struct {
	StepUp              middleware.StepUpAuthMiddleware
	Authenticated       *gin.RouterGroup
	Handlers            *handler.Handlers
	SettingService      *service.SettingService
	PanelRateLimiter    *middleware.PanelRateLimiter
	APIKeyService       *service.APIKeyService
	SubscriptionService *service.SubscriptionService
	Cfg                 *config.Config
	ExtBridge           *middleware.ExtBridgeProxy
}

type AdminScope struct {
	Admin      *gin.RouterGroup
	Handlers   *handler.Handlers
	StepUpAuth middleware.StepUpAuthMiddleware
	ExtBridge  *middleware.ExtBridgeProxy
}

func (d *ForkInternalServerDeps) Bridge() *middleware.ExtBridgeProxy {
	if d == nil {
		return nil
	}
	return d.ExtBridge
}

var forkRootRoutes = httproutes.Registry[RootScope]{
	{Name: "ext_echo", Register: registerExtEchoRoutes},
	{Name: "internal_rewards", Register: registerInternalRewardsRoutes},
	{Name: "internal_monitor_v3", Register: registerInternalMonitorV3Routes},
	{Name: "internal_shop", Register: registerInternalShopRoutes},
	{Name: "shop", Register: func(s RootScope) {
		RegisterShopRoutes(s.V1, s.Handlers.Shop, s.JWTAuth, s.AdminAuth, s.AuditLog, s.SettingService, s.PanelRateLimiter, s.InternalDeps.Bridge())
	}},
	{Name: "gallery_public", Register: registerGalleryPublicRoutes},
	{Name: "model_plaza_media", Register: registerModelPlazaMediaRoutes},
	{Name: "fork_model_catalog", Register: registerForkModelCatalogRoutes},
	{Name: "media_publish_admin", Register: registerMediaPublishAdminRoutes},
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

func registerExtEchoRoutes(s RootScope) {
	if s.Cfg == nil || !s.Cfg.ExtBridge.Enabled || s.Cfg.ExtBridge.ModuleState("echo") == "core" {
		return
	}
	unavailable := func(c *gin.Context) {
		middleware.AbortWithError(c, 503, "EXT_BRIDGE_UNAVAILABLE", "Extension service unavailable")
	}
	frozen := func(c *gin.Context) {
		middleware.AbortWithError(c, 503, "MAINTENANCE_WINDOW", "Extension echo is frozen")
	}
	public, user := unavailable, unavailable
	switch {
	case s.Cfg.ExtBridge.ModuleState("echo") == "frozen":
		public, user = frozen, frozen
	case s.InternalDeps != nil && s.InternalDeps.ExtBridge != nil:
		public = s.InternalDeps.ExtBridge.Middleware("echo", false)
		user = s.InternalDeps.ExtBridge.Middleware("echo", true)
	}
	s.V1.GET("/ext-echo/public", s.PanelRateLimiter.PublicIP(), public)
	if s.Cfg.ExtBridge.ModuleState("echo") == "frozen" {
		s.V1.POST("/ext-echo/user", user)
		s.V1.POST("/ext-echo/admin", user)
		return
	}
	if s.JWTAuth == nil || s.AdminAuth == nil {
		s.V1.POST("/ext-echo/user", unavailable)
		s.V1.POST("/ext-echo/admin", unavailable)
		return
	}
	// AdminAuth accepts API keys elsewhere; this route must preserve its JWT identity.
	jwtOnly := func(c *gin.Context) {
		if c.GetHeader("X-API-Key") != "" || c.GetHeader("Sec-WebSocket-Protocol") != "" {
			middleware.AbortWithError(c, 403, "FORBIDDEN", "This route requires JWT authentication only")
			return
		}
		c.Next()
	}
	guard := middleware.BackendModeUserGuard(s.SettingService)
	s.V1.POST("/ext-echo/user", gin.HandlerFunc(s.JWTAuth), guard, s.PanelRateLimiter.Global(), user)
	s.V1.POST("/ext-echo/admin", gin.HandlerFunc(s.JWTAuth), jwtOnly, gin.HandlerFunc(s.AdminAuth), guard, s.PanelRateLimiter.Global(), user)
}

var forkPublicV1Routes = httproutes.Registry[PublicV1Scope]{
	{Name: "library_preview_public", Register: func(s PublicV1Scope) {
		if s.Handlers == nil || s.Handlers.Library == nil {
			return
		}
		library := s.V1.Group("/library")
		if s.PanelRateLimiter != nil {
			library.Use(s.PanelRateLimiter.PublicIP())
			s.Handlers.Library.WarmupPreview()
		}
		guard := middleware.BackendModeUserGuard(s.SettingService)
		library.GET("/preview", guard, s.Handlers.Library.PublicPreview)
		library.GET("/showcase-thumb/:token", guard, s.Handlers.Library.ShowcaseThumb)
	}},
	{Name: "library_community_public", Register: func(s PublicV1Scope) {
		if s.Handlers == nil || s.Handlers.LibraryCommunity == nil {
			return
		}
		h := s.Handlers.LibraryCommunity
		group := s.V1.Group("/library")
		if s.PanelRateLimiter != nil {
			group.Use(s.PanelRateLimiter.PublicIP())
		}
		group.Use(middleware.BackendModeUserGuard(s.SettingService))
		group.GET("/collections/share/:code", h.Share)
		group.GET("/community-skills/preview/:token", h.Preview)
		group.GET("/community-skills/preview/:token/files/:fileId", h.PreviewFile)
	}},
	{Name: "channel_monitor_v3_public", Register: func(s PublicV1Scope) {
		registerChannelMonitorV3PublicRoutes(s.V1, s.Handlers, s.SettingService, s.PanelRateLimiter, s.ExtBridge)
	}},
	{Name: "support_kb_gaps_public", Register: func(s PublicV1Scope) {
		if s.Handlers != nil {
			registerSupportKBGapPublicRoutes(s.V1, s.Handlers.TeamWorkspace, s.PanelRateLimiter)
		}
	}},
}

var forkUserRoutes = httproutes.Registry[UserScope]{
	{Name: "video_breakdown", Register: registerVideoBreakdownRoutes},
	{Name: "team_user", Register: func(s UserScope) {
		registerTeamUserRoutes(s.Authenticated, s.Handlers.TeamWorkspace, s.Handlers.OpenAIGateway, s.Handlers.AudioStudio, s.Handlers.BatchImage, s.StepUp)
	}},
	{Name: "rewards_user", Register: func(s UserScope) { registerRewardsUserRoutes(s.Authenticated, s.Handlers.Rewards, s.ExtBridge) }},
	{Name: "image_studio", Register: func(s UserScope) {
		registerImageStudioRoutes(s.Authenticated, s.Handlers, s.APIKeyService, s.SubscriptionService, s.Cfg, s.SettingService)
	}},
	{Name: "video_studio", Register: func(s UserScope) {
		registerVideoStudioRoutes(s.Authenticated, s.Handlers, s.APIKeyService, s.SubscriptionService, s.Cfg, s.SettingService)
	}},
	{Name: "studio_agent_user", Register: registerForkStudioAgentRoutes},
	{Name: "creative_canvas", Register: func(s UserScope) {
		if s.Handlers.CreativeCanvas != nil {
			if s.SettingService != nil {
				s.Handlers.CreativeCanvas.SetDirectorWalletSettings(s.SettingService)
			}
			registerCreativeCanvasRoutes(s.Authenticated, s.Handlers.CreativeCanvas)
		}
		if s.Handlers.CanvasExport != nil {
			registerCanvasExportRoutes(s.Authenticated, s.Handlers.CanvasExport)
		}
	}},
	{Name: "channel_monitor_v3_user", Register: func(s UserScope) {
		registerChannelMonitorV3UserRoutes(s.Authenticated, s.Handlers, s.SettingService, s.PanelRateLimiter, s.ExtBridge)
	}},
}

var forkAdminRoutes = httproutes.Registry[AdminScope]{
	{Name: "rewards_admin", Register: func(s AdminScope) { registerRewardsAdminRoutes(s.Admin, s.Handlers.Rewards, s.ExtBridge) }},
	{Name: "team_admin", Register: func(s AdminScope) { registerTeamAdminRoutes(s.Admin, s.Handlers.TeamWorkspace, s.StepUpAuth) }},
	{Name: "channel_monitor_v3_admin", Register: func(s AdminScope) { registerChannelMonitorV3AdminRoutes(s.Admin, s.Handlers, s.ExtBridge) }},
	{Name: "support_kb_gaps_admin", Register: func(s AdminScope) {
		if s.Handlers != nil {
			registerSupportKBGapAdminRoutes(s.Admin, s.Handlers.TeamWorkspace)
		}
	}},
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
		s.Handlers.APIKey.SetStudioAgentGuideSettings(s.SettingService)
	}
	a := s.Authenticated.Group("/studio-agent/:kind", middleware.RequestBodyLimit(4096))
	a.GET("/settings", s.Handlers.APIKey.StudioAgentManage)
	a.POST("/plain-key", s.Handlers.APIKey.StudioAgentEnsurePlainKey)
	a.POST("/keys", s.Handlers.APIKey.StudioAgentManage)
	a.DELETE("/keys/:id", s.Handlers.APIKey.StudioAgentManage)
}

func registerGalleryPublicRoutes(s RootScope) {
	if s.Handlers == nil || s.Handlers.Gallery == nil {
		return
	}
	h := s.Handlers.Gallery
	g := s.V1.Group("/gallery")
	if s.PanelRateLimiter != nil {
		g.Use(s.PanelRateLimiter.PublicIP())
	}
	if s.OptionalJWTAuth != nil {
		g.Use(gin.HandlerFunc(s.OptionalJWTAuth))
	}
	g.GET("/items", h.List)
	g.GET("/items/:public_id", h.Detail)
	g.GET("/items/:public_id/download", h.Download)
	g.GET("/media/:public_id/:file", h.Media)
	g.POST("/items/:public_id/view", h.View)
	g.POST("/items/:public_id/remix", h.Remix)
}

func registerModelPlazaMediaRoutes(s RootScope) {
	if s.V1 == nil || s.InternalDeps == nil || s.InternalDeps.ModelPlazaMedia == nil {
		return
	}
	media := s.V1.Group("/model-plaza")
	if s.PanelRateLimiter != nil {
		media.Use(s.PanelRateLimiter.PublicIP())
	}
	if s.OptionalJWTAuth != nil {
		media.Use(gin.HandlerFunc(s.OptionalJWTAuth))
	}
	media.Use(middleware.BackendModeUserGuard(s.SettingService))
	media.GET("/media", s.InternalDeps.ModelPlazaMedia.Get)
}

func registerForkModelCatalogRoutes(s RootScope) {
	if s.V1 == nil || s.InternalDeps == nil || s.InternalDeps.ModelCatalog == nil {
		return
	}
	catalog := s.V1.Group("/catalog")
	if s.PanelRateLimiter != nil {
		catalog.Use(s.PanelRateLimiter.PublicIP())
	}
	if s.OptionalJWTAuth != nil {
		catalog.Use(gin.HandlerFunc(s.OptionalJWTAuth))
	}
	catalog.Use(middleware.BackendModeUserGuard(s.SettingService))
	catalog.GET("", s.InternalDeps.ModelCatalog.Get)
}

func registerMediaPublishAdminRoutes(s RootScope) {
	if s.V1 == nil || s.AdminAuth == nil || s.InternalDeps == nil || s.InternalDeps.MediaPublish == nil {
		return
	}
	dispatch := s.V1.Group("/admin/dispatch", gin.HandlerFunc(s.AdminAuth))
	if s.PanelRateLimiter != nil {
		dispatch.Use(s.PanelRateLimiter.Global())
	}
	dispatch.Use(middleware.AdminComplianceGuard(s.SettingService), middleware.DispatchAuth(s.InternalDeps.MediaPublish.Dispatch))
	dispatch.GET("/publications/:idempotency_key", s.InternalDeps.MediaPublish.HandleDispatch)
	for _, path := range []string{"identity", "capabilities", "catalog", "upstream-models"} {
		dispatch.GET("/"+path, s.InternalDeps.MediaPublish.HandleDispatch)
	}
	for _, path := range []string{"lease", "plan", "apply", "rollback", "probes"} {
		dispatch.POST("/"+path, s.InternalDeps.MediaPublish.HandleDispatch)
	}
	mediaAdmin := s.V1.Group("/admin/media-studio")
	mediaAdmin.Use(gin.HandlerFunc(s.AdminAuth))
	if s.PanelRateLimiter != nil {
		mediaAdmin.Use(s.PanelRateLimiter.Global())
	}
	if s.AuditLog != nil {
		mediaAdmin.Use(gin.HandlerFunc(s.AuditLog))
	}
	mediaAdmin.Use(middleware.AdminComplianceGuard(s.SettingService))
	if s.Handlers != nil && s.Handlers.Admin != nil && s.Handlers.Admin.Account != nil {
		mediaAdmin.Use(s.Handlers.Admin.Account.ScopedAdminKeyAccounts)
	}
	mediaAdmin.GET("/readiness", s.InternalDeps.MediaPublish.Readiness)
	mediaAdmin.POST("/publish/plan", s.InternalDeps.MediaPublish.Plan)
	mediaAdmin.POST("/publish/apply", s.InternalDeps.MediaPublish.Apply)
}
