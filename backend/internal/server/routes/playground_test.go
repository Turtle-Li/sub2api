package routes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type playgroundRouteKeys struct {
	service.APIKeyRepository
	keys    map[int64]*service.APIKey
	touches int
}

func (r *playgroundRouteKeys) GetByID(_ context.Context, id int64) (*service.APIKey, error) {
	if key := r.keys[id]; key != nil {
		copy := *key
		return &copy, nil
	}
	return nil, service.ErrAPIKeyNotFound
}

func (r *playgroundRouteKeys) UpdateLastUsed(context.Context, int64, time.Time) error {
	r.touches++
	return nil
}

type playgroundRouteAudit struct {
	service.AuditLogRepository
	entries []*service.AuditLog
}

func (r *playgroundRouteAudit) BatchInsert(_ context.Context, entries []*service.AuditLog) (int64, error) {
	r.entries = append(r.entries, entries...)
	return int64(len(entries)), nil
}

func playgroundRouteSubject(c *gin.Context) {
	if c.GetHeader("Authorization") != "Bearer test-panel-session" {
		middleware.AbortWithError(c, 401, "UNAUTHORIZED", "Login required")
		return
	}
	c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7, Concurrency: 4})
	c.Next()
}

func playgroundRouteRequest(g *gin.Engine, method, path, body string, authed bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if authed {
		r.Header.Set("Authorization", "Bearer test-panel-session")
	}
	w := httptest.NewRecorder()
	g.ServeHTTP(w, r)
	return w
}

