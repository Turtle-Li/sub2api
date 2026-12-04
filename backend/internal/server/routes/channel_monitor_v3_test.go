package routes

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

type monitorV3BridgeIdentity struct{ rewardsRouteFacts }

func (f monitorV3BridgeIdentity) GetByID(ctx context.Context, id int64) (*service.User, error) {
	u, err := f.rewardsRouteFacts.GetByID(ctx, id)
	u.AllowedGroups = []int64{77}
	return u, err
}

func (monitorV3BridgeIdentity) GetByUserID(context.Context, int64) (map[int64]float64, error) {
	return map[int64]float64{77: 0.5}, nil
}

func TestChannelMonitorV3ExtRoutingByState(t *testing.T) {
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("X-API-Key") != "" {
			t.Error("Core credentials must not leave Core")
		}
		header := r.Header.Get(middleware.ExtAssertionHeader)
		raw, err := base64.RawURLEncoding.DecodeString(header)
		var assertion middleware.ExtAssertion
		if err != nil || json.Unmarshal(raw, &assertion) != nil || assertion.V != 1 {
			t.Error("missing signed assertion")
		}
		isPublic := strings.Contains(r.URL.Path, "/public/")
		if isPublic == assertion.Authed || (assertion.Authed && (len(assertion.AllowedGroupIDs) != 1 || assertion.AllowedGroupIDs[0] != 77 || assertion.GroupRates[77] != 0.5)) {
			t.Errorf("unexpected assertion for %s: %+v", r.URL.Path, assertion)
		}
		w.Header().Set("Cache-Control", "public, max-age=1000")
		w.Header().Set("X-Test-Extension", r.URL.Path)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(remote.Close)
	for _, scenario := range []string{"disabled", "core", "frozen", "ext"} {
		t.Run(scenario, func(t *testing.T) {
			state := scenario
			if scenario == "disabled" {
				state = "ext"
			}
			cfg := config.ExtBridgeConfig{Enabled: scenario != "disabled", TargetBaseURL: remote.URL, BridgeServiceName: "core-bridge", BridgeSecret: strings.Repeat("b", 32), TimeoutSec: 2,
				CircuitFailureThreshold: 5, CircuitOpenSec: 15, Modules: map[string]config.ExtBridgeModuleConfig{service.ExtMonitorV3Module: {State: state}}}
			identity := monitorV3BridgeIdentity{}
			bridge := middleware.NewExtBridgeProxy(cfg, identity, identity, identity)
			settings := &monitorV3RouteSettings{channelMonitorRouteSettingRepoStub{values: map[string]string{service.SettingKeyChannelMonitorMode: "v3", service.SettingKeyChannelMonitorEnabled: "true"}}}
			settingSvc := service.NewSettingService(settings, &config.Config{})
			h := &handler.Handlers{ChannelMonitorV3: handler.NewChannelMonitorV3Handler(service.NewChannelMonitorV3Service(monitorV3RouteRepo{}, nil), nil, settingSvc)}
			r := gin.New()
			v1 := r.Group("/api/v1")
			registerForkPublicV1Routes(PublicV1Scope{V1: v1, Handlers: h, SettingService: settingSvc, ExtBridge: bridge})
			user := v1.Group("", func(c *gin.Context) {
				if c.GetHeader("Authorization") == "" {
					c.AbortWithStatus(401)
					return
				}
				if c.GetHeader("X-Test-Admin-Viewer") != "" {
					c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 8})
					c.Set(string(middleware.ContextKeyUserRole), service.RoleAdmin)
				} else {
					c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 9})
					c.Set(string(middleware.ContextKeyUserRole), service.RoleUser)
				}
			})
			registerChannelMonitorV3UserRoutes(user, h, settingSvc, nil, bridge)
			admin := v1.Group("/admin", func(c *gin.Context) {
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 8})
				c.Set(string(middleware.ContextKeyUserRole), service.RoleAdmin)
				c.Set("auth_method", "jwt")
				if c.GetHeader("X-API-Key") != "" {
					c.Set("auth_method", "admin_api_key")
				}
				if c.GetHeader("X-Test-Restricted") != "" {
					c.Request = c.Request.WithContext(adminaccess.WithPrincipal(c.Request.Context(), &adminaccess.Principal{}))
				}
			})
			registerChannelMonitorV3AdminRoutes(admin, h, bridge)
			call := func(method, path, auth, body string) *httptest.ResponseRecorder {
				w := httptest.NewRecorder()
				req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
				if auth == "key" {
					req.Header.Set("X-API-Key", "example")
				}
				if auth == "jwt" || auth == "restricted" || auth == "admin-user" {
					req.Header.Set("Authorization", "Bearer example")
				}
				if auth == "admin-user" {
					req.Header.Set("X-Test-Admin-Viewer", "1")
				}
				if auth == "restricted" {
					req.Header.Set("X-Test-Restricted", "1")
				}
				r.ServeHTTP(w, req)
				return w
			}
			adminPrefix := "/admin/channel-monitor-v3"
			assertForwarded := func(w *httptest.ResponseRecorder, path string) {
				t.Helper()
				require.Equal(t, 204, w.Code, w.Body.String())
				require.Equal(t, "/api/v1"+path, w.Header().Get("X-Test-Extension"))
				require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
			}
			for _, suffix := range []string{"/status", "/incidents"} {
				pub, userPath := "/public/channel-monitor-v3"+suffix, "/channel-monitor-v3"+suffix
				if scenario == "ext" {
					assertForwarded(call("GET", pub, "jwt", ""), pub)
					assertForwarded(call("GET", userPath, "jwt", ""), userPath)
				} else {
					require.Equal(t, 404, call("GET", pub, "", "").Code)
					require.Equal(t, 404, call("GET", userPath, "admin-user", "").Code)
				}
				require.Equal(t, 401, call("GET", userPath, "", "").Code)
			}
			for _, path := range []string{"/settings", "/status", "/incidents"} {
				w := call("GET", adminPrefix+path, "jwt", "")
				if scenario == "ext" {
					assertForwarded(w, adminPrefix+path)
				} else {
					require.Equal(t, 404, w.Code, w.Body.String())
				}
			}
			if scenario == "frozen" || scenario == "ext" {
				for _, write := range []struct{ method, path string }{
					{"PUT", "/config"}, {"POST", "/categories"}, {"PUT", "/categories/1"}, {"DELETE", "/categories/1"},
					{"POST", "/components"}, {"PUT", "/components/1"}, {"DELETE", "/components/1"}, {"POST", "/reorder"},
				} {
					w := call(write.method, adminPrefix+write.path, "jwt", `{}`)
					if scenario == "frozen" {
						require.Equal(t, 503, w.Code)
						require.Contains(t, w.Body.String(), "MAINTENANCE_WINDOW")
					} else {
						assertForwarded(w, adminPrefix+write.path)
						for _, auth := range []string{"key", "restricted"} {
							require.Equal(t, 403, call(write.method, adminPrefix+write.path, auth, `{}`).Code)
						}
					}
				}
			}
			mode := call("PUT", adminPrefix+"/mode", "jwt", `{"mode":"v2"}`)
			if scenario == "frozen" {
				require.Equal(t, 503, mode.Code)
				return
			}
			require.Equal(t, 200, mode.Code, mode.Body.String())
			require.Empty(t, mode.Header().Get("X-Test-Extension"))
			require.Equal(t, "v2", settingSvc.GetChannelMonitorRuntime(context.Background()).Mode)
			require.Equal(t, 403, call("GET", "/public/channel-monitor-v3/status", "", "").Code)
		})
	}
}

