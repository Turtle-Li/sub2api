package routes

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/useraccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type mediaRouteKeys struct{ *keyBillingRouteAPIKeyRepo }

func TestStudioWorkbenchJWTOnly(t *testing.T) {
	cfg := &config.Config{}
	h := mcpRouteHandlers()
	h.OpenAIGateway = &handler.OpenAIGatewayHandler{}
	h.CLIOAuth = handler.NewCLIOAuthHandler(nil, nil, nil, cfg)
	h.MediaTools = handler.NewMediaToolsHandler(service.NewMediaToolsService(cfg, nil), cfg)
	r := gin.New()
	v1 := r.Group("/api/v1")
	auth := func(c *gin.Context) { c.AbortWithStatus(401) }
	RegisterUserRoutes(v1, h, auth, mcpRouteNext, nil, nil, nil, nil, cfg)
	RegisterDirectorWalletRoutes(v1, h, auth, nil, nil, nil, cfg, nil)
	for _, path := range []string{"/user/custom-voices", "/user/custom-voices/enroll/quote", "/media-tools/upscale", "/studio-prompt/optimize", "/studio-prompt/describe", "/studio-prompt/capabilities"} {
		method := "POST"
		if path == "/studio-prompt/capabilities" {
			method = "GET"
		}
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(method, "/api/v1"+path, nil))
		require.Equal(t, 401, rec.Code, path)
	}
}

func (*mediaRouteKeys) UpdateLastUsed(context.Context, int64, time.Time) error { return nil }

func TestCLIMediaToolsShareGatewayQuota(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("engine") != "whisper" || r.FormValue("language") != "auto" {
			t.Error("wrong defaults")
		}
		_, _ = w.Write([]byte(`{"model":"whisper","text":"ok","language":"en"}`))
	}))
	defer upstream.Close()
	cfg := &config.Config{RunMode: config.RunModeStandard, Gateway: config.GatewayConfig{MaxBodySize: 1 << 20}, MediaTools: config.MediaToolsConfig{
		Enabled: true, BaseURL: upstream.URL, RequestTimeoutSeconds: 3, MaxConcurrent: 1, MaxImageBytes: 1024, MaxAudioBytes: 1024, STTDailyLimit: 1, PerMinuteLimit: 6,
	}}
	group := &service.Group{ID: 1, Platform: service.PlatformOpenAI, Status: service.StatusActive, Hydrated: true, ModelAllowlist: service.GroupModelAllowlist{Enabled: true, Models: []string{"whisper-turbo-free"}}}
	key := &service.APIKey{ID: 11, Key: "test-media-key", UserID: 7, Status: service.StatusActive, GroupID: &group.ID, Group: group, User: &service.User{ID: 7, Role: service.RoleUser, Status: service.StatusActive, Balance: 0}}
	keys := service.NewAPIKeyService(&mediaRouteKeys{&keyBillingRouteAPIKeyRepo{apiKey: key}}, nil, &keyBillingRouteGroupRepo{group: group}, nil, nil, nil, cfg)
	r := gin.New()
	h := mcpRouteHandlers()
	h.CLIOAuth = handler.NewCLIOAuthHandler(service.NewCLIOAuthService(nil, nil), nil, nil, cfg)
	h.MediaTools = handler.NewMediaToolsHandler(service.NewMediaToolsService(cfg, nil), cfg)
	auth := &cliTestAuthenticator{scopes: []string{useraccess.AccountRead}}
	registerCLIWriteRoutes(r.Group("/api/v1/cli/v1", middleware.CLIOAuthAuth(auth)), h, nil, nil, cfg)
	RegisterGatewayRoutes(r, h, middleware.NewAPIKeyAuthMiddleware(keys, nil, cfg), keys, nil, nil, nil, nil, cfg)
	RegisterUserRoutes(r.Group("/api/v1"), h, func(c *gin.Context) { c.AbortWithStatus(401) }, mcpRouteNext, nil, nil, keys, nil, cfg)
	request := func(method, path, token string) *httptest.ResponseRecorder {
		var b bytes.Buffer
		w := multipart.NewWriter(&b)
		f, err := w.CreateFormFile("file", "test.wav")
		require.NoError(t, err)
		_, err = f.Write([]byte("RIFFxxxxWAVE"))
		require.NoError(t, err)
		require.NoError(t, w.Close())
		req := httptest.NewRequest(method, path, &b)
		req.Header.Set("Content-Type", w.FormDataContentType())
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}
	const cli = "/api/v1/cli/v1/media-tools/"
	const gateway = "/v1/audio/transcriptions"
	for _, tool := range []string{"quota", "remove-bg", "face-restore", "inpaint", "transcribe"} {
		method := "POST"
		if tool == "quota" {
			method = "GET"
		}
		require.Equal(t, 401, request(method, "/api/v1/media-tools/"+tool, "").Code)
		if method == "POST" {
			require.Equal(t, 403, request(method, cli+tool, "s2cli_at_test").Code)
		}
	}
	require.Equal(t, 401, request("POST", gateway, "").Code)
	got := request("POST", gateway, key.Key)
	require.Equal(t, 200, got.Code, got.Body.String())
	require.JSONEq(t, `{"text":"ok"}`, got.Body.String())
	got = request("GET", cli+"quota", "s2cli_at_test")
	require.Equal(t, 200, got.Code)
	require.Contains(t, got.Body.String(), `"used":1`)
	auth.scopes = []string{useraccess.AudioTTS}
	got = request("POST", cli+"transcribe", "s2cli_at_test")
	require.Equal(t, 429, got.Code, got.Body.String())
	require.Contains(t, got.Body.String(), "media_tools_quota_exceeded")
}
