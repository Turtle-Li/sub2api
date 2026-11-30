package middleware

import (
	"net/http"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/gin-gonic/gin"
)

// RequestBodyLimit 使用 MaxBytesReader 限制请求体大小。
func RequestBodyLimit(maxBytes int64, budgets ...*pkghttputil.BodyMemoryBudget) gin.HandlerFunc {
	return func(c *gin.Context) {
		if len(budgets) > 0 {
			ctx, release := pkghttputil.WithRequestBodyMemoryBudget(c.Request.Context(), budgets[0])
			defer release()
			c.Request = c.Request.WithContext(ctx)
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes)
		c.Next()
	}
}

// GatewayRequestBodyLimit shares a gate across public gateway routes. The
// budget/size wrappers still run for every route, but only buffered HTTP
// uploads can acquire a slot. GET upgrades (including WebSockets) bypass it.
func GatewayRequestBodyLimit(maxBytes, globalMaxBytes int64, budget *pkghttputil.BodyMemoryBudget, gate *pkghttputil.LargeRequestBodyGate) gin.HandlerFunc {
	limit := RequestBodyLimit(maxBytes, budget)
	if gate == nil {
		return limit
	}
	wireLimit := maxBytes
	if globalMaxBytes > 0 {
		wireLimit = min(wireLimit, globalMaxBytes)
	}
	return func(c *gin.Context) {
		r := c.Request
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch:
			if r.Body != nil && r.Body != http.NoBody && r.ContentLength != 0 {
				ctx, release := pkghttputil.WithLargeRequestBodyAdmission(r.Context(), gate, wireLimit)
				defer release()
				c.Request = r.WithContext(ctx)
			}
		}
		limit(c)
	}
}