type monitorV3RouteSettings struct {
	channelMonitorRouteSettingRepoStub
}

func (r *monitorV3RouteSettings) Set(_ context.Context, key, value string) error {
	r.values[key] = value
	return nil
}

func (r *monitorV3RouteSettings) SetMultiple(_ context.Context, values map[string]string) error {
	for k, v := range values {
		r.values[k] = v
	}
	return nil
}
func (r *monitorV3RouteSettings) GetAll(context.Context) (map[string]string, error) {
	return r.values, nil
}

type monitorV3RouteRepo struct {
	service.ChannelMonitorV3Repository
}

func (monitorV3RouteRepo) GetConfig(context.Context) (*service.ChannelMonitorV3Config, error) {
	return nil, service.ErrChannelMonitorV3NotFound
}

func TestChannelMonitorV3PublicRouteGuards(t *testing.T) {
	for _, tc := range []struct {
		name, mode       string
		enabled, backend bool
		want             int
	}{
		{"disabled", "v3", false, false, 403}, {"v2", "v2", true, false, 403},
		{"backend", "v3", true, true, 403}, {"active reaches opt-in", "v3", true, false, 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &monitorV3RouteSettings{channelMonitorRouteSettingRepoStub{values: map[string]string{}}}
			settings := service.NewSettingService(repo, &config.Config{})
			require.NoError(t, settings.UpdateSettings(context.Background(), &service.SystemSettings{ChannelMonitorEnabled: tc.enabled, ChannelMonitorMode: tc.mode, BackendModeEnabled: tc.backend}))
			h := &handler.Handlers{ChannelMonitorV3: handler.NewChannelMonitorV3Handler(service.NewChannelMonitorV3Service(monitorV3RouteRepo{}, nil), nil, settings)}
			r := gin.New()
			registerChannelMonitorV3PublicRoutes(r.Group("/api/v1"), h, settings, nil)
			for _, path := range []string{"/status", "/incidents"} {
				w := httptest.NewRecorder()
				r.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/public/channel-monitor-v3"+path, nil))
				require.Equal(t, tc.want, w.Code)
			}
		})
	}
}

func TestChannelMonitorV3PublicRouteRateLimit(t *testing.T) {
	repo := &monitorV3RouteSettings{channelMonitorRouteSettingRepoStub{values: map[string]string{}}}
	settings := service.NewSettingService(repo, &config.Config{})
	require.NoError(t, settings.UpdateSettings(context.Background(), &service.SystemSettings{ChannelMonitorEnabled: true, ChannelMonitorMode: "v3"}))
	require.NoError(t, settings.SetPanelRateLimitSettings(context.Background(), &service.PanelRateLimitSettings{Enabled: true, UserRPM: 60, HeavyRPM: 20, PublicIPRPM: 1}))
	redisServer := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: redisServer.Addr()})
	t.Cleanup(func() { require.NoError(t, client.Close()) })
	h := &handler.Handlers{ChannelMonitorV3: handler.NewChannelMonitorV3Handler(service.NewChannelMonitorV3Service(monitorV3RouteRepo{}, nil), nil, settings)}
	r := gin.New()
	registerChannelMonitorV3PublicRoutes(r.Group("/api/v1"), h, settings, middleware.NewPanelRateLimiter(client, settings))
	registerChannelMonitorV3UserRoutes(r.Group("/api/v1"), h, settings, nil)
	unauthorized := httptest.NewRecorder()
	r.ServeHTTP(unauthorized, httptest.NewRequest("GET", "/api/v1/channel-monitor-v3/status", nil))
	require.Equal(t, 401, unauthorized.Code)
	for _, want := range []int{404, 429} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/api/v1/public/channel-monitor-v3/status", nil)
		req.RemoteAddr = "8.8.8.8:1234"
		r.ServeHTTP(w, req)
		require.Equal(t, want, w.Code)
	}
}
