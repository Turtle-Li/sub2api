package routes

import (
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/useraccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCLIWriteScopeMatrix(t *testing.T) {
	r := gin.New()
	cfg := &config.Config{}
	h := mcpRouteHandlers()
	h.CLIOAuth = handler.NewCLIOAuthHandler(nil, nil, nil, cfg)
	a := &cliTestAuthenticator{}
	registerCLIWriteRoutes(r.Group("/cli/v1", middleware.CLIOAuthAuth(a)), h, nil, nil, cfg)
	require.Len(t, r.Routes(), 18)
	for _, route := range r.Routes() {
		want := useraccess.CanvasWrite
		switch {
		case strings.Contains(route.Path, "/audio/"):
			want = useraccess.AudioTTS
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
	a := &cliTestAuthenticator{scopes: []string{useraccess.AudioTTS, useraccess.VoiceEnroll, useraccess.VoiceDelete}}
	registerCLIWriteRoutes(r.Group("/cli/v1", middleware.CLIOAuthAuth(a)), h, nil, nil, cfg)
	for _, call := range [][2]string{{"POST", "audio/tts/quote"}, {"POST", "audio/tts"}, {"POST", "voices/enroll/quote"}, {"POST", "voices"}, {"PATCH", "voices/cv_test"}, {"DELETE", "voices/cv_test"}} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(call[0], "/cli/v1/"+call[1], nil)
		req.Header.Set("Authorization", "Bearer s2cli_at_test")
		r.ServeHTTP(w, req)
		require.Equal(t, 503, w.Code)
		require.Contains(t, w.Body.String(), "CLI_LIMIT_UNAVAILABLE")
	}
}