func TestPlaygroundRegisteredIsolationAndGroupAdmission(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{RunMode: config.RunModeSimple}
	user := &service.User{ID: 7, Status: service.StatusActive, Role: service.RoleUser, Balance: 1}
	other := &service.User{ID: 8, Status: service.StatusActive}
	text := &service.Group{ID: 10, Platform: service.PlatformOpenAI, Status: service.StatusActive, Hydrated: true}
	key := func(id int64, group *service.Group) *service.APIKey {
		k := &service.APIKey{ID: id, UserID: user.ID, User: user, Key: "test-normal-credential", Status: service.StatusActive, Group: group}
		if group != nil {
			k.GroupID = &group.ID
		}
		return k
	}
	repo := &playgroundRouteKeys{keys: map[int64]*service.APIKey{1: key(1, text), 2: key(2, text), 3: key(3, nil), 4: key(4, text), 5: key(5, text)}}
	repo.keys[1].Status = "inactive"
	repo.keys[2].Key = service.StudioAgentLedgerPrefix + "test"
	repo.keys[4].UserID, repo.keys[4].User = other.ID, other
	repo.keys[5].User = other // Reject inconsistent owner/loaded-user rows too.
	for i, models := range [][]string{
		{service.MuseImageModel, service.MuseVideoModel},
		{service.KlingVideoModel, service.GoodPutH3Model}, {service.KlingVideoModel}, {service.GoodPutH3Model},
		{service.GoodPutWanVideoModel}, {service.HiAPISeedanceMiniModel}, {"gpt-image-2"},
	} {
		id := int64(i + 10)
		repo.keys[id] = key(id, &service.Group{ID: id + 100, Platform: service.PlatformOpenAI, Status: service.StatusActive,
			Hydrated: true, AllowImageGeneration: true, SubscriptionType: service.SubscriptionTypeStandard,
			ModelAllowlist: service.GroupModelAllowlist{Enabled: true, Models: models}})
	}
	keys := service.NewAPIKeyService(repo, nil, nil, nil, nil, nil, cfg)
	h := &handler.Handlers{APIKey: handler.NewAPIKeyHandler(keys), Usage: &handler.UsageHandler{}, ModelPlaza: &handler.ModelPlazaHandler{}}
	auditRepo := &playgroundRouteAudit{}
	audits := service.NewAuditLogService(auditRepo, nil)
	audits.Start()
	t.Cleanup(audits.Stop)
	g := gin.New()
	RegisterPlaygroundRoutes(g.Group("/api/v1"), h, playgroundRouteSubject, middleware.NewAuditLogMiddleware(audits),
		nil, keys, nil, nil, nil, nil, cfg, nil)
	const base = "/api/v1/playground"
	invocations := []string{"/v1/chat/completions", "/v1/responses", "/v1/messages", "/v1beta/models/gemini-3.1-pro:generateContent"}
	for _, suffix := range invocations {
		w := playgroundRouteRequest(g, http.MethodPost, base+"/keys/1"+suffix, `{}`, false)
		require.Equal(t, 404, w.Code, suffix)
		require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
	}
	for _, p := range []struct{ method, path string }{
		{"GET", "/catalog"},
		{"GET", "/wallet/catalog"},
		{"POST", "/wallet/v1/responses"},
		{"POST", "/wallet/v1/messages"},
		{"POST", "/wallet/v1beta/models/gemini-4-neon:streamGenerateContent"},
		{"POST", "/keys"},
		{"GET", "/usage/invalid"},
	} {
		w := playgroundRouteRequest(g, p.method, base+p.path, `{}`, false)
		require.Equal(t, 404, w.Code, p.path)
		require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
	}
	cfg.Gateway.PlaygroundEnabled = true
	require.Equal(t, 401, playgroundRouteRequest(g, "GET", base+"/catalog", "", false).Code)
	require.Equal(t, 401, playgroundRouteRequest(g, "GET", base+"/wallet/catalog", "", false).Code)
	require.Equal(t, 401, playgroundRouteRequest(g, "POST", base+"/wallet/v1/responses", `{}`, false).Code)
	require.Equal(t, 401, playgroundRouteRequest(g, "POST", base+"/wallet/v1/messages", `{}`, false).Code)
	require.Equal(t, 401, playgroundRouteRequest(g, "POST", base+"/wallet/v1beta/models/gemini-4-neon:streamGenerateContent", `{}`, false).Code)
	walletCatalogResp := playgroundRouteRequest(g, "GET", base+"/wallet/catalog", "", true)
	require.Equal(t, 200, walletCatalogResp.Code)
	require.Contains(t, walletCatalogResp.Body.String(), `"enabled":false`)
	walletInvokeResp := playgroundRouteRequest(g, "POST", base+"/wallet/v1/responses", `{"model":"gpt-5.4","input":"hi"}`, true)
	require.Equal(t, 503, walletInvokeResp.Code)
	require.NotEmpty(t, walletInvokeResp.Header().Get("X-Client-Request-ID"))
	walletAnthropicResp := playgroundRouteRequest(g, "POST", base+"/wallet/v1/messages", `{"model":"claude-sonnet-5-6","messages":[{"role":"user","content":"hi"}]}`, true)
	require.Equal(t, 503, walletAnthropicResp.Code)
	require.NotEmpty(t, walletAnthropicResp.Header().Get("X-Client-Request-ID"))
	walletGeminiResp := playgroundRouteRequest(g, "POST", base+"/wallet/v1beta/models/gemini-4-neon:streamGenerateContent", `{"contents":[]}`, true)
	require.Equal(t, 503, walletGeminiResp.Code)
	require.NotEmpty(t, walletGeminiResp.Header().Get("X-Client-Request-ID"))
	walletGeminiBadAction := playgroundRouteRequest(g, "POST", base+"/wallet/v1beta/models/gemini-4-neon:predict", `{}`, true)
	require.Equal(t, 400, walletGeminiBadAction.Code)
	for _, suffix := range invocations {
		w := playgroundRouteRequest(g, "POST", base+"/keys/1"+suffix, `{"model":"text","input":"PRIVATE-PROMPT"}`, true)
		require.Equal(t, 401, w.Code)
		require.Contains(t, w.Body.String(), "API_KEY_DISABLED")
	}
	for _, id := range []string{"4", "5", "999"} {
		w := playgroundRouteRequest(g, "POST", base+"/keys/"+id+invocations[0], `{}`, true)
		require.Equal(t, 404, w.Code)
		require.Contains(t, w.Body.String(), "API_KEY_NOT_FOUND")
	}
	w := playgroundRouteRequest(g, "POST", base+"/keys/2"+invocations[0], `{}`, true)
	require.Equal(t, 403, w.Code)
	require.Contains(t, w.Body.String(), "STUDIO_AGENT_ONLY")
	for _, id := range []string{"3", "10", "11", "12", "13", "14", "15", "16"} {
		w := playgroundRouteRequest(g, "POST", base+"/keys/"+id+invocations[0], `{}`, true)
		require.Equal(t, 403, w.Code, id)
		require.Contains(t, w.Body.String(), "PLAYGROUND_GROUP_NOT_SUPPORTED")
	}
	require.Equal(t, 0, repo.touches)
	require.Equal(t, 400, playgroundRouteRequest(g, "POST", base+"/keys", `{"group_id":0}`, true).Code)
	require.Equal(t, 413, playgroundRouteRequest(g, "POST", base+"/keys", strings.Repeat("x", 4097), true).Code)
	// Stop drains accepted audit writes before examining the repository.
	audits.Stop()
	require.Len(t, auditRepo.entries, 2)
	for _, event := range auditRepo.entries {
		require.Equal(t, base+"/keys", event.Path)
		require.NotContains(t, event.RequestBody, "PRIVATE-PROMPT")
	}
}

