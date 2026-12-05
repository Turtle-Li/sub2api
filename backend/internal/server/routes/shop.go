package routes

import (
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func shopNoStore(c *gin.Context) {
	c.Header("Cache-Control", "no-store, private")
	c.Header("Pragma", "no-cache")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Next()
}

// Secret management always requires a human JWT, including when optional
// step-up is disabled. Legacy administrator API keys are not admitted.
func shopAdminJWT(c *gin.Context) {
	if c.GetHeader("x-api-key") != "" || c.GetString("auth_method") == service.AuditAuthMethodAdminAPIKey {
		response.Forbidden(c, "商城管理需要管理员登录")
		c.Abort()
		return
	}
	c.Next()
}

func RegisterShopRoutes(v1 *gin.RouterGroup, h *handler.ShopHandler, jwt middleware.JWTAuthMiddleware, admin middleware.AdminAuthMiddleware, audit middleware.AuditLogMiddleware, settings *service.SettingService, limits *middleware.PanelRateLimiter, bridges ...*middleware.ExtBridgeProxy) {
	if h == nil {
		return
	}
	bridge := firstExtBridge(bridges)
	state := h.ShopModuleState()
	if bridge != nil {
		state = bridge.ModuleState("shop")
	}
	endpoint := shopMovedToExt
	if state == "ext" {
		if bridge != nil {
			endpoint = bridge.Middleware("shop", true)
		} else {
			endpoint = shopBridgeUnavailable
		}
	}
	write := func(max int64, stepUp bool) []gin.HandlerFunc {
		if state != "ext" {
			return []gin.HandlerFunc{shopMovedToExt}
		}
		forwarded := []gin.HandlerFunc{middleware.RequestBodyLimit(max), endpoint}
		if stepUp {
			return append([]gin.HandlerFunc{h.ExtStepUp}, forwarded...)
		}
		return forwarded
	}
	freeze := func(group *gin.RouterGroup) {
		if state == "frozen" {
			group.Use(shopFrozenWrites)
		}
	}
	user := v1.Group("/shop")
	user.Use(shopNoStore, gin.HandlerFunc(jwt), middleware.BackendModeUserGuard(settings), limits.Global())
	freeze(user)
	user.GET("/products", endpoint)
	user.GET("/products/:id", endpoint)
	user.GET("/products/:id/daypass-cards", endpoint)
	user.POST("/orders", h.CreateOrder)
	user.GET("/orders/:id", endpoint)
	user.POST("/orders/:id/input", write(handler.ShopInputBodyLimit, false)...)
	user.POST("/orders/:id/input/check", write(handler.ShopInputBodyLimit, false)...)
	ops := v1.Group("/admin/shop")
	ops.Use(shopNoStore, shopAdminJWT, gin.HandlerFunc(admin), limits.Global(), gin.HandlerFunc(audit), middleware.AdminComplianceGuard(settings))
	freeze(ops)
	ops.GET("/products", endpoint)
	ops.GET("/action-integrations", endpoint)
	ops.POST("/products", write(handler.ShopLargeBodyLimit, false)...)
	ops.PUT("/products/:id", write(handler.ShopLargeBodyLimit, false)...)
	ops.GET("/orders", endpoint)
	ops.GET("/orders/:id", endpoint)
	ops.POST("/orders/:id/input/reveal", write(handler.ShopSmallBodyLimit, true)...)
	ops.POST("/orders/:id/action", write(handler.ShopLargeBodyLimit, true)...)
	ops.POST("/orders/:id/automation", write(handler.ShopSmallBodyLimit, true)...)
	ops.POST("/orders/:id/notifications/retry", write(handler.ShopSmallBodyLimit, false)...)
}

func shopFrozenWrites(c *gin.Context) {
	switch c.Request.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		c.Next()
	default:
		c.Header("Retry-After", "30")
		response.ErrorWithDetails(c, http.StatusServiceUnavailable, "服务正在维护切换中，请稍后重试", "MAINTENANCE_WINDOW", nil)
		c.Abort()
	}
}

func shopMovedToExt(c *gin.Context) {
	middleware.AbortWithError(c, http.StatusServiceUnavailable, "MODULE_MOVED_TO_EXT", "Shop is served by the extension service")
}

func shopBridgeUnavailable(c *gin.Context) {
	middleware.AbortWithError(c, http.StatusServiceUnavailable, "EXT_BRIDGE_UNAVAILABLE", "Extension service unavailable")
}
