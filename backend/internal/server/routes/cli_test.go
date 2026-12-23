package routes

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/useraccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

type cliTestAuthenticator struct{ scopes []string }

func (a *cliTestAuthenticator) Authenticate(context.Context, string) (*service.CLIPrincipal, error) {
	return &service.CLIPrincipal{User: &service.User{ID: 7, Role: service.RoleAdmin, Email: "private@example.org"}, Grant: &service.CLIOAuthGrant{ID: "grant", DeviceName: "cli-test", Resource: service.CLIResource, Scopes: a.scopes, ExpiresAt: time.Now().Add(time.Hour)}}, nil
}
func TestCLIReadRouteScopeMatrix(t *testing.T) {
	r := gin.New()
	cfg := &config.Config{}
	h := mcpRouteHandlers()
	h.CLIOAuth = handler.NewCLIOAuthHandler(nil, nil, nil, cfg)
	a := &cliTestAuthenticator{}
	g := r.Group("/cli/v1", middleware.CLIOAuthAuth(a))
	registerCLIReadRoutes(g, h, nil, nil, nil, cfg)
	require.Len(t, r.Routes(), 22)
	require.True(t, slices.ContainsFunc(r.Routes(), func(route gin.RouteInfo) bool { return route.Path == "/cli/v1/video/models" }))
	for _, route := range r.Routes() {
		require.Equal(t, "GET", route.Method)
		path := strings.NewReplacer(":id", "test", ":custom_id", "1", ":voice_id", "1").Replace(route.Path)
		want := useraccess.AccountRead
		switch {
		case strings.Contains(path, "/canvases"):
			want = useraccess.CanvasRead
		case strings.Contains(path, "/video/"):
			want = useraccess.VideoRead
		case strings.Contains(path, "/image/"):
			want = useraccess.ImageRead
		case strings.Contains(path, "/voices"):
			want = useraccess.VoiceRead
		}
		for _, scope := range useraccess.SupportedScopes() {
			if scope == want {
				continue
			}
			a.scopes = []string{scope}
			req := httptest.NewRequest("GET", path, nil)
			req.Header.Set("Authorization", "Bearer s2cli_at_test")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			require.Equal(t, 403, w.Code, path)
			require.Contains(t, w.Body.String(), "CLI_SCOPE_REQUIRED")
		}
	}
	for _, token := range []string{"", "Bearer web.jwt.token", "Bearer sk-secret", "Bearer mcp_at_opaque", "Bearer s2cli_rt_refresh"} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/cli/v1/me", nil)
		req.Header.Set("Authorization", token)
		r.ServeHTTP(w, req)
		require.Equal(t, 401, w.Code)
		require.Contains(t, w.Body.String(), "INVALID_CLI_TOKEN")
	}
	a.scopes = []string{useraccess.AccountRead}
	req := httptest.NewRequest("GET", "/cli/v1/me", nil)
	req.Header.Set("Authorization", "Bearer s2cli_at_test")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), "cli-test")
	require.Contains(t, w.Body.String(), `"currency":"CNY"`)
	require.Contains(t, w.Body.String(), `"permanent_balance":`)
	require.NotContains(t, w.Body.String(), "private@example.org")
	require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
}

