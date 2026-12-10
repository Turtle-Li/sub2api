package middleware

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	ratelimit "github.com/Wei-Shaw/sub2api/internal/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type cliAuthFixture struct {
	grant    string
	resource string
}

func (a *cliAuthFixture) Authenticate(context.Context, string) (*service.CLIPrincipal, error) {
	return &service.CLIPrincipal{User: &service.User{ID: 42, Role: service.RoleAdmin}, Grant: &service.CLIOAuthGrant{ID: a.grant, Resource: a.resource, Scopes: []string{"canvas:read"}}}, nil
}

type cliLimitFixture struct {
	keys []string
	deny string
}

func TestCLIPaidAdminStillRequiresBackendModeAndBudget(t *testing.T) {
	a := &cliAuthFixture{"admin-grant", service.CLIResource}
	l := &cliLimitFixture{deny: "cli:paid:user:42"}
	p := &PanelRateLimiter{limiter: l}
	r := gin.New()
	blocked := true
	r.POST("/write", CLIOAuthAuth(a), CLIBackendMode(func(context.Context) (bool, error) { return blocked, nil }), p.CLIPaid(), func(c *gin.Context) { t.Fatal("admin bypassed guard") })
	call := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/write", nil)
		req.Header.Set("Authorization", "Bearer s2cli_at_test")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	require.Equal(t, 403, call().Code)
	require.Empty(t, l.keys)
	blocked = false
	require.Equal(t, 429, call().Code)
	l.deny = "cli:paid:grant:admin-grant"
	require.Equal(t, 429, call().Code)
}

func (l *cliLimitFixture) Allow(_ context.Context, key string, _ int, _ time.Duration) (ratelimit.AllowResult, error) {
	l.keys = append(l.keys, key)
	return ratelimit.AllowResult{Allowed: key != l.deny}, nil
}
func TestCLIMachineGuardAndBudgets(t *testing.T) {
	r := gin.New()
	a := &cliAuthFixture{"first", service.CLIResource}
	blocked := false
	b := &cliLimitFixture{}
	p := &PanelRateLimiter{limiter: b}
	r.GET("/read", CLIOAuthAuth(a), CLIBackendMode(func(context.Context) (bool, error) { return blocked, nil }), p.CLI(), RequireCLIScope("canvas:read"), func(c *gin.Context) {
		require.Equal(t, "cli:"+a.grant, c.GetString(ContextKeySessionID))
		require.Equal(t, "cli_oauth", c.GetString("auth_method"))
		require.NotEmpty(t, c.MustGet(auditCtxKeyExtra))
		c.Header("Cache-Control", "private, max-age=300")
		c.String(200, "ok")
	})
	call := func() *httptest.ResponseRecorder {
		q := httptest.NewRequest("GET", "/read", nil)
		q.Header.Set("Authorization", "Bearer s2cli_at_test")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, q)
		return w
	}
	w := call()
	require.Equal(t, 200, w.Code)
	require.Equal(t, "private, no-store", w.Result().Header.Get("Cache-Control"))
	a.grant = "second"
	require.Equal(t, 200, call().Code)
	require.Equal(t, []string{"cli:user:42", "cli:grant:first", "cli:user:42", "cli:grant:second"}, b.keys)
	for _, key := range b.keys[2:] {
		b.deny = key
		require.Equal(t, 429, call().Code)
	}
	blocked = true
	require.Equal(t, 403, call().Code)
	a.resource = "mcp"
	require.Equal(t, 401, call().Code)
	require.False(t, strings.Contains(w.Body.String(), "s2cli_at"))
}
