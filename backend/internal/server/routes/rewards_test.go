package routes

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestRewardRoutesRequireWebJWTAndFullAdmin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	v1 := r.Group("/api/v1")
	h := handler.NewRewardsHandler(nil)
	auth := service.NewAuthService(nil, nil, nil, nil, &config.Config{}, nil, nil, nil, nil, nil, nil, nil, nil)
	registerRewardsUserRoutes(v1.Group("", gin.HandlerFunc(middleware.NewJWTAuthMiddleware(auth, nil, nil, nil))), h)
	role := service.RoleUser
	restricted := false
	registerRewardsAdminRoutes(v1.Group("/admin", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 8})
		c.Set(string(middleware.ContextKeyUserRole), role)
		if restricted {
			c.Request = c.Request.WithContext(adminaccess.WithPrincipal(c.Request.Context(), &adminaccess.Principal{}))
		}
		c.Next()
	}), h)
	call := func(method, path, credential string) int {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(`{}`))
		req.Header.Set("Authorization", credential)
		req.Header.Set("X-API-Key", "sk-rewards-test")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w.Code
	}
	for _, p := range []string{"overview", "credits", "lottery", "farm", "minigames", "cards"} {
		require.Equal(t, http.StatusUnauthorized, call("GET", "/rewards/"+p, "Bearer sk-rewards-test"), p)
	}
	for _, p := range []string{"challenge", "checkin", "lottery/draw", "farm/plant", "farm/water", "farm/harvest", "farm/clear-pest", "farm/exchange", "minigames/score", "minigames/claim", "cards/mark-seen", "cards/packs/open", "cards/salvage", "cards/holo", "cards/showcase"} {
		require.Equal(t, http.StatusUnauthorized, call("POST", "/rewards/"+p, "Bearer sk-rewards-test"), p)
	}
	for _, want := range []struct {
		role       string
		restricted bool
	}{{service.RoleUser, false}, {service.RoleAdmin, true}} {
		role, restricted = want.role, want.restricted
		for _, p := range []string{"config", "stats", "buckets", "cards/catalog", "cards/stats", "cards/users/1"} {
			require.Equal(t, http.StatusForbidden, call("GET", "/admin/rewards/"+p, ""), p)
		}
		require.Equal(t, http.StatusForbidden, call("PUT", "/admin/rewards/config", ""))
		require.Equal(t, http.StatusForbidden, call("POST", "/admin/rewards/grants", ""))
		require.Equal(t, http.StatusForbidden, call("POST", "/admin/rewards/buckets/1/revoke", ""))
		require.Equal(t, http.StatusForbidden, call("POST", "/admin/rewards/cards/catalog", ""))
		require.Equal(t, http.StatusForbidden, call("PUT", "/admin/rewards/cards/catalog/proto_200_slime", ""))
		require.Equal(t, http.StatusForbidden, call("POST", "/admin/rewards/cards/grants", ""))
	}
}