func TestCLIPublicProtocol(t *testing.T) {
	r := gin.New()
	h := mcpRouteHandlers()
	cfg := &config.Config{}
	cfg.Server.FrontendURL = "https://panel.example"
	h.CLIOAuth = handler.NewCLIOAuthHandler(service.NewCLIOAuthService(nil, nil), nil, nil, cfg)
	mr := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = db.Close() })
	RegisterCLIRoutes(r, r.Group("/api/v1"), h, mcpRouteNext, nil, nil, nil, nil, cfg, db)
	call := func(method, path, body, auth string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/v1/cli/oauth/"+path, strings.NewReader(body))
		req.Host = "untrusted.example"
		req.Header.Set("Origin", "https://other.example")
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	w := call("GET", "metadata", "", "")
	require.Equal(t, 200, w.Code)
	var data map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &data))
	require.Equal(t, service.CLIResource, data["resource"])
	require.Equal(t, "https://panel.example/api/v1/cli/oauth/token", data["token_endpoint"])
	require.NotContains(t, data, "data")
	require.Equal(t, 404, call("POST", "register", "", "").Code)
	for _, path := range []string{"token", "revoke"} {
		for _, req := range []struct{ form, auth string }{{"client_secret=", ""}, {"client_id=sub2_cli", "Basic xx"}, {"client_id=sub2_cli&client_id=sub2_cli", ""}} {
			require.Equal(t, 400, call("POST", path, req.form, req.auth).Code)
		}
	}
	w = call("POST", "revoke", url.Values{"client_id": {service.CLIClientID}, "token": {"unknown"}}.Encode(), "")
	require.Equal(t, 200, w.Code)
	require.JSONEq(t, "{}", w.Body.String())
	cfg.Server.FrontendURL = ""
	require.Equal(t, 503, call("GET", "metadata", "", "").Code)
	for range 60 {
		w = call("GET", "metadata", "", "")
	}
	require.Equal(t, 429, w.Code)
	for _, path := range []string{"/cli/skill.md", "/api/v1/cli/skill.md"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		require.Equal(t, 429, w.Code, "both public aliases must share the OAuth IP budget")
	}
	// Unauthenticated /api/v1/cli/v1 requests must fail auth before CLIVersionHeaders runs.
	unauth := httptest.NewRecorder()
	r.ServeHTTP(unauth, httptest.NewRequest("GET", "/api/v1/cli/v1/me", nil))
	require.Equal(t, 401, unauth.Code)
	require.Empty(t, unauth.Header().Get("X-TTAI-Skill-Version"))
	require.Empty(t, unauth.Header().Get("X-TTAI-CLI-Latest"))
}

func TestCLISkillBootstrap(t *testing.T) {
	const placeholder = "<TTAPI_BASE_URL>"
	for _, tc := range []struct{ name, front, api, want string }{
		{"api wins", "https://panel.example/ui", "https://api.example:8443/v1", "https://api.example:8443"},
		{"frontend only", "https://panel.example/ui", "", "https://panel.example"},
		{"api only", "", "https://api.example", "https://api.example"},
		{"no configuration", "", "", placeholder},
		{"invalid configuration", "", "http://insecure.example", placeholder},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := gin.New()
			cfg := &config.Config{}
			settings := service.NewSettingService(&channelMonitorRouteSettingRepoStub{values: map[string]string{
				service.SettingKeyAPIBaseURL: tc.api, service.SettingKeyFrontendURL: tc.front,
			}}, cfg)
			h := mcpRouteHandlers()
			h.CLIOAuth = handler.NewCLIOAuthHandler(nil, nil, settings, cfg)
			db := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
			t.Cleanup(func() { _ = db.Close() })
			RegisterCLIRoutes(r, r.Group("/api/v1"), h, mcpRouteNext, nil, nil, nil, nil, cfg, db)
			for _, path := range []string{"/cli/skill.md", "/api/v1/cli/skill.md"} {
				req := httptest.NewRequest("GET", path, nil)
				req.Host = "forged.example"
				req.Header.Set("Origin", "https://origin.example")
				req.Header.Set("X-Forwarded-Host", "forwarded.example")
				w := httptest.NewRecorder()
				r.ServeHTTP(w, req)
				require.Equal(t, 200, w.Code)
				require.Equal(t, "text/markdown; charset=utf-8", w.Header().Get("Content-Type"))
				require.Equal(t, "public, max-age=60", w.Header().Get("Cache-Control"))
				body := w.Body.String()
				for _, want := range []string{`ttapi login --base-url "` + tc.want + `"`, "command -v ttapi", "ttapi auth status --json", "ttapi capabilities --json", "ttapi me --json", "ttapi canvas create", "ttapi image generate", "ttapi video generate", "ttapi tts generate", "ttapi voice clone", "credentials.json", "COS", "Bearer", "--dry-run", `retry_policy: "poll_only"`, "Idempotency-Key", "`llm`", "`image`", "`video`", "`audio_tts`", "`voice_enroll`", "permanent_balance_only"} {
					require.Contains(t, body, want)
				}
				require.NotContains(t, body, "sub2")
				require.NotContains(t, body, "Sub2")
				require.NotContains(t, body, "SUB2")
				for _, untrusted := range []string{"forged.example", "origin.example", "forwarded.example"} {
					require.NotContains(t, body, untrusted)
				}
			}
		})
	}
}
