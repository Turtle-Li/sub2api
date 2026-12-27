package routes

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/useraccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestCLIVideoBreakdownScopeMatrix(t *testing.T) {
	cfg := &config.Config{}
	h := mcpRouteHandlers()
	h.CLIOAuth = handler.NewCLIOAuthHandler(service.NewCLIOAuthService(nil, nil), nil, nil, cfg)
	h.VideoBreakdown = handler.NewVideoBreakdownHandler(service.NewVideoBreakdownService(cfg, nil, nil, nil, nil, nil, nil))
	auth := &cliTestAuthenticator{}
	r := gin.New()
	registerCLIWriteRoutes(r.Group("/cli/v1", middleware.CLIOAuthAuth(auth)), h, nil, nil, cfg)
	registerVideoBreakdownRoutes(UserScope{Authenticated: r.Group("/web"), Handlers: h, Cfg: cfg})
	for route, want := range map[string]string{"GET /capabilities": useraccess.AccountRead, "POST /quote": useraccess.AccountRead, "POST /jobs": useraccess.VideoCreate, "GET /jobs": useraccess.AccountRead, "GET /jobs/id": useraccess.AccountRead, "GET /jobs/id/markdown": useraccess.AccountRead, "POST /jobs/id/clone-plan": useraccess.CanvasDirector, "POST /jobs/id/to-canvas": useraccess.CanvasWrite} {
		method, suffix, _ := strings.Cut(route, " ")
		path := "/video-breakdown" + suffix
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, "/web"+path, nil))
		require.Equal(t, 401, w.Code, route)
		for _, scope := range []string{useraccess.AccountRead, useraccess.VideoCreate, useraccess.CanvasWrite, useraccess.CanvasDirector} {
			auth.scopes = []string{scope}
			req := httptest.NewRequest(method, "/cli/v1"+path, nil)
			req.Header.Set("Authorization", "Bearer s2cli_at_test")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if scope != want {
				require.Equal(t, 403, w.Code, route)
				require.Contains(t, w.Body.String(), "CLI_SCOPE_REQUIRED")
			} else {
				require.NotEqual(t, 403, w.Code, route)
				require.NotEqual(t, 401, w.Code, route)
			}
		}
	}
}
