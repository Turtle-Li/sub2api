package routes

import (
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

func RegisterPlaygroundRoutes(v1 *gin.RouterGroup, h *handler.Handlers, jwtAuth middleware.JWTAuthMiddleware,
	auditLog middleware.AuditLogMiddleware, rateLimiter *middleware.PanelRateLimiter, keys *service.APIKeyService,
	subscriptions *service.SubscriptionService, ops *service.OpsService, settings *service.SettingService,
	resolver *service.CompositeRouteResolver, cfg *config.Config, redisClient *redis.Client,
) {
	playground := v1.Group("/playground", middleware.PlaygroundEnabledGuard(cfg), gin.HandlerFunc(jwtAuth), middleware.BackendModeUserGuard(settings))
	playground.GET("/catalog", rateLimiter.Global(), h.ModelPlaza.PlaygroundCatalog(subscriptions, cfg))
	playground.GET("/wallet/catalog", rateLimiter.Global(), h.OpenAIGateway.PlaygroundDirectCatalog(settings, h.Gateway, h.ModelPlaza))
	playground.POST("/keys", rateLimiter.Global(), gin.HandlerFunc(auditLog), middleware.RequestBodyLimit(handler.PlaygroundEnsureKeyMaxBodyBytes), h.APIKey.PlaygroundEnsureKey(redisClient, cfg))
	playground.GET("/usage/:client_request_id", rateLimiter.Global(), h.Usage.PlaygroundUsage(cfg))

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
	// Keyless platform-level API-key direct invocation channels (OpenAI GPT +
	// Google Gemini + isolated web-chat-only Anthropic Claude; permanent-balance-only,
	// CLI/Agent headers stripped and tools forbidden for Claude web pool).
	walletInvoke := playground.Group("/wallet",
		middleware.PlaygroundExposeHeaders(),
		middleware.PlaygroundBodyLimit(cfg, httputil.NewBodyMemoryBudget(budgetBytes), gate),
		middleware.PlaygroundRateLimit(rateLimiter, service.PlaygroundRatePerMinute, time.Minute),
		middleware.PlaygroundConcurrencyGuard(redisClient, service.PlaygroundMaxConcurrentRuns, 10*time.Minute),
		middleware.PlaygroundRequestID(),
		handler.OpsErrorLoggerMiddleware(ops),
		handler.InboundEndpointMiddleware(),
	)
	walletInvoke.POST("/v1/responses", h.OpenAIGateway.PlaygroundDirectResponses(settings, h.ModelPlaza))
	walletInvoke.POST("/v1/messages", h.Gateway.PlaygroundWalletAnthropic(h.ModelPlaza))
	walletInvoke.POST("/v1beta/models/*modelAction", middleware.PlaygroundGeminiActionAndAntigravityGuard(), h.Gateway.PlaygroundWalletGemini(h.ModelPlaza))
	// This group never inherits user-route audit logging or the panel Global
	// limit. Its prompt bodies go only through the ordinary gateway pipeline.
	invoke := playground.Group("/keys/:key_id",
		middleware.PlaygroundExposeHeaders(),
		middleware.PlaygroundBodyLimit(cfg, httputil.NewBodyMemoryBudget(budgetBytes), gate),
		middleware.PlaygroundRateLimit(rateLimiter, service.PlaygroundRatePerMinute, time.Minute),
		middleware.PlaygroundConcurrencyGuard(redisClient, service.PlaygroundMaxConcurrentRuns, 10*time.Minute),
		middleware.PlaygroundRequestID(),
		handler.OpsErrorLoggerMiddleware(ops),
		handler.InboundEndpointMiddleware(),
		middleware.PlaygroundSessionKeyAuth(keys, subscriptions, cfg),
	)
	registerPlaygroundInvocations(invoke, settings, resolver, middleware.PlaygroundTextModelGuard(h.ModelPlaza.PlaygroundInvocationModel),
		playgroundInvokeHandlers{
			chat:      dispatchPlaygroundGateway(h.OpenAIGateway.ChatCompletions, h.Gateway.ChatCompletions),
			responses: dispatchPlaygroundGateway(h.OpenAIGateway.Responses, h.Gateway.Responses),
			messages:  dispatchPlaygroundGateway(h.OpenAIGateway.Messages, h.Gateway.Messages),
			gemini:    h.Gateway.GeminiV1BetaModels,
		})
}

type playgroundInvokeHandlers struct{ chat, responses, messages, gemini gin.HandlerFunc }

func registerPlaygroundInvocations(invoke *gin.RouterGroup, settings *service.SettingService, resolver *service.CompositeRouteResolver,
	textModels gin.HandlerFunc, endpoints playgroundInvokeHandlers,
) {
	allowlist, uniqueFields := middleware.GatewayGroupModelAllowlist(), middleware.RejectConflictingRequestFields()
	recheckComposite := func(c *gin.Context) {
		if key, ok := middleware.GetAPIKeyFromContext(c); ok && key != nil && key.Group != nil && key.Group.Platform == service.PlatformComposite {
			textModels(c)
			return
		}
		c.Next()
	}
	compatible := invoke.Group("/v1", allowlist, uniqueFields, textModels, compositeTargetPlatformMiddleware(resolver), recheckComposite,
		middleware.RequireGroupAssignment(settings, middleware.AnthropicErrorWriter))
	compatible.POST("/chat/completions", endpoints.chat)
	compatible.POST("/responses", endpoints.responses)
	compatible.POST("/messages", endpoints.messages)
	invoke.POST("/v1beta/models/*modelAction", middleware.PlaygroundGeminiActionAndAntigravityGuard(), allowlist, uniqueFields, textModels,
		compositeGeminiTargetPlatformMiddleware(resolver), recheckComposite,
		middleware.RequireGroupAssignment(settings, middleware.GoogleErrorWriter), endpoints.gemini)
}

func dispatchPlaygroundGateway(openAI, gateway gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		if domain.UsesOpenAIGateway(getGroupPlatform(c)) {
			openAI(c)
			return
		}
		gateway(c)
	}
}
