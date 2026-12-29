package routes

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestLibraryCommunityRouteBoundaries(t *testing.T) {
	e := gin.New()
	v1 := e.Group("/api/v1")
	h := handler.NewLibraryCommunityHandler(nil)
	for _, entry := range forkPublicV1Routes {
		if entry.Name == "library_community_public" {
			entry.Register(PublicV1Scope{V1: v1, Handlers: &handler.Handlers{LibraryCommunity: h}})
		}
	}
	require.Len(t, e.Routes(), 3)
	RegisterLibraryCommunityUserRoutes(v1, h)
	admin := v1.Group("/admin", func(c *gin.Context) { c.AbortWithStatus(403) })
	RegisterLibraryCommunityAdminRoutes(admin, h)
	for _, route := range e.Routes() {
		if route.Path == "/api/v1/library/collections/share/:code" || route.Path == "/api/v1/library/community-skills/preview/:token" || route.Path == "/api/v1/library/community-skills/preview/:token/files/:fileId" {
			require.Equal(t, "GET", route.Method)
			continue
		}
		w := httptest.NewRecorder()
		e.ServeHTTP(w, httptest.NewRequest(route.Method, route.Path, nil))
		if strings.HasPrefix(route.Path, "/api/v1/admin/") {
			require.Equal(t, 403, w.Code, route.Path)
		} else {
			require.Equal(t, 401, w.Code, route.Path)
		}
	}
	require.Len(t, e.Routes(), 23+3+4) // authenticated, shared and admin endpoints
}
