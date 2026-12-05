package routes

import (
	"context"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestShopAdminGuardRejectsKeysAndDisablesCaching(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name, key, method string
		status            int
	}{
		{"header key", "synthetic-admin-key", "", http.StatusForbidden},
		{"resolved key", "", service.AuditAuthMethodAdminAPIKey, http.StatusForbidden},
		{"human auth continues to admin validation", "", "jwt", http.StatusNoContent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router := gin.New()
			router.Use(func(c *gin.Context) { c.Set("auth_method", tc.method); c.Next() })
			called := false
			router.POST("/shop-secret", shopNoStore, shopAdminJWT, func(c *gin.Context) {
				called = true
				c.Status(http.StatusNoContent)
			})
			req := httptest.NewRequest(http.MethodPost, "/shop-secret", nil)
			if tc.key != "" {
				req.Header.Set("x-api-key", tc.key)
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			require.Equal(t, tc.status, rec.Code)
			require.Equal(t, tc.status == http.StatusNoContent, called)
			require.Equal(t, "no-store, private", rec.Header().Get("Cache-Control"))
			require.Equal(t, "no-cache", rec.Header().Get("Pragma"))
			require.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
			require.NotContains(t, rec.Body.String(), "synthetic-admin-key")
		})
	}
}

type shopRouteUsers struct{ service.UserRepository }

func (shopRouteUsers) GetByID(_ context.Context, id int64) (*service.User, error) {
	return &service.User{ID: id, Role: service.RoleAdmin, Status: service.StatusActive, TotpEnabled: true}, nil
}

func (shopRouteUsers) GetUserAvatar(context.Context, int64) (*service.UserAvatar, error) {
	return nil, nil
}

type shopRouteMembership struct{}

func (shopRouteMembership) Get(context.Context, int64) (*service.Membership, error) {
	return &service.Membership{}, nil
}

type shopRouteRates struct{}

func (shopRouteRates) GetByUserID(context.Context, int64) (map[int64]float64, error) { return nil, nil }

type shopRouteTotp struct{ service.TotpCache }

func (shopRouteTotp) HasStepUpGrant(_ context.Context, uid int64, session string) (bool, error) {
	return uid == 1 && session == "verified", nil
}

type shopRouteSettings struct {
	service.SettingRepository
	values map[string]string
}

func (s shopRouteSettings) Set(_ context.Context, key, value string) error {
	s.values[key] = value
	return nil
}
func (s shopRouteSettings) GetValue(_ context.Context, key string) (string, error) {
	if val, ok := s.values[key]; ok {
		return val, nil
	}
	return "", service.ErrSettingNotFound
}

