//go:build integration

package repository

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/server/routes"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Exercise the production route registrations and both response dialects. Only
// browser session authentication is substituted; CLI auth, policy, limits,
// token exchanges and persistence use their production implementations.
func TestCLIOAuthIntegrationHTTP(t *testing.T) {
	cfg := &config.Config{}
	cfg.Server.FrontendURL = "https://platform.example"
	u := mustCreateUser(t, testEntClient(t), &service.User{})
	t.Cleanup(func() { _, e := integrationDB.Exec(`DELETE FROM users WHERE id=$1`, u.ID); require.NoError(t, e) })
	settings := service.NewSettingService(NewSettingRepository(integrationEntClient), cfg)
	s := service.NewCLIOAuthService(NewCLIOAuthRepository(integrationDB), NewUserRepository(integrationEntClient, integrationDB))
	caps := service.NewCreativeCapabilityService(settings, nil, nil, nil, cfg, NewMembershipRepository(integrationDB))
	h := &handler.Handlers{Admin: &handler.AdminHandlers{}, CLIOAuth: handler.NewCLIOAuthHandler(s, caps, settings, cfg)}
	router := gin.New()
	api := router.Group("/api/v1")
	limiter := middleware.NewPanelRateLimiter(integrationRedis, settings)
	next := func(c *gin.Context) { c.Next() }
	browser := func(c *gin.Context) {
		if c.GetHeader("Authorization") != "Bearer panel-test" {
			c.AbortWithStatus(401)
			return
		}
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: u.ID})
		c.Next()
	}
	routes.RegisterUserRoutes(api, h, browser, next, settings, limiter, nil, nil, cfg)
	routes.RegisterCLIRoutes(router, api, h, next, settings, limiter, nil, nil, cfg, integrationRedis)
	call := func(method, path, body, media, token string, expect int) map[string]any {
		t.Helper()
		q := httptest.NewRequest(method, "/api/v1/"+path, strings.NewReader(body))
		q.Header.Set("Content-Type", media)
		if token != "" {
			q.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, q)
		require.Equal(t, expect, w.Code, "%s: %s", path, w.Body.String())
		var out map[string]any
		if w.Body.Len() > 0 {
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
		}
		return out
	}
	const form = "application/x-www-form-urlencoded"
	v := strings.Repeat("v", 43)
	sum := sha256.Sum256([]byte(v))
	params := url.Values{"client_id": {service.CLIClientID}, "redirect_uri": {"http://127.0.0.1:1025/callback"}, "code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "state": {"a+b"}, "response_type": {"code"}, "scope": {"account:read voice:read"}, "device_name": {"Laptop"}}
	m := call("GET", "cli/oauth/metadata", "", "", "", 200)
	require.Equal(t, "https://platform.example/oauth/cli/authorize", m["authorization_endpoint"])
	preview := call("GET", "user/cli/authorize?"+params.Encode(), "", "", "panel-test", 200)
	require.Len(t, preview["data"].(map[string]any)["requested_scopes"], 2)
	payload := map[string]string{}
	for k := range params {
		payload[k] = params.Get(k)
	}
	b, e := json.Marshal(map[string]any{"authorization": payload, "approved": true, "scopes": []string{"account:read"}})
	require.NoError(t, e)
	approved := call("POST", "user/cli/authorize", string(b), "application/json", "panel-test", 200)
	redirect, e := url.Parse(approved["data"].(map[string]any)["redirect_url"].(string))
	require.NoError(t, e)
	require.Equal(t, "a+b", redirect.Query().Get("state"))
	issue := url.Values{"client_id": {service.CLIClientID}, "grant_type": {"authorization_code"}, "redirect_uri": params["redirect_uri"], "code_verifier": {v}, "code": {redirect.Query().Get("code")}}
	pair := call("POST", "cli/oauth/token", issue.Encode(), form, "", 200)
	access := pair["access_token"].(string)
	require.Equal(t, "account:read", pair["scope"])
	me := call("GET", "cli/v1/me", "", "", access, 200)["data"].(map[string]any)
	require.EqualValues(t, u.ID, me["user_id"])
	require.NotEqual(t, u.Email, me["email_masked"])
	require.Equal(t, "v1", call("GET", "cli/v1/capabilities", "", "", access, 200)["data"].(map[string]any)["version"])
	call("GET", "cli/v1/voices", "", "", access, 403)
	for _, path := range []string{"cli/v1/canvases", "cli/v1/image/jobs", "cli/v1/video/jobs/quote"} {
		denied := call("POST", path, `{}`, "application/json", access, 403)
		require.Equal(t, "CLI_SCOPE_REQUIRED", denied["code"])
	}
	call("GET", "user/cli/grants", "", "", access, 401)
	list := call("GET", "user/cli/grants", "", "", "panel-test", 200)
	require.Len(t, list["data"], 1)
	call("DELETE", "user/cli/grants/"+me["grant_id"].(string), "", "", "panel-test", 200)
	call("GET", "cli/v1/me", "", "", access, 401)
	call("POST", "cli/oauth/revoke", url.Values{"token": {access}, "client_id": {service.CLIClientID}}.Encode(), form, "", 200)
}

