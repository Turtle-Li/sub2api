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
	endpoint := func(local gin.HandlerFunc) gin.HandlerFunc { return local }
	if state == "ext" {
		endpoint = func(gin.HandlerFunc) gin.HandlerFunc {
			if bridge != nil {
				return bridge.Middleware("shop", true)
			}
			return shopBridgeUnavailable
		}
	}
	write := func(local gin.HandlerFunc, max int64, stepUp bool) []gin.HandlerFunc {
		if state != "ext" {
			return []gin.HandlerFunc{local}
		}
		forwarded := []gin.HandlerFunc{middleware.RequestBodyLimit(max), endpoint(local)}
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
	user.GET("/products", endpoint(h.Products))
	user.GET("/products/:id", endpoint(h.Product))
	user.GET("/products/:id/daypass-cards", endpoint(h.BuyerDaypassCards))
	user.POST("/orders", h.CreateOrder)
	user.GET("/orders/:id", endpoint(h.Order))
	user.POST("/orders/:id/input", write(h.SubmitInput, handler.ShopInputBodyLimit, false)...)
	user.POST("/orders/:id/input/check", write(h.CheckInput, handler.ShopInputBodyLimit, false)...)
	ops := v1.Group("/admin/shop")
	ops.Use(shopNoStore, shopAdminJWT, gin.HandlerFunc(admin), limits.Global(), gin.HandlerFunc(audit), middleware.AdminComplianceGuard(settings))
	freeze(ops)
	ops.GET("/products", endpoint(h.AdminProducts))
	ops.GET("/action-integrations", endpoint(h.ActionIntegrations))
	ops.POST("/products", write(h.SaveProduct, handler.ShopLargeBodyLimit, false)...)
	ops.PUT("/products/:id", write(h.SaveProduct, handler.ShopLargeBodyLimit, false)...)
	ops.GET("/orders", endpoint(h.Orders))
	ops.GET("/orders/:id", endpoint(h.AdminOrder))
	ops.POST("/orders/:id/input/reveal", write(h.RevealInput, handler.ShopSmallBodyLimit, true)...)
	ops.POST("/orders/:id/action", write(h.Action, handler.ShopLargeBodyLimit, true)...)
	ops.POST("/orders/:id/automation", write(h.ManageAutomation, handler.ShopSmallBodyLimit, true)...)
	ops.POST("/orders/:id/notifications/retry", write(h.RetryNotifications, handler.ShopSmallBodyLimit, false)...)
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

func shopBridgeUnavailable(c *gin.Context) {
	middleware.AbortWithError(c, http.StatusServiceUnavailable, "EXT_BRIDGE_UNAVAILABLE", "Extension service unavailable")
}