func TestPlaygroundInvocationProtocolsAndCredentialBoundary(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{RunMode: config.RunModeSimple}
	cfg.Gateway.PlaygroundEnabled = true
	user := &service.User{ID: 7, Status: service.StatusActive}
	group := &service.Group{ID: 2, Platform: service.PlatformAntigravity, Status: service.StatusActive, Hydrated: true}
	key := &service.APIKey{ID: 1, UserID: user.ID, User: user, GroupID: &group.ID, Group: group, Status: service.StatusActive}
	repo := &playgroundRouteKeys{keys: map[int64]*service.APIKey{1: key}}
	keys := service.NewAPIKeyService(repo, nil, nil, nil, nil, nil, cfg)
	g := gin.New()
	invoke := g.Group("/api/v1/playground/keys/:key_id", middleware.PlaygroundEnabledGuard(cfg), playgroundRouteSubject,
		middleware.PlaygroundRequestID(), handler.InboundEndpointMiddleware(), middleware.PlaygroundSessionKeyAuth(keys, nil, cfg))
	endpoint := func(c *gin.Context) {
		platform, _ := middleware.GetForcePlatformFromContext(c)
		require.Empty(t, c.GetHeader("Authorization"))
		require.Empty(t, c.GetHeader("X-Api-Key"))
		require.NotContains(t, c.Request.UserAgent(), "claude-cli/")
		c.Header("Cache-Control", "no-cache") // The reused SSE endpoint often does this.
		c.JSON(200, gin.H{"force_platform": platform, "endpoint": handler.GetInboundEndpoint(c)})
	}
	registerPlaygroundInvocations(invoke, nil, nil, middleware.PlaygroundTextModelGuard(nil),
		playgroundInvokeHandlers{chat: endpoint, responses: endpoint, messages: endpoint, gemini: endpoint})
	for _, tc := range []struct {
		platform, path, body, force, endpoint string
		code                                  int
	}{
		{service.PlatformAntigravity, "/v1beta/models/gemini-3.1-pro:generateContent", `{}`, service.PlatformAntigravity, "/v1beta/models", 200},
		{service.PlatformGemini, "/v1beta/models/gemini-3.1-pro:streamGenerateContent", `{}`, "", "/v1beta/models", 200},
		{service.PlatformAntigravity, "/v1/messages", `{"model":"claude-sonnet-4-6"}`, "", "/v1/messages", 200},
		{service.PlatformOpenAI, "/v1/chat/completions", `{"model":"gpt-5.4"}`, "", "/v1/chat/completions", 200},
		{service.PlatformOpenAI, "/v1/responses", `{"model":"gpt-5.4"}`, "", "/v1/responses", 200},
		{service.PlatformGemini, "/v1beta/models/gemini-3.1-pro:countTokens", `{}`, "", "", 400},
		{service.PlatformGemini, "/v1beta/models/gemini-2.5-flash-preview-tts:generateContent", `{}`, "", "", 403},
		{service.PlatformGemini, "/v1beta/models/gemini-3.1-pro:generateContent", `{"generationConfig":{"responseModalities":["AUDIO"]}}`, "", "", 403},
		{service.PlatformOpenAI, "/v1/responses", `{"model":"gpt-5.4","tools":[{"type":"image_generation"}]}`, "", "", 403},
		{service.PlatformOpenAI, "/v1/chat/completions", `{"model":"gpt-5.4","model":"gpt-5.4"}`, "", "", 400},
	} {
		group.Platform = tc.platform
		r := httptest.NewRequest("POST", "/api/v1/playground/keys/1"+tc.path, strings.NewReader(tc.body))
		r.Header.Set("Authorization", "Bearer test-panel-session")
		r.Header.Set("X-Api-Key", "test-other-key")
		r.Header.Set("User-Agent", "claude-cli/9.9.9")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		require.Equal(t, tc.code, w.Code, w.Body.String())
		if tc.code == 200 {
			require.Contains(t, w.Body.String(), `"force_platform":"`+tc.force+`"`)
			require.Contains(t, w.Body.String(), `"endpoint":"`+tc.endpoint+`"`)
			require.Equal(t, "private, no-store", w.Result().Header.Get("Cache-Control"))
		}
		if strings.Contains(tc.path, ":countTokens") {
			require.Contains(t, w.Body.String(), "INVALID_ACTION")
		}
	}
	require.Equal(t, 1, repo.touches, "admitted keys go through the real TouchLastUsed service")
}