// Both requests use independent database transactions. Only one may rotate;
// the loser must commit revocation of the winning request's entire family.
func TestCLIOAuthIntegrationConcurrentRotate(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	u := mustCreateUser(t, testEntClient(t), &service.User{})
	t.Cleanup(func() { _, e := integrationDB.Exec(`DELETE FROM users WHERE id=$1`, u.ID); require.NoError(t, e) })
	s := service.NewCLIOAuthService(NewCLIOAuthRepository(integrationDB), NewUserRepository(integrationEntClient, integrationDB))
	v := strings.Repeat("a", 43)
	sum := sha256.Sum256([]byte(v))
	auth := service.CLIOAuthAuthorizeInput{ResponseType: "code", ClientID: service.CLIClientID, RedirectURI: "http://127.0.0.1:3132/callback", Scope: "account:read canvas:read", State: "state", CodeChallengeMethod: "S256", CodeChallenge: base64.RawURLEncoding.EncodeToString(sum[:]), DeviceName: "集成测试"}
	raw, e := s.Decide(ctx, u.ID, service.CLIOAuthConsentInput{Authorization: auth, Approved: true, Scopes: []string{"canvas:read"}})
	require.NoError(t, e)
	redirect, e := url.Parse(raw)
	require.NoError(t, e)
	issue := service.CLIOAuthTokenInput{GrantType: "authorization_code", ClientID: service.CLIClientID, Code: redirect.Query().Get("code"), CodeVerifier: v, RedirectURI: auth.RedirectURI}
	pair, e := s.Token(ctx, issue)
	require.NoError(t, e)
	_, e = s.Token(ctx, issue)
	require.Error(t, e)
	p, e := s.Authenticate(ctx, pair.AccessToken)
	require.NoError(t, e)
	require.Equal(t, u.ID, p.User.ID)
	require.Equal(t, []string{"canvas:read"}, p.Grant.Scopes)
	list, e := s.ListGrants(ctx, u.ID)
	require.NoError(t, e)
	require.Len(t, list, 1)
	require.NotNil(t, list[0].LastUsedAt)
	require.Equal(t, "集成测试", list[0].DeviceName)
	require.ErrorIs(t, s.RevokeGrant(ctx, u.ID+1, p.Grant.ID), service.ErrCLIOAuthGrantNotFound)
	type result struct {
		pair *service.CLIOAuthTokenResponse
		err  error
	}
	ch := make(chan result, 2)
	start := make(chan struct{})
	for range 2 {
		go func() {
			<-start
			v, err := s.Token(ctx, service.CLIOAuthTokenInput{GrantType: "refresh_token", ClientID: service.CLIClientID, RefreshToken: pair.RefreshToken})
			ch <- result{v, err}
		}()
	}
	close(start)
	first, second := <-ch, <-ch
	if first.err != nil {
		first, second = second, first
	}
	require.NoError(t, first.err)
	var failure *service.CLIOAuthError
	require.ErrorAs(t, second.err, &failure)
	require.Equal(t, "invalid_grant", failure.Code)
	_, e = s.Authenticate(ctx, first.pair.AccessToken)
	require.ErrorIs(t, e, service.ErrCLIOAuthInvalidToken)
	list, e = s.ListGrants(ctx, u.ID)
	require.NoError(t, e)
	require.NotNil(t, list[0].RevokedAt)
}
