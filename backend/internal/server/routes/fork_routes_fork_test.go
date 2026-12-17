package routes

import (
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestForkRouteContributorsPreserveScope(t *testing.T) {
	r := gin.New()
	h := &handler.Handlers{Shop: &handler.ShopHandler{}, Rewards: &handler.RewardsHandler{},
		APIKey: &handler.APIKeyHandler{}, BatchImage: &handler.BatchImageHandler{},
		OpenAIGateway: &handler.OpenAIGatewayHandler{}, CreativeCanvas: &handler.CreativeCanvasHandler{},
		CanvasExport:     &handler.CanvasExportHandler{},
		ChannelMonitorV3: &handler.ChannelMonitorV3Handler{}}
	limit := middleware.NewPanelRateLimiter(nil, nil)
	cfg := &config.Config{}
	v1 := r.Group("/api/v1")
	pass := func(c *gin.Context) { c.Next() }
	RegisterForkRootRoutes(RootScope{Engine: r, V1: v1, Handlers: h, PanelRateLimiter: limit, Cfg: cfg,
		JWTAuth: pass, OptionalJWTAuth: pass, AdminAuth: pass, AuditLog: pass,
		InternalDeps: &ForkInternalServerDeps{
			ModelPlazaMedia: &handler.ModelPlazaMediaHandler{},
			ModelCatalog:    &handler.ForkModelCatalogHandler{},
			MediaPublish:    &handler.MediaPublishHandler{},
		}})
	registerForkPublicV1Routes(PublicV1Scope{V1: v1, Handlers: h, PanelRateLimiter: limit})
	registerForkUserRoutes(UserScope{Authenticated: v1, Handlers: h, Cfg: cfg, PanelRateLimiter: limit})
	registerForkAdminRoutes(AdminScope{Admin: v1.Group("/admin"), Handlers: h})
	got := map[string]bool{}
	for _, route := range r.Routes() {
		got[route.Method+" "+route.Path] = true
	}
	for _, path := range []string{
		"GET /api/v1/shop/products", "GET /api/v1/image-studio/keys", "GET /api/v1/video-studio/models",
		"GET /api/v1/studio-agent/:kind/settings", "POST /api/v1/studio-agent/:kind/keys", "DELETE /api/v1/studio-agent/:kind/keys/:id",
		"GET /api/v1/public/channel-monitor-v3/status", "GET /api/v1/channel-monitor-v3/status", "GET /api/v1/admin/channel-monitor-v3/status",
		"GET /api/v1/admin/rewards/stats", "GET /api/v1/creative-canvases",
		"GET /api/v1/model-plaza/media",
		"GET /api/v1/catalog",
		"GET /api/v1/admin/media-studio/readiness",
		"POST /api/v1/admin/media-studio/publish/plan",
		"POST /api/v1/admin/media-studio/publish/apply",
	} {
		require.True(t, got[path], path)
	}
	require.False(t, got["POST /internal/v1/auth/introspect"])
}

func TestForkStudioAgentRetainsRequestBodyLimit(t *testing.T) {
	r := gin.New()
	group := r.Group("/api/v1", func(c *gin.Context) {
		c.Next()
		_, err := io.ReadAll(c.Request.Body)
		var tooLarge *http.MaxBytesError
		require.ErrorAs(t, err, &tooLarge)
		require.EqualValues(t, 4096, tooLarge.Limit)
	})
	registerForkStudioAgentRoutes(UserScope{Authenticated: group, Handlers: &handler.Handlers{APIKey: &handler.APIKeyHandler{}}})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/studio-agent/image/keys", strings.NewReader(strings.Repeat("X", 4097))))
	require.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestForkStudioAgentInjectsWalletSettings(t *testing.T) {
	r := gin.New()
	apiKeyHandler := &handler.APIKeyHandler{}
	require.True(t, reflect.ValueOf(apiKeyHandler).Elem().FieldByName("walletSettings").IsNil())

	settings := &service.SettingService{}
	registerForkStudioAgentRoutes(UserScope{
		Authenticated:  r.Group("/api/v1"),
		Handlers:       &handler.Handlers{APIKey: apiKeyHandler},
		SettingService: settings,
	})
	field := reflect.ValueOf(apiKeyHandler).Elem().FieldByName("walletSettings")
	require.False(t, field.IsNil())
	require.Equal(t, reflect.ValueOf(settings).Pointer(), field.Elem().Pointer())
}

func TestExtBridgeRegistersOnlyExplicitEchoRoutes(t *testing.T) {
	for _, tc := range []struct {
		enabled          bool
		state            string
		status, expected int
	}{{false, "ext", 404, 0}, {true, "core", 404, 0}, {true, "frozen", 503, 3}, {true, "ext", 503, 3}} {
		r := gin.New()
		pass := func(c *gin.Context) { c.Next() }
		scope := RootScope{Engine: r, V1: r.Group("/api/v1"), Handlers: &handler.Handlers{Shop: &handler.ShopHandler{}}, JWTAuth: pass, AdminAuth: pass, AuditLog: pass, Cfg: &config.Config{ExtBridge: config.ExtBridgeConfig{Enabled: tc.enabled, Modules: map[string]config.ExtBridgeModuleConfig{"echo": {State: tc.state}}}}}
		RegisterForkRootRoutes(scope)
		count := 0
		for _, route := range r.Routes() {
			if strings.HasPrefix(route.Path, "/api/v1/ext-echo/") {
				count++
			}
		}
		require.Equal(t, tc.expected, count)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/ext-echo/admin", nil))
		require.Equal(t, tc.status, w.Code)
		if tc.state == "frozen" {
			require.Contains(t, w.Body.String(), "MAINTENANCE_WINDOW")
		}
		w = httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/ext-echo/arbitrary", nil))
		require.Equal(t, 404, w.Code)
	}
}
