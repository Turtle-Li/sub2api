package routes

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	adminhandler "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	servermiddleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestModelTraceRoutesRequireAdminAuthentication(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	handlers := &handler.Handlers{Admin: &handler.AdminHandlers{
		ModelTrace: adminhandler.NewModelTraceHandler(nil),
	}}
	adminAuth := servermiddleware.AdminAuthMiddleware(func(c *gin.Context) {
		if c.GetHeader("Authorization") == "" {
			servermiddleware.AbortWithError(c, http.StatusUnauthorized, "UNAUTHORIZED", "Authorization required")
			return
		}
		servermiddleware.AbortWithError(c, http.StatusForbidden, "FORBIDDEN", "Admin access required")
	})
	auditLog := servermiddleware.AuditLogMiddleware(func(c *gin.Context) { c.Next() })
	stepUp := servermiddleware.StepUpAuthMiddleware(func(c *gin.Context) { c.Next() })
	RegisterAdminRoutes(router.Group("/api/v1"), handlers, adminAuth, auditLog, stepUp, nil, nil)

	for _, route := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/admin/modeltrace/monitors"},
		{http.MethodGet, "/api/v1/admin/modeltrace/global-config"},
		{http.MethodPut, "/api/v1/admin/modeltrace/global-config"},
		{http.MethodPut, "/api/v1/admin/modeltrace/accounts/123"},
		{http.MethodDelete, "/api/v1/admin/modeltrace/accounts/123"},
		{http.MethodPost, "/api/v1/admin/modeltrace/accounts/123/models/gpt-5.4/run"},
		{http.MethodGet, "/api/v1/admin/modeltrace/external/challenges"},
		{http.MethodPost, "/api/v1/admin/modeltrace/external/analyze"},
		{http.MethodGet, "/api/v1/admin/modeltrace/external/monitors"},
		{http.MethodDelete, "/api/v1/admin/modeltrace/external/monitors/demo"},
	} {
		for _, tc := range []struct {
			name       string
			auth       string
			wantStatus int
		}{
			{name: "unauthenticated", wantStatus: http.StatusUnauthorized},
			{name: "non-admin", auth: "Bearer user-token", wantStatus: http.StatusForbidden},
		} {
			t.Run(route.method+" "+route.path+"/"+tc.name, func(t *testing.T) {
				recorder := httptest.NewRecorder()
				request := httptest.NewRequest(route.method, route.path, nil)
				if tc.auth != "" {
					request.Header.Set("Authorization", tc.auth)
				}

				router.ServeHTTP(recorder, request)
				require.Equal(t, tc.wantStatus, recorder.Code)
			})
		}
	}
}
