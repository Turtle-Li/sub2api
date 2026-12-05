package routes

import (
	"context"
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

type rewardsRouteFacts struct{}

func (rewardsRouteFacts) GetByID(_ context.Context, id int64) (*service.User, error) {
	role := service.RoleUser
	if id == 8 {
		role = service.RoleAdmin
	}
	return &service.User{ID: id, Role: role, Status: service.StatusActive}, nil
}

func (rewardsRouteFacts) Get(context.Context, int64) (*service.Membership, error) {
	return &service.Membership{}, nil
}

func (rewardsRouteFacts) GetByUserID(context.Context, int64) (map[int64]float64, error) {
	return nil, nil
}

func TestExtRewardsRoutingWhitelistAndMaintenance(t *testing.T) {
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Sub2-Ext-Assertion") == "" || r.Header.Get("Authorization") != "" || r.Header.Get("X-API-Key") != "" {
			t.Error("extension did not receive a sanitized signed request")
		}
		w.Header().Set("X-Test-Extension", r.URL.Path)
		w.WriteHeader(204)
	}))
	t.Cleanup(remote.Close)
	userGET := []string{"overview", "credits", "lottery", "farm", "minigames", "cards"}
	userPOST := []string{"challenge", "checkin", "lottery/draw", "farm/plant", "farm/water", "farm/harvest", "farm/clear-pest", "farm/exchange", "minigames/score", "minigames/claim", "cards/mark-seen", "cards/packs/open", "cards/salvage", "cards/holo", "cards/showcase"}
	adminGET := []string{"config", "cards/catalog", "cards/stats", "cards/users/9"}
	adminPUT := []string{"config", "cards/catalog/example"}
	adminPOST := []string{"cards/catalog", "cards/grants"}
	retainedPOST := []string{"grants", "buckets/4/revoke"}
	for _, scenario := range []string{"disabled", "core", "frozen", "ext"} {
		t.Run(scenario, func(t *testing.T) {
			state := scenario
			if scenario == "disabled" {
				state = "ext"
			}
			cfg := config.ExtBridgeConfig{Enabled: scenario != "disabled", TargetBaseURL: remote.URL, BridgeServiceName: "core-bridge", BridgeSecret: strings.Repeat("b", 32), TimeoutSec: 2,
				CircuitFailureThreshold: 5, CircuitOpenSec: 15, Modules: map[string]config.ExtBridgeModuleConfig{"rewards": {State: state}}}
			facts := rewardsRouteFacts{}
			bridge := middleware.NewExtBridgeProxy(cfg, facts, facts, facts)
			r := gin.New()
			h := handler.NewRewardsHandler(nil)
			v1 := r.Group("/api/v1")
			registerRewardsUserRoutes(v1.Group("", func(c *gin.Context) {
				if c.GetHeader("Authorization") == "" {
					c.AbortWithStatus(http.StatusUnauthorized)
					return
				}
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 9})
				c.Set(string(middleware.ContextKeyUserRole), service.RoleUser)
				c.Next()
			}), h, bridge)
			registerRewardsAdminRoutes(v1.Group("/admin", func(c *gin.Context) {
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 8})
				c.Set(string(middleware.ContextKeyUserRole), service.RoleAdmin)
				switch {
				case c.GetHeader("X-API-Key") != "":
					c.Set("auth_method", "admin_api_key")
				case c.GetHeader("Authorization") != "":
					c.Set("auth_method", "jwt")
					if c.GetHeader("X-Test-Restricted") != "" {
						c.Request = c.Request.WithContext(adminaccess.WithPrincipal(c.Request.Context(), &adminaccess.Principal{}))
					}
				default:
					c.Set(string(middleware.ContextKeyUserRole), service.RoleUser)
				}
				c.Next()
			}), h, bridge)
			call := func(method, path, auth, body string) *httptest.ResponseRecorder {
				w := httptest.NewRecorder()
				req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
				if auth == "jwt" || auth == "restricted" {
					req.Header.Set("Authorization", "Bearer test")
				}
				if auth == "key" {
					req.Header.Set("X-API-Key", "test")
				}
				if auth == "restricted" {
					req.Header.Set("X-Test-Restricted", "1")
				}
				r.ServeHTTP(w, req)
				return w
			}
			assertMovedToExt := func(w *httptest.ResponseRecorder, label string) {
				t.Helper()
				require.Equal(t, http.StatusServiceUnavailable, w.Code, label+": "+w.Body.String())
				require.Contains(t, w.Body.String(), "MODULE_MOVED_TO_EXT", label)
				require.Equal(t, "no-store", w.Header().Get("Cache-Control"), label)
				require.Empty(t, w.Header().Get("X-Test-Extension"), label)
			}
			switch scenario {
			case "frozen":
				for _, tc := range []struct {
					method, prefix string
					paths          []string
				}{
					{"POST", "/rewards/", userPOST}, {"POST", "/admin/rewards/", adminPOST}, {"POST", "/admin/rewards/", retainedPOST}, {"PUT", "/admin/rewards/", adminPUT},
				} {
					for _, path := range tc.paths {
						w := call(tc.method, tc.prefix+path, "jwt", `{}`)
						require.Equal(t, 503, w.Code, path)
						require.Contains(t, w.Body.String(), "MAINTENANCE_WINDOW")
					}
				}
				for _, path := range userGET {
					assertMovedToExt(call("GET", "/rewards/"+path, "jwt", ""), path)
				}
				for _, path := range adminGET {
					assertMovedToExt(call("GET", "/admin/rewards/"+path, "jwt", ""), path)
				}
				require.Equal(t, 401, call("GET", "/rewards/overview", "", "").Code)
				require.Equal(t, 403, call("GET", "/admin/rewards/config", "", "").Code)
				require.Equal(t, 400, call("GET", "/admin/rewards/buckets?user_id=bad", "key", "").Code)
				return
			case "disabled", "core":
				for _, tc := range []struct {
					method, prefix string
					paths          []string
				}{
					{"GET", "/rewards/", userGET}, {"POST", "/rewards/", userPOST}, {"GET", "/admin/rewards/", adminGET}, {"POST", "/admin/rewards/", adminPOST}, {"PUT", "/admin/rewards/", adminPUT},
				} {
					for _, path := range tc.paths {
						url := tc.prefix + path
						assertMovedToExt(call(tc.method, url, "jwt", `{}`), url)
						if tc.prefix == "/admin/rewards/" {
							require.Equal(t, 403, call(tc.method, url, "restricted", `{}`).Code, url)
							require.Equal(t, 403, call(tc.method, url, "", `{}`).Code, url)
						}
					}
				}
				for _, path := range retainedPOST {
					require.Equal(t, 400, call("POST", "/admin/rewards/"+path, "key", `{`).Code, path)
				}
				require.Equal(t, 400, call("GET", "/admin/rewards/buckets?user_id=bad", "key", "").Code)
				require.Equal(t, 403, call("GET", "/admin/rewards/stats", "restricted", "").Code)
				return
			}
			for _, tc := range []struct {
				method, prefix string
				paths          []string
			}{
				{"GET", "/rewards/", userGET}, {"POST", "/rewards/", userPOST}, {"GET", "/admin/rewards/", adminGET}, {"POST", "/admin/rewards/", adminPOST}, {"PUT", "/admin/rewards/", adminPUT},
			} {
				for _, path := range tc.paths {
					url := tc.prefix + path
					w := call(tc.method, url, "jwt", `{}`)
					require.Equal(t, 204, w.Code, url)
					require.Equal(t, "/api/v1"+url, w.Header().Get("X-Test-Extension"))
					if tc.prefix == "/admin/rewards/" {
						require.Equal(t, 403, call(tc.method, url, "key", `{}`).Code, url)
						require.Equal(t, 403, call(tc.method, url, "restricted", `{}`).Code, url)
					}
				}
			}
			for _, path := range retainedPOST {
				require.Equal(t, 400, call("POST", "/admin/rewards/"+path, "key", `{`).Code)
			}
			require.Equal(t, 400, call("GET", "/admin/rewards/buckets?user_id=bad", "key", "").Code)
			require.Equal(t, 403, call("GET", "/admin/rewards/stats", "restricted", "").Code)
			require.Equal(t, 413, call("POST", "/rewards/checkin", "jwt", strings.Repeat("x", (16<<10)+1)).Code)
			require.Equal(t, 413, call("PUT", "/admin/rewards/config", "jwt", strings.Repeat("x", (256<<10)+1)).Code)
			require.Equal(t, 404, call("GET", "/admin/rewards/not-allowlisted", "jwt", "").Code)
		})
	}
}
