package routes

import (
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

func registerCreativeCanvasRoutes(auth *gin.RouterGroup, h *handler.CreativeCanvasHandler) {
	g := auth.Group("/creative-canvases")
	g.GET("", h.List)
	g.POST("", h.Create)
	g.GET("/director/capabilities", h.DirectorCapabilities)
	g.GET("/:id", h.Get)
	g.POST("/:id/duplicate", h.Duplicate)
	g.POST("/:id/storyboard", h.ApplyStoryboard)
	g.POST("/:id/director/patch", h.ApplyDirectorPatch)
	g.PUT("/:id", h.Put)
	g.DELETE("/:id", h.Delete)
	g.POST("/:id/nodes/:node/attempts", h.Bind)
}

// RegisterDirectorWalletRoutes mounts the keyless internal-wallet AI Director
// endpoints for Web Creative Canvas without requiring PlaygroundEnabled.
func RegisterDirectorWalletRoutes(
	v1 *gin.RouterGroup,
	h *handler.Handlers,
	jwtAuth middleware.JWTAuthMiddleware,
	rateLimiter *middleware.PanelRateLimiter,
	ops *service.OpsService,
	settings *service.SettingService,
	cfg *config.Config,
	redisClient *redis.Client,
) {
	if h == nil || h.OpenAIGateway == nil {
		return
	}
	if h.CreativeCanvas != nil && settings != nil {
		h.CreativeCanvas.SetDirectorWalletSettings(settings)
	}
	director := v1.Group("/creative-canvases/director", gin.HandlerFunc(jwtAuth), middleware.BackendModeUserGuard(settings))
	if rateLimiter != nil {
		director.GET("/catalog", rateLimiter.Global(), h.OpenAIGateway.WebDirectorCatalog(settings))
		if h.Usage != nil {
			director.GET("/usage/:client_request_id", rateLimiter.Global(), h.Usage.PlaygroundUsage(cfg))
		}
	} else {
		director.GET("/catalog", h.OpenAIGateway.WebDirectorCatalog(settings))
		if h.Usage != nil {
			director.GET("/usage/:client_request_id", h.Usage.PlaygroundUsage(cfg))
		}
	}

	budgetBytes := service.PlaygroundBodyBudgetBytes
	threshold, maxActive, maxWaiters, wait := service.PlaygroundBodyBytes(cfg)/2, 8, 2, time.Second
	if cfg != nil {
		g := cfg.Gateway
		if g.RequestBodyMemoryBudgetBytes > 0 {
			budgetBytes = min(budgetBytes, g.RequestBodyMemoryBudgetBytes)
		}
		if g.LargeRequestBodyThresholdBytes > 0 {
			threshold = min(threshold, g.LargeRequestBodyThresholdBytes)
			maxActive, maxWaiters, wait = g.LargeRequestBodyMaxInFlight, g.LargeRequestBodyMaxWaiters, time.Duration(g.LargeRequestBodyWaitMs)*time.Millisecond
		}
	}
	gate := httputil.NewLargeRequestBodyGate(max(threshold, 1), max(maxActive, 1), maxWaiters, wait)
	budget := httputil.NewBodyMemoryBudget(budgetBytes)
	prompt := v1.Group("/studio-prompt", gin.HandlerFunc(jwtAuth), middleware.BackendModeUserGuard(settings))
	if rateLimiter != nil {
		prompt.Use(rateLimiter.Global())
	}
	prompt.GET("/capabilities", h.OpenAIGateway.StudioPromptCapabilities(settings))
	paidChain := make([]gin.HandlerFunc, 0, 3)
	if rateLimiter != nil {
		paidChain = append(paidChain, middleware.PlaygroundRateLimit(rateLimiter, service.PlaygroundRatePerMinute, time.Minute))
	}
	if redisClient != nil {
		paidChain = append(paidChain, middleware.PlaygroundConcurrencyGuard(redisClient, service.PlaygroundMaxConcurrentRuns, 10*time.Minute))
	}
	paidChain = append(paidChain, middleware.PlaygroundRequestID())
	paid := prompt.Group("", paidChain...)
	paid.POST("/optimize", middleware.RequestBodyLimit(handler.StudioPromptJSONLimit, budget), h.OpenAIGateway.StudioPrompt(settings, false))
	paid.POST("/describe", middleware.RequestBodyLimit(handler.StudioPromptFormLimit, budget), h.OpenAIGateway.StudioPrompt(settings, true))
	invokeChain := []gin.HandlerFunc{
		middleware.PlaygroundExposeHeaders(),
		middleware.PlaygroundBodyLimit(cfg, budget, gate),
	}
	if rateLimiter != nil {
		invokeChain = append(invokeChain, middleware.PlaygroundRateLimit(rateLimiter, service.PlaygroundRatePerMinute, time.Minute))
	}
	if redisClient != nil {
		invokeChain = append(invokeChain, middleware.PlaygroundConcurrencyGuard(redisClient, service.PlaygroundMaxConcurrentRuns, 10*time.Minute))
	}
	invokeChain = append(invokeChain,
		middleware.PlaygroundRequestID(),
		handler.OpsErrorLoggerMiddleware(ops),
		handler.InboundEndpointMiddleware(),
		handler.ExpandCharacters(h.TeamWorkspace, "web_director"), h.OpenAIGateway.WebDirectorInvoke(settings),
	)
	director.POST("/invoke", invokeChain...)
}

func registerCanvasExportRoutes(auth *gin.RouterGroup, h *handler.CanvasExportHandler) {
	if h == nil {
		return
	}
	g := auth.Group("/creative-canvases")
	g.GET("/export-capabilities", h.Capabilities)
	g.GET("/overlays", h.ListOverlays)
	g.POST("/overlays", h.UploadOverlay)
	g.GET("/overlays/:overlay_id/content", h.OverlayContent)
	g.DELETE("/overlays/:overlay_id", h.DeleteOverlay)
	g.POST("/:id/exports", h.CreateExport)
	g.GET("/:id/exports", h.ListExports)
	g.GET("/:id/exports/:export_id", h.GetExport)
	g.GET("/:id/exports/:export_id/content", h.ExportContent)
}