func TestShopRoutesThreeStatesAndStepUp(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var reached atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
		if r.Header.Get("X-Sub2-Service") != "core-bridge" || r.Header.Get("Authorization") != "" || r.Header.Get(middleware.ExtAssertionHeader) == "" {
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Cache-Control", "public")
		w.Header().Set("X-Content-Type-Options", "other")
		w.WriteHeader(204)
	}))
	t.Cleanup(target.Close)
	settingsRepo := shopRouteSettings{values: map[string]string{service.SettingKeyStepUpEnabled: "true"}}
	settings := service.NewSettingService(settingsRepo, &config.Config{})
	_, err := settings.AcceptAdminCompliance(context.Background(), service.AdminComplianceAcceptInput{AdminUserID: 1, Language: "en", Phrase: service.AdminComplianceAckPhraseEN})
	require.NoError(t, err)
	users := service.NewUserService(shopRouteUsers{}, settingsRepo, nil, nil)
	totp := service.NewTotpService(shopRouteUsers{}, nil, shopRouteTotp{}, settings, nil, nil)
	var auditCount int
	auth := func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 1})
		c.Set(string(middleware.ContextKeyUserRole), service.RoleAdmin)
		c.Set("auth_method", service.AuditAuthMethodJWT)
		c.Set(middleware.ContextKeySessionID, c.GetHeader("X-Fixture-Session"))
		c.Next()
	}
	mount := func(state string) *gin.Engine {
		cfg := config.Config{ExtBridge: config.ExtBridgeConfig{Enabled: true, TargetBaseURL: target.URL, BridgeServiceName: "core-bridge", BridgeSecret: strings.Repeat("b", 32), WebhookServiceName: "core-webhook", WebhookSecret: strings.Repeat("w", 32), TimeoutSec: 2, CircuitFailureThreshold: 2, CircuitOpenSec: 1, Modules: map[string]config.ExtBridgeModuleConfig{"shop": {State: state}}}}
		shop := service.NewShopService(nil, &cfg, settings, nil)
		h := handler.NewShopHandler(shop, nil, totp, users, settings)
		p := middleware.NewExtBridgeProxy(cfg.ExtBridge, shopRouteUsers{}, shopRouteMembership{}, shopRouteRates{})
		r := gin.New()
		RegisterShopRoutes(r.Group("/api/v1"), h, middleware.JWTAuthMiddleware(auth), middleware.AdminAuthMiddleware(auth), func(c *gin.Context) { auditCount++; c.Next() }, settings, nil, p)
		return r
	}
	invoke := func(r *gin.Engine, method, path, session, key string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader("{"))
		req.Header.Set("Authorization", "Bearer example")
		req.Header.Set("X-Fixture-Session", session)
		if key != "" {
			req.Header.Set("x-api-key", key)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	const checkout = "/api/v1/shop/orders"
	protected := []string{"/api/v1/admin/shop/orders/7/input/reveal", "/api/v1/admin/shop/orders/7/action", "/api/v1/admin/shop/orders/7/automation"}
	core, frozen, ext := mount("core"), mount("frozen"), mount("ext")
	require.Equal(t, 400, invoke(core, "POST", checkout, "", "").Code)
	require.Equal(t, 400, invoke(ext, "POST", checkout, "", "").Code)
	for _, tc := range []struct{ method, path string }{
		{"GET", "/api/v1/shop/products"},
		{"GET", "/api/v1/shop/products/7"},
		{"GET", "/api/v1/shop/products/7/daypass-cards"},
		{"GET", "/api/v1/shop/orders/7"},
		{"POST", "/api/v1/shop/orders/7/input"},
		{"POST", "/api/v1/shop/orders/7/input/check"},
		{"GET", "/api/v1/admin/shop/products"},
		{"GET", "/api/v1/admin/shop/action-integrations"},
		{"POST", "/api/v1/admin/shop/products"},
		{"PUT", "/api/v1/admin/shop/products/7"},
		{"GET", "/api/v1/admin/shop/orders"},
		{"GET", "/api/v1/admin/shop/orders/7"},
		{"POST", "/api/v1/admin/shop/orders/7/input/reveal"},
		{"POST", "/api/v1/admin/shop/orders/7/action"},
		{"POST", "/api/v1/admin/shop/orders/7/automation"},
		{"POST", "/api/v1/admin/shop/orders/7/notifications/retry"},
	} {
		w := invoke(core, tc.method, tc.path, "", "")
		require.Equal(t, 503, w.Code, "%s %s: %s", tc.method, tc.path, w.Body.String())
		require.Contains(t, w.Body.String(), "MODULE_MOVED_TO_EXT")
	}
	for _, path := range append([]string{checkout, "/api/v1/shop/orders/7/input", "/api/v1/admin/shop/orders/7/notifications/retry"}, protected...) {
		w := invoke(frozen, "POST", path, "", "")
		require.Equal(t, 503, w.Code, w.Body.String())
		require.Equal(t, "30", w.Header().Get("Retry-After"))
		require.JSONEq(t, `{"code":503,"reason":"MAINTENANCE_WINDOW","message":"服务正在维护切换中，请稍后重试"}`, w.Body.String())
	}
	frozenRead := invoke(frozen, "GET", "/api/v1/admin/shop/action-integrations", "", "")
	require.Equal(t, 503, frozenRead.Code, frozenRead.Body.String())
	require.Contains(t, frozenRead.Body.String(), "MODULE_MOVED_TO_EXT")
	for _, path := range protected {
		denied := invoke(ext, "POST", path, "", "")
		require.Equal(t, 403, denied.Code, denied.Body.String())
		require.Contains(t, denied.Body.String(), "STEP_UP_REQUIRED")
		byKey := invoke(ext, "POST", path, "verified", "forbidden-test-key")
		require.Equal(t, 403, byKey.Code)
	}
	require.Zero(t, reached.Load())
	for _, path := range protected {
		allowed := invoke(ext, "POST", path, "verified", "")
		require.Equal(t, 204, allowed.Code, allowed.Body.String())
		require.Equal(t, "no-store, private", allowed.Header().Get("Cache-Control"))
		require.Equal(t, "nosniff", allowed.Header().Get("X-Content-Type-Options"))
	}
	require.EqualValues(t, 3, reached.Load())
	require.GreaterOrEqual(t, auditCount, 6)
	for _, path := range []string{"/api/v1/shop/orders/7/input", "/api/v1/shop/orders/7/input/check"} {
		for n, status := range map[int]int{handler.ShopInputBodyLimit: 204, handler.ShopInputBodyLimit + 1: 413} {
			w := httptest.NewRecorder()
			body := strings.Repeat("x", n)
			ext.ServeHTTP(w, httptest.NewRequest("POST", path, strings.NewReader(body)))
			require.Equal(t, status, w.Code, w.Body.String())
		}
	}
	require.EqualValues(t, 5, reached.Load())
}
