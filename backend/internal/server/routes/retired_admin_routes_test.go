package routes

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestRetiredAdminRoutesAreNotRegistered(t *testing.T) {
	router := gin.New()
	pass := func(c *gin.Context) { c.Next() }
	RegisterCommonRoutes(router, nil)
	RegisterAdminRoutes(router.Group("/api/v1"), &handler.Handlers{Admin: &handler.AdminHandlers{}}, pass, pass, pass, nil, nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/internal/degraded-accounts", nil))
	require.Equal(t, http.StatusNotFound, w.Code)
	for _, route := range []struct{ method, path string }{
		{"GET", "/codex-turn-state/api/state"}, {"POST", "/codex-degradation-probes"}, {"POST", "/codex-gateway-hunter/start"},
		{"PUT", "/accounts/1/pinned-turn-states"}, {"GET", "/accounts/1/cline-upstreams"}, {"POST", "/accounts/1/cline-upstreams/probe"},
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(route.method, "/api/v1/admin"+route.path, nil))
		require.Equal(t, http.StatusNotFound, w.Code, "%s %s", route.method, route.path)
	}
}
