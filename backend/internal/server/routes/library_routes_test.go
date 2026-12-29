package routes

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/useraccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestLibraryRoutes(t *testing.T) {
	root := t.TempDir()
	cfg := &config.Config{Library: config.LibraryConfig{Enabled: true, LocalDir: root}}
	for _, sub := range []string{"_curated", "content"} {
		require.NoError(t, os.Mkdir(filepath.Join(root, sub), 0700))
	}
	for _, tab := range []string{"index", "skills", "ads", "aso", "playbooks", "directions"} {
		data := `{"items":[],"counts":{}}`
		if tab == "skills" {
			data = `{"items":[{"id":"skill:demo","media":{"thumb":"a.jpg"}}]}`
		}
		require.NoError(t, os.WriteFile(filepath.Join(root, "_curated", "catalog_"+tab+".json"), []byte(data), 0600))
	}
	require.NoError(t, os.WriteFile(filepath.Join(root, "content", "a.jpg"), []byte("image"), 0600))
	h := mcpRouteHandlers()
	h.Library = handler.NewLibraryHandler(service.NewLibraryService(cfg))
	h.CLIOAuth = handler.NewCLIOAuthHandler(nil, nil, nil, cfg)
	r := gin.New()
	jwt := func(c *gin.Context) {
		if c.GetHeader("Authorization") != "Bearer test.jwt" {
			c.AbortWithStatus(401)
			return
		}
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7})
		c.Next()
	}
	RegisterUserRoutes(r.Group("/api/v1"), h, jwt, mcpRouteNext, nil, nil, nil, nil, cfg)
	registerForkPublicV1Routes(PublicV1Scope{V1: r.Group("/api/v1"), Handlers: h})
	auth := &cliTestAuthenticator{scopes: []string{useraccess.AccountRead}}
	registerCLIReadRoutes(r.Group("/api/v1/cli/v1", middleware.CLIOAuthAuth(auth)), h, nil, nil, nil, cfg)
	get := func(path, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	const web, cli = "/api/v1/library/", "/api/v1/cli/v1/library/"
	preview := get(web+"preview", "")
	require.Equal(t, http.StatusOK, preview.Code, preview.Body.String())
	require.Equal(t, "public, max-age=120, stale-while-revalidate=600", preview.Header().Get("Cache-Control"))
	require.Equal(t, preview.Body.String(), get(web+"preview?tab=playbooks&page=5&q=none", "").Body.String())
	require.Contains(t, preview.Body.String(), "skill:demo")
	require.NotContains(t, preview.Body.String(), "/library/media")
	require.Equal(t, http.StatusNotFound, get(web+"showcase-thumb/0123456789abcdef.jpg", "").Code)
	require.Equal(t, http.StatusNotFound, get(web+"showcase-thumb/..%2Fsecret.jpg", "").Code)
	post := func(prefix, token, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, prefix+"recommend", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	const aiBody = `{"idea":"设计","use_ai":true}`
	require.Equal(t, http.StatusUnauthorized, post(web, "", aiBody).Code)
	require.Equal(t, http.StatusNotFound, post(cli, "s2cli_at_test", aiBody).Code)
	require.Equal(t, http.StatusRequestEntityTooLarge, post(web, "test.jwt", `{"idea":"`+strings.Repeat("a", 8192)+`"}`).Code)
	recommend := post(web, "test.jwt", `{"idea":"设计"}`)
	require.Equal(t, http.StatusOK, recommend.Code, recommend.Body.String())
	require.Contains(t, recommend.Body.String(), `"mode":"smart_match"`)
	require.NotContains(t, recommend.Body.String(), "fallback_reason")
	require.NotContains(t, recommend.Body.String(), "actual_cost")
	ai := post(web, "test.jwt", aiBody)
	require.Equal(t, http.StatusOK, ai.Code, ai.Body.String())
	require.Contains(t, ai.Body.String(), `"mode":"smart_match"`)
	require.Contains(t, ai.Body.String(), `"fallback_reason":"ai_unavailable"`)
	require.Contains(t, ai.Body.String(), `"billing_note":"AI 搜索通道暂未开启，已自动切回免费智能匹配"`)
	require.Contains(t, get(web+"meta", "test.jwt").Body.String(), `"ai_search":{"available":false,"funding_source":"permanent_balance_only","bonus_balance_allowed":false}`)
	require.NotContains(t, get(cli+"meta", "s2cli_at_test").Body.String(), "ai_search")
	for prefix, token := range map[string]string{web: "test.jwt", cli: "s2cli_at_test"} {
		for _, route := range []string{"meta", "items", "items/skill:demo", "items/batch?ids=skill:demo", "excluded"} {
			require.Equal(t, 401, get(prefix+route, "").Code, route)
			w := get(prefix+route, token)
			require.Equal(t, 200, w.Code, w.Body.String())
			require.Contains(t, w.Body.String(), `"enabled":true`)
		}
		require.Equal(t, 400, get(prefix+"items/skill:%5C..%5Cbad", token).Code)
		require.Equal(t, 404, get(prefix+"items/skill:..%2Fbad", token).Code)
	}
	// CLI free recommend works with account:read; paid use_ai requires canvas:director.
	cliFree := post(cli, "s2cli_at_test", `{"idea":"设计"}`)
	require.Equal(t, http.StatusOK, cliFree.Code, cliFree.Body.String())
	require.Contains(t, cliFree.Body.String(), `"mode":"smart_match"`)
	auth.scopes = []string{useraccess.AccountRead, useraccess.CanvasDirector}
	cliPaid := post(cli, "s2cli_at_test", aiBody)
	require.Equal(t, http.StatusOK, cliPaid.Code, cliPaid.Body.String())
	require.Contains(t, cliPaid.Body.String(), `"fallback_reason":"ai_unavailable"`)
	auth.scopes = []string{useraccess.ImageRead}
	for _, route := range []string{"meta", "items", "items/skill:demo"} {
		require.Equal(t, 403, get(cli+route, "s2cli_at_test").Code)
	}
	require.Equal(t, 401, get(web+"media/a.jpg", "").Code)
	require.Equal(t, 404, get(cli+"media/a.jpg", "s2cli_at_test").Code)
	w := get(web+"media/a.jpg", "test.jwt")
	require.Equal(t, 200, w.Code)
	require.Equal(t, "image", w.Body.String())
	require.Contains(t, w.Header().Get("Content-Security-Policy"), "sandbox")
	for _, path := range []string{"../_curated/catalog_index.json", "%2e%2e%2fsecret", "%252e%252e/secret", "/a.jpg", "https://evil.invalid"} {
		require.Equal(t, 404, get(web+"media/"+path, "test.jwt").Code, path)
	}
}
