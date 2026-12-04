package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type teamTestAuthorizer struct {
	headers []string
	called  bool
}

func (s *teamTestAuthorizer) AuthorizeTeamGatewayKey(_ context.Context, k *service.APIKey, headers []string) (*service.APIKey, error) {
	s.headers, s.called = headers, true
	cloned := *k
	return &cloned, nil
}

func TestTeamGatewayEndpointAdmission(t *testing.T) {
	for _, tc := range []struct {
		method, route, path string
		allowed             bool
	}{
		{http.MethodPost, "/v1/messages", "/v1/messages", true},
		{http.MethodPost, "/v1/chat/completions", "/v1/chat/completions", true},
		{http.MethodPost, "/v1/embeddings", "/v1/embeddings", true},
		{http.MethodPost, "/v1/responses", "/v1/responses", true},
		{http.MethodGet, "/backend-api/codex/responses", "/backend-api/codex/responses", true},
		{http.MethodPost, "/openai/v1/responses", "/openai/v1/responses", true},
		{http.MethodPost, "/v1/responses/*subpath", "/v1/responses/compact", true},
		{http.MethodPost, "/v1/responses/*subpath", "/v1/responses/foo/cancel", false},
		{http.MethodPost, "/images/generations", "/images/generations", true},
		{http.MethodPost, "/v1/images/batches", "/v1/images/batches", false},
		{http.MethodPost, "/v1/images/generations/async", "/v1/images/generations/async", false},
		{http.MethodGet, "/v1/models", "/v1/models", true},
		{http.MethodGet, "/antigravity/models", "/antigravity/models", true},
		{http.MethodGet, "/v1/usage", "/v1/usage", true},
		{http.MethodGet, "/v1/sub2api/billing", "/v1/sub2api/billing", true},
		{http.MethodGet, "/antigravity/v1beta/models/:model", "/antigravity/v1beta/models/gemini", true},
		{http.MethodPost, "/v1beta/models/*modelAction", "/v1beta/models/gemini:generateContent", true},
		{http.MethodPost, "/v1beta/models/*modelAction", "/v1beta/models/gemini:batchGenerateContent", false},
		{http.MethodPost, "/v1beta/interactions", "/v1beta/interactions", false},
		{http.MethodPost, "/v1/videos/edits", "/v1/videos/edits", false},
		{http.MethodPost, "/videos/tasks", "/videos/tasks", false},
		{http.MethodGet, "/realtime", "/realtime", false},
		{http.MethodPost, "/backend-api/codex/realtime/calls", "/backend-api/codex/realtime/calls", false},
		{http.MethodPost, "/v1/live", "/v1/live", false},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			auth := &teamTestAuthorizer{}
			router := gin.New()
			key := &service.APIKey{Team: &service.APIKeyTeamSnapshot{TeamID: 1}}
			router.Handle(tc.method, tc.route, func(c *gin.Context) {
				admitted, next := teamGate.AdmitAPIKey(c, key, auth)
				if next {
					require.NotSame(t, key, admitted)
					for name := range c.Request.Header {
						require.False(t, strings.HasPrefix(strings.ToLower(name), "x-"))
					}
					c.Status(http.StatusNoContent)
				}
			})
			r := httptest.NewRequest(tc.method, tc.path, nil)
			r.Header.Set("X-Sub2-Project", "project1")
			r.Header.Set("X-Team-Project", "project1")
			r.Header.Set("X-Sub2-Cost-Center", "spoof")
			r.Header["x-cost-center"] = []string{"spoof"}
			res := httptest.NewRecorder()
			router.ServeHTTP(res, r)
			if tc.allowed {
				require.Equal(t, http.StatusNoContent, res.Code)
				require.Equal(t, []string{"project1", "project1"}, auth.headers)
			} else {
				require.Equal(t, http.StatusForbidden, res.Code)
				require.Contains(t, res.Body.String(), "TEAM_ENDPOINT_NOT_SUPPORTED")
			}
			require.Equal(t, tc.allowed, auth.called)
		})
	}
}

func TestTeamGatewayRejectsMissingBinding(t *testing.T) {
	for _, key := range []*service.APIKey{{Key: "sk-team-example"}, {User: &service.User{Email: "team-principal-1@team.sub2api.invalid"}}} {
		router := gin.New()
		router.POST("/v1/responses", func(c *gin.Context) { _, next := teamGate.AdmitAPIKey(c, key, nil); require.False(t, next) })
		res := httptest.NewRecorder()
		router.ServeHTTP(res, httptest.NewRequest(http.MethodPost, "/v1/responses", nil))
		require.Equal(t, http.StatusForbidden, res.Code)
	}
}

