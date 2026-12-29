package routes

import (
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
)

// RegisterUserRoutes 注册用户相关路由（需要认证）
func RegisterUserRoutes(
	v1 *gin.RouterGroup,
	h *handler.Handlers,
	jwtAuth middleware.JWTAuthMiddleware,
	auditLog middleware.AuditLogMiddleware,
	settingService *service.SettingService,
	panelRateLimiter *middleware.PanelRateLimiter,
	apiKeyService *service.APIKeyService,
	subscriptionService *service.SubscriptionService,
	cfg *config.Config,
	bridges ...*middleware.ExtBridgeProxy,
) {
	RegisterUserRoutesWithTeamStepUp(v1, h, jwtAuth, auditLog, settingService, panelRateLimiter, apiKeyService, subscriptionService, cfg, nil, bridges...)
}

func RegisterUserRoutesWithTeamStepUp(v1 *gin.RouterGroup, h *handler.Handlers, jwtAuth middleware.JWTAuthMiddleware,
	auditLog middleware.AuditLogMiddleware, settingService *service.SettingService, panelRateLimiter *middleware.PanelRateLimiter,
	apiKeyService *service.APIKeyService, subscriptionService *service.SubscriptionService, cfg *config.Config,
	stepUp middleware.StepUpAuthMiddleware, bridges ...*middleware.ExtBridgeProxy) {
	authenticated := registerUserAuthenticatedRoutes(v1, h, jwtAuth, auditLog, settingService, panelRateLimiter)
	// Browser-only: never mount paid enrollment on the private MCP dispatcher.
	if h.CLIOAuth != nil && h.OpenAIGateway != nil {
		limit := service.PlaygroundBodyBudgetBytes
		if cfg != nil && cfg.Gateway.RequestBodyMemoryBudgetBytes > 0 {
			limit = cfg.Gateway.RequestBodyMemoryBudgetBytes
		}
		voices := authenticated.Group("/user/custom-voices", middleware.RequestBodyLimit(16<<20, httputil.NewBodyMemoryBudget(limit)))
		voices.POST("/enroll/quote", h.CLIOAuth.WebEnroll(h.OpenAIGateway, true))
		voices.POST("", handler.CLIMediaActivityMiddleware(), h.CLIOAuth.WebEnroll(h.OpenAIGateway, false))
	}
	if h.Gallery != nil {
		g := authenticated.Group("/gallery", middleware.RequestBodyLimit(16<<10))
		g.GET("/me/status", h.Gallery.Status)
		g.GET("/me/items", h.Gallery.Mine)
		g.POST("/publish", h.Gallery.Publish)
		g.DELETE("/items/:public_id", h.Gallery.Withdraw)
		g.POST("/items/:public_id/like", h.Gallery.Like)
		g.POST("/items/:public_id/report", h.Gallery.Report)
	}
	if h.Library != nil {
		library := authenticated.Group("/library")
		library.GET("/meta", h.Library.MetaWithDirector(h.OpenAIGateway, settingService))
		library.GET("/items", h.Library.ListItems)
		library.GET("/items/batch", h.Library.BatchGetItems)
		library.GET("/excluded", h.Library.ListExcludedSkills)
		library.GET("/items/:id", h.Library.GetItem)
		library.POST("/recommend", middleware.RequestBodyLimit(8192), h.Library.RecommendWithDirector(h.OpenAIGateway, settingService))
		if h.Library.LocalMode() {
			library.GET("/media/*filepath", h.Library.Media)
		}
	}
	RegisterLibraryCommunityUserRoutes(authenticated, h.LibraryCommunity)
	if h.MediaTools != nil {
		var limit int64
		if cfg != nil {
			limit = cfg.Gateway.RequestBodyMemoryBudgetBytes
		}
		tools := authenticated.Group("/media-tools", middleware.RequestBodyLimit(h.MediaTools.BodyLimit(), httputil.NewBodyMemoryBudget(limit)))
		tools.GET("/quota", h.MediaTools.Quota)
		tools.POST("/remove-bg", h.MediaTools.RemoveBG)
		tools.POST("/upscale", h.MediaTools.Upscale)
		tools.POST("/inpaint", h.MediaTools.Inpaint)
		tools.POST("/face-restore", h.MediaTools.FaceRestore)
		tools.POST("/transcribe", h.MediaTools.Transcribe)
	}
	registerForkUserRoutes(UserScope{Authenticated: authenticated, StepUp: stepUp, Handlers: h, SettingService: settingService,
		PanelRateLimiter: panelRateLimiter, APIKeyService: apiKeyService, SubscriptionService: subscriptionService, Cfg: cfg, ExtBridge: firstExtBridge(bridges)})
}

