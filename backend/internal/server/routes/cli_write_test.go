package routes

import (
	"net/http/httptest"
	"strings"
	"testing"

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

func TestCLIWriteScopeMatrix(t *testing.T) {
	r := gin.New()
	cfg := &config.Config{}
	h := mcpRouteHandlers()
	h.CLIOAuth = handler.NewCLIOAuthHandler(nil, nil, nil, cfg)
	a := &cliTestAuthenticator{}
	registerCLIWriteRoutes(r.Group("/cli/v1", middleware.CLIOAuthAuth(a)), h, nil, nil, cfg)
	require.Len(t, r.Routes(), 20)
	for _, route := range r.Routes() {
		want := useraccess.CanvasWrite
		switch {
		case strings.Contains(route.Path, "/audio/"):
			want = useraccess.AudioTTS
		case strings.HasPrefix(route.Path, "/cli/v1/director/"):
			want = useraccess.CanvasDirector
		case strings.Contains(route.Path, "/voices"):
			want = useraccess.VoiceEnroll
			if route.Method == "DELETE" {
				want = useraccess.VoiceDelete
			}
		case route.Method == "DELETE":
			want = useraccess.CanvasDelete
		case strings.Contains(route.Path, "/image/"):
			want = useraccess.ImageCreate
		case strings.Contains(route.Path, "/video/"):
			want = useraccess.VideoCreate
		}
		for _, scope := range useraccess.SupportedScopes() {
			if scope == want {
				continue
			}
			a.scopes = append(useraccess.Milestone1SupportedScopes(), scope)
			w := httptest.NewRecorder()
			req := httptest.NewRequest(route.Method, strings.NewReplacer(":id", "id", ":node", "node").Replace(route.Path), nil)
			req.Header.Set("Authorization", "Bearer s2cli_at_test")
			r.ServeHTTP(w, req)
			require.Equal(t, 403, w.Code, route.Path)
			require.Contains(t, w.Body.String(), "CLI_SCOPE_REQUIRED")
		}
	}
}

func TestCLIM3PaidRoutesFailClosedForAdministrator(t *testing.T) {
	r := gin.New()
	cfg := &config.Config{}
	h := mcpRouteHandlers()
	h.CLIOAuth = handler.NewCLIOAuthHandler(nil, nil, nil, cfg)
	a := &cliTestAuthenticator{scopes: []string{useraccess.AudioTTS, useraccess.CanvasDirector, useraccess.VoiceEnroll, useraccess.VoiceDelete, useraccess.ImageCreate, useraccess.VideoCreate}}
	registerCLIWriteRoutes(r.Group("/cli/v1", middleware.CLIOAuthAuth(a)), h, nil, nil, cfg)
	for _, call := range [][2]string{{"POST", "audio/tts"}, {"POST", "director/run"}, {"POST", "voices"}, {"PATCH", "voices/cv_test"}, {"DELETE", "voices/cv_test"}, {"POST", "image/jobs"}, {"POST", "video/jobs"}} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(call[0], "/cli/v1/"+call[1], nil)
		req.Header.Set("Authorization", "Bearer s2cli_at_test")
		r.ServeHTTP(w, req)
		require.Equal(t, 503, w.Code, call[1])
		require.Contains(t, w.Body.String(), "CLI_LIMIT_UNAVAILABLE", call[1])
	}
}

func TestCLIQuoteRoutesBypassPaidRateLimitBucket(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	r := gin.New()
	cfg := &config.Config{}
	settings := service.NewSettingService(&channelMonitorRouteSettingRepoStub{}, cfg)
	h := mcpRouteHandlers()
	h.CLIOAuth = handler.NewCLIOAuthHandler(service.NewCLIOAuthService(nil, nil), nil, settings, cfg)
	h.AudioStudio = handler.NewAudioStudioHandler(service.NewAudioStudioService(nil, nil, nil), nil, nil, nil, nil, nil, settings, cfg)
	a := &cliTestAuthenticator{scopes: useraccess.SupportedScopes()}
	limiter := middleware.NewPanelRateLimiter(rdb, settings)
	g := r.Group("/cli/v1", middleware.CLIOAuthAuth(a), limiter.CLI())
	registerCLIWriteRoutes(g, h, settings, limiter, cfg)

	quotePaths := []string{
		"/cli/v1/audio/bgm/quote",
		"/cli/v1/audio/tts/quote",
		"/cli/v1/voices/enroll/quote",
		"/cli/v1/image/jobs/quote",
		"/cli/v1/video/jobs/quote",
	}
	// Exceeding the 8/min paid bucket across quote endpoints must never trigger 429 from CLIPaid.
	for i := range 12 {
		path := quotePaths[i%len(quotePaths)]
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", path, strings.NewReader(`{}`))
		req.Header.Set("Authorization", "Bearer s2cli_at_test")
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		require.NotEqual(t, 429, w.Code, "quote route %s hit rate limit on attempt %d: %s", path, i+1, w.Body.String())
	}
}