type teamTestSettings struct {
	service.SettingRepository
	flag string
}

func (s teamTestSettings) GetValue(context.Context, string) (string, error) { return s.flag, nil }

func TestTeamGatewayActualHTTPAndGoogleAuth(t *testing.T) {
	const credential = "sk-team-fixture-key"
	groupID := int64(10)
	key := &service.APIKey{ID: 42, Key: credential, Status: service.StatusActive, UserID: 50, GroupID: &groupID,
		User:  &service.User{ID: 50, Status: service.StatusActive, Balance: 10},
		Group: &service.Group{ID: groupID, Status: service.StatusActive, Platform: service.PlatformGemini},
		Team: &service.APIKeyTeamSnapshot{TeamID: 7, TeamStatus: service.StatusActive, BindingStatus: service.StatusActive, KeyScope: "service",
			Binding: service.TeamScopeLimits{AllowedModels: []string{"gemini"}}}}
	repo := fakeAPIKeyRepo{getByKey: func(_ context.Context, raw string) (*service.APIKey, error) {
		require.Equal(t, credential, raw)
		fresh := *key
		return &fresh, nil
	}}
	for _, tc := range []struct {
		name, route, path, body, reason string
		google, simple, disabled        bool
		status                          int
	}{
		{"HTTP model allowed", "/v1/chat/completions", "/v1/chat/completions", `{"model":"gemini"}`, "", false, false, false, 204},
		{"HTTP all model candidates", "/v1/chat/completions", "/v1/chat/completions", `{"model":"gemini","Model":"denied"}`, "denied", false, false, false, 404},
		{"Google generation", "/v1beta/models/*modelAction", "/v1beta/models/gemini:streamGenerateContent", `{}`, "", true, false, false, 204},
		{"Google rejects nonbillable action", "/v1beta/models/*modelAction", "/v1beta/models/gemini:batchGenerateContent", `{}`, "TEAM_ENDPOINT_NOT_SUPPORTED", true, false, false, 403},
		{"Google SimpleMode cannot bypass", "/v1beta/models/*modelAction", "/v1beta/models/gemini:generateContent", `{}`, "TEAM_ENDPOINT_NOT_SUPPORTED", true, true, false, 403},
		{"HTTP disabled feature", "/v1/messages", "/v1/messages", `{}`, "TEAM_WORKSPACE_DISABLED", false, false, true, 403},
		{"HTTP live denied", "/v1/live", "/v1/live", `{}`, "TEAM_ENDPOINT_NOT_SUPPORTED", false, false, false, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{RunMode: config.RunModeStandard}
			if tc.simple {
				cfg.RunMode = config.RunModeSimple
			}
			flag := "true"
			if tc.disabled {
				flag = "false"
			}
			settings := service.NewSettingService(teamTestSettings{flag: flag}, cfg)
			keys := service.ProvideAPIKeyService(repo, nil, nil, nil, nil, nil, cfg, nil, nil, nil, settings)
			auth := gin.HandlerFunc(NewAPIKeyAuthMiddleware(keys, nil, cfg))
			if tc.google {
				auth = APIKeyAuthGoogle(keys, cfg)
			}
			router := gin.New()
			router.POST(tc.route, auth, GatewayGroupModelAllowlist(), func(c *gin.Context) {
				loaded, present := GetAPIKeyFromContext(c)
				require.True(t, present)
				require.NotNil(t, loaded.TeamAttribution)
				for _, name := range []string{"X-Sub2-Project", "X-Team-Project", "X-Sub2-Cost-Center", "X-Cost-Center"} {
					require.Empty(t, c.GetHeader(name))
				}
				c.Status(204)
			})
			req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
			req.Header.Set("Authorization", "Bearer "+credential)
			req.Header.Set("Content-Type", "application/json")
			for _, name := range []string{"X-Sub2-Project", "X-Team-Project", "X-Sub2-Cost-Center", "X-Cost-Center"} {
				req.Header.Set(name, "ignore invalid project!")
			}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			require.Equal(t, tc.status, w.Code, w.Body.String())
			require.Contains(t, w.Body.String(), tc.reason)
		})
	}
}