func registerUserAuthenticatedRoutes(
	v1 *gin.RouterGroup, h *handler.Handlers, jwtAuth middleware.JWTAuthMiddleware, auditLog middleware.AuditLogMiddleware, settingService *service.SettingService, panelRateLimiter *middleware.PanelRateLimiter,
) *gin.RouterGroup {
	return registerUserPrincipalRoutes(v1, h, jwtAuth, auditLog, settingService, panelRateLimiter, true)
}

func registerUserPrincipalRoutes(
	v1 *gin.RouterGroup,
	h *handler.Handlers,
	jwtAuth middleware.JWTAuthMiddleware,
	auditLog middleware.AuditLogMiddleware,
	settingService *service.SettingService,
	panelRateLimiter *middleware.PanelRateLimiter,
	browserConsent bool,
) *gin.RouterGroup {
	authenticated := v1.Group("")
	authenticated.Use(gin.HandlerFunc(jwtAuth))
	authenticated.Use(middleware.BackendModeUserGuard(settingService))
	// 面板全局按用户限流：防止单个账号高频刷接口打爆数据库
	authenticated.Use(panelRateLimiter.Global())
	// 用户管理面变更类操作入审计（含 TOTP 启用/禁用、step-up 验证、密码修改等安全事件）
	authenticated.Use(gin.HandlerFunc(auditLog))
	{
		// 用户接口
		user := authenticated.Group("/user")
		// The private MCP dispatcher also builds this router. Never let a machine
		// credential delegate itself or manage another authorization domain.
		if browserConsent && h.CLIOAuth != nil {
			cli := user.Group("/cli")
			cli.GET("/authorize", h.CLIOAuth.Preview)
			cli.POST("/authorize", h.CLIOAuth.Decide)
			cli.POST("/device/preview", panelRateLimiter.CLIDevicePreview(), h.CLIOAuth.PreviewDevice)
			cli.POST("/device/decide", panelRateLimiter.CLIDeviceDecide(), h.CLIOAuth.DecideDevice)
			cli.GET("/grants", h.CLIOAuth.ListGrants)
			cli.DELETE("/grants/:id", h.CLIOAuth.RevokeGrant)
		}
		{
			user.GET("/profile", h.User.GetProfile)
			user.GET("/membership", h.Membership.Mine)
			user.GET("/media-cloud", h.Membership.MediaCloudUsage)
			if h.MCPOAuth != nil {
				user.GET("/mcp/config", h.MCPOAuth.ConnectionConfig)
				user.GET("/mcp/grants", h.MCPOAuth.ListGrants)
				user.DELETE("/mcp/grants/:id", h.MCPOAuth.RevokeGrant)
				user.GET("/mcp/authorize", h.MCPOAuth.Preview)
				user.POST("/mcp/authorize", h.MCPOAuth.Decide)
			}
			user.PUT("/password", h.User.ChangePassword)
			user.PUT("", h.User.UpdateProfile)
			user.GET("/aff", h.User.GetAffiliate)
			user.POST("/aff/transfer", h.User.TransferAffiliateQuota)
			user.POST("/account-bindings/email/send-code", h.User.SendEmailBindingCode)
			user.POST("/account-bindings/email", h.User.BindEmailIdentity)
			user.DELETE("/account-bindings/:provider", h.User.UnbindIdentity)
			user.POST("/auth-identities/bind/start", h.User.StartIdentityBinding)
			user.GET("/api-keys/:id/usage/daily", panelRateLimiter.Heavy(), h.Usage.GetMyAPIKeyDailyUsage)
			user.GET("/platform-quotas", h.User.GetMyPlatformQuotas)
			if h.OpenAIGateway != nil {
				customVoices := user.Group("/custom-voices")
				{
					if h.CLIOAuth != nil {
						customVoices.GET("/summary", h.CLIOAuth.UserCustomVoiceSummary)
					}
					customVoices.GET("", h.OpenAIGateway.UserListCustomVoices)
					customVoices.GET("/:voice_id", h.OpenAIGateway.UserGetCustomVoice)
					customVoices.PATCH("/:voice_id", h.OpenAIGateway.UserUpdateCustomVoice)
					customVoices.DELETE("/:voice_id", h.OpenAIGateway.UserDeleteCustomVoice)
				}
			}

			// 通知邮箱管理
			notifyEmail := user.Group("/notify-email")
			{
				notifyEmail.POST("/send-code", h.User.SendNotifyEmailCode)
				notifyEmail.POST("/verify", h.User.VerifyNotifyEmail)
				notifyEmail.PUT("/toggle", h.User.ToggleNotifyEmail)
				notifyEmail.DELETE("", h.User.RemoveNotifyEmail)
			}

			// TOTP 双因素认证
			totp := user.Group("/totp")
			{
				totp.GET("/status", h.Totp.GetStatus)
				totp.GET("/verification-method", h.Totp.GetVerificationMethod)
				totp.POST("/send-code", h.Totp.SendVerifyCode)
				totp.POST("/setup", h.Totp.InitiateSetup)
				totp.POST("/enable", h.Totp.Enable)
				totp.POST("/disable", h.Totp.Disable)
				// 敏感操作二次验证：授予当前会话一段时间的 step-up 权限
				totp.POST("/step-up", h.Totp.StepUp)
			}

			passkeys := user.Group("/passkeys")
			{
				passkeys.GET("", h.Passkey.List)
				passkeys.POST("/register/begin", h.Passkey.BeginRegistration)
				passkeys.POST("/register/finish", h.Passkey.FinishRegistration)
				passkeys.PATCH("/:id", h.Passkey.Rename)
				passkeys.DELETE("/:id", h.Passkey.Delete)
			}
		}

		// API Key管理
		keys := authenticated.Group("/keys")
		{
			keys.GET("", h.APIKey.List)
			keys.GET("/:id", h.APIKey.GetByID)
			keys.POST("", h.APIKey.Create)
			keys.PUT("/:id", h.APIKey.Update)
			keys.DELETE("/:id", h.APIKey.Delete)
		}

		// 用户可用分组（非管理员接口）
		groups := authenticated.Group("/groups")
		{
			groups.GET("/available", h.APIKey.GetAvailableGroups)
			groups.GET("/rates", h.APIKey.GetUserGroupRates)
		}

		// 用户可用渠道（非管理员接口）
		channels := authenticated.Group("/channels")
		{
			channels.GET("/available", h.AvailableChannel.List)
		}

		// 使用记录（聚合统计属重查询，叠加更严格的按用户限流）
		usage := authenticated.Group("/usage")
		usage.Use(panelRateLimiter.Heavy())
		{
			usage.GET("", h.Usage.List)
			usage.GET("/errors", h.Usage.ListErrors)
			usage.GET("/errors/:id", h.Usage.GetErrorDetail)
			usage.GET("/:id", h.Usage.GetByID)
			usage.GET("/stats", h.Usage.Stats)
			if h.MediaActivity != nil {
				usage.GET("/media-activity", h.MediaActivity.UserList)
				usage.GET("/media-activity/stats", h.MediaActivity.UserStats)
			}
			// User dashboard endpoints
			usage.GET("/dashboard/stats", h.Usage.DashboardStats)
			usage.GET("/dashboard/trend", h.Usage.DashboardTrend)
			usage.GET("/dashboard/models", h.Usage.DashboardModels)
			usage.GET("/dashboard/snapshot-v2", h.Usage.DashboardSnapshotV2)
			usage.POST("/dashboard/api-keys-usage", h.Usage.DashboardAPIKeysUsage)
		}

		// 公告（用户可见）
		announcements := authenticated.Group("/announcements")
		{
			announcements.GET("", h.Announcement.List)
			announcements.POST("/:id/read", h.Announcement.MarkRead)
		}

		// 卡密兑换
		redeem := authenticated.Group("/redeem")
		{
			redeem.POST("", h.Redeem.Redeem)
			redeem.GET("/history", h.Redeem.GetHistory)
		}

		// 用户订阅
		subscriptions := authenticated.Group("/subscriptions")
		{
			subscriptions.GET("", h.Subscription.List)
			subscriptions.GET("/active", h.Subscription.GetActive)
			subscriptions.GET("/progress", h.Subscription.GetProgress)
			subscriptions.GET("/summary", h.Subscription.GetSummary)
			subscriptions.GET("/:id/reset-card-quote", h.Subscription.GetResetCardQuote)
			subscriptions.POST("/:id/purchase-reset-card", h.Subscription.PurchaseResetCard)
			subscriptions.POST("/:id/use-reset-card", h.Subscription.UseResetCard)
		}

		// 渠道监控（用户只读）
		monitors := authenticated.Group("/channel-monitors")
		{
			monitors.GET("", h.ChannelMonitor.List)
			monitors.GET("/:id/status", h.ChannelMonitor.GetStatus)
		}

		// V2 passive views require feature on + mode=v2.
		monitorV2 := authenticated.Group("/channel-monitor-v2")
		monitorV2.Use(panelRateLimiter.Heavy())
		monitorV2.Use(channelMonitorModeV2Guard(settingService))
		{
			monitorV2.GET("/dimensions", h.ChannelMonitorV2.Dimensions)
			monitorV2.GET("/snapshot", h.ChannelMonitorV2.Snapshot)
			monitorV2.GET("/models", h.ChannelMonitorV2.Models)
			monitorV2.GET("/matrix", h.ChannelMonitorV2.Matrix)
			monitorV2.GET("/errors", h.ChannelMonitorV2.Errors)
			monitorV2.GET("/users", h.ChannelMonitorV2.Users)
		}
	}
	return authenticated
}
