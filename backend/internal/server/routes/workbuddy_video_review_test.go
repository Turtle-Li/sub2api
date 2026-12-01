package routes

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	adminhandler "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestWorkBuddyVideoReviewRouteRequiresAdminSessionAndStepUp(t *testing.T) {
	r := gin.New()
	h := &handler.Handlers{Admin: &handler.AdminHandlers{Ops: adminhandler.NewOpsHandler(nil)}}
	auth := middleware.AdminAuthMiddleware(func(c *gin.Context) {
		method := c.GetHeader("X-Test-Auth-Method")
		if method == "" {
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 1})
		c.Set(string(middleware.ContextKeyUserRole), service.RoleAdmin)
		c.Set("auth_method", method)
		c.Next()
	})
	stepUp := middleware.StepUpAuthMiddleware(func(c *gin.Context) {
		if c.GetHeader("X-Test-Step-Up") == "" {
			c.AbortWithStatus(http.StatusPreconditionRequired)
			return
		}
		c.Next()
	})
	RegisterAdminRoutes(r.Group("/api/v1"), h, auth, middleware.AuditLogMiddleware(func(c *gin.Context) { c.Next() }), stepUp, nil, nil)
	for _, tc := range []struct {
		name, auth string
		stepUp     bool
		want       int
	}{
		{"anonymous", "", false, http.StatusUnauthorized},
		{"step-up required when enabled", service.AuditAuthMethodJWT, false, http.StatusPreconditionRequired},
		{"machine denied even with step-up bypassed", service.AuditAuthMethodAdminAPIKey, true, http.StatusForbidden},
		{"admin reaches handler when authorized", service.AuditAuthMethodJWT, true, http.StatusServiceUnavailable}, // no test service
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/ops/workbuddy-video-reviews/test-reservation/resolve", nil)
			req.Header.Set("X-Test-Auth-Method", tc.auth)
			if tc.stepUp {
				req.Header.Set("X-Test-Step-Up", "granted")
			}
			r.ServeHTTP(w, req)
			require.Equal(t, tc.want, w.Code, w.Body.String())
		})
	}
}