func TestPlaygroundStandardAdmissionBeforeDispatch(t *testing.T) {
	cfg := &config.Config{RunMode: config.RunModeStandard}
	cfg.Gateway.PlaygroundEnabled = true
	expired := time.Now().Add(-time.Hour)
	for _, tc := range []struct {
		name, code string
		status     int
		change     func(*service.APIKey)
	}{
		{"balance", "INSUFFICIENT_BALANCE", 403, func(key *service.APIKey) { key.User.Balance = 0 }},
		{"expired", "API_KEY_EXPIRED", 403, func(key *service.APIKey) { key.ExpiresAt = &expired }},
		{"quota", "API_KEY_QUOTA_EXHAUSTED", 429, func(key *service.APIKey) { key.Quota, key.QuotaUsed = 1, 1 }},
		{"IP ACL", "ACCESS_DENIED", 403, func(key *service.APIKey) { key.IPWhitelist = []string{"192.0.2.26"} }},
		{"admitted", "", 204, func(*service.APIKey) {}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user := &service.User{ID: 7, Status: service.StatusActive, Balance: 1}
			group := &service.Group{ID: 2, Platform: service.PlatformAnthropic, Status: service.StatusActive, Hydrated: true}
			key := &service.APIKey{ID: 1, UserID: user.ID, User: user, GroupID: &group.ID, Group: group, Status: service.StatusActive}
			tc.change(key)
			repo := &playgroundRouteKeys{keys: map[int64]*service.APIKey{1: key}}
			keys := service.NewAPIKeyService(repo, nil, nil, nil, nil, nil, cfg)
			g := gin.New()
			g.POST("/api/v1/playground/keys/:key_id/v1/messages", middleware.PlaygroundEnabledGuard(cfg), playgroundRouteSubject,
				middleware.PlaygroundSessionKeyAuth(keys, nil, cfg), func(c *gin.Context) { c.Status(204) })
			w := playgroundRouteRequest(g, "POST", "/api/v1/playground/keys/1/v1/messages", `{"model":"claude-sonnet-4-6"}`, true)
			require.Equal(t, tc.status, w.Code, w.Body.String())
			if tc.code != "" {
				require.Contains(t, w.Body.String(), tc.code)
				require.Zero(t, repo.touches)
			} else {
				require.Equal(t, 1, repo.touches)
			}
		})
	}
}
