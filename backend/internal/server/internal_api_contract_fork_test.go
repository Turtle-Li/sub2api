//go:build unit

package server_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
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

const internalIntrospectPath = "/internal/v1/auth/introspect"

type introspectFakes struct {
	claims          *service.JWTClaims
	tokenErr        error
	user            *service.User
	userErr         error
	membershipErr   error
	backendMode     bool
	bindingRequired bool
	noMembership    bool
	lastToken       string
	lastRevoked     string
	usersRead       int
	membersRead     int
	touched         *service.User
	nonces          int
}

func (f *introspectFakes) ValidateToken(token string) (*service.JWTClaims, error) {
	f.lastToken = token
	return f.claims, f.tokenErr
}

func (f *introspectFakes) RevokeSessionFamily(_ context.Context, id string) error {
	f.lastRevoked = id
	return nil
}
func (f *introspectFakes) GetByID(context.Context, int64) (*service.User, error) {
	f.usersRead++
	return f.user, f.userErr
}
func (f *introspectFakes) IsBackendModeEnabled(context.Context) bool    { return f.backendMode }
func (f *introspectFakes) IsSessionBindingEnabled(context.Context) bool { return f.bindingRequired }
func (f *introspectFakes) Get(context.Context, int64) (*service.Membership, error) {
	f.membersRead++
	return &service.Membership{Level: 3}, f.membershipErr
}
func (f *introspectFakes) TouchLastActiveForUser(_ context.Context, u *service.User) { f.touched = u }
func (f *introspectFakes) Claim(context.Context, string, string, time.Duration) (bool, error) {
	f.nonces++
	return true, nil
}

func introspectFixture(t *testing.T, cfg *config.Config, f *introspectFakes) (*gin.Engine, string) {
	t.Helper()
	key := strings.Repeat("test-fixture", 4)
	enabled := true
	cfg.InternalAPI.Services = map[string]config.InternalServiceCredential{"sub2-ext": {Secret: key, Enabled: &enabled, Scopes: []string{"auth:introspect"}}}
	cfg.InternalAPI.MaxTimestampSkewSec = 60
	cfg.InternalAPI.NonceTTLSec = 120
	require.NoError(t, cfg.InternalAPI.Validate())
	auth := handler.NewInternalAuthHandler(f, f, f, f, f, cfg.InternalAPI.IntrospectRevokeOnBindingMismatch)
	if f.noMembership {
		auth = handler.NewInternalAuthHandler(f, f, f, nil, f, cfg.InternalAPI.IntrospectRevokeOnBindingMismatch)
	}
	r := gin.New()
	identity := func(c *gin.Context) { c.Next() }
	settings := &service.SettingService{}
	routes.RegisterForkRootRoutes(routes.RootScope{Engine: r, V1: r.Group("/api/v1"), Handlers: &handler.Handlers{Shop: &handler.ShopHandler{}},
		JWTAuth: identity, AdminAuth: identity, AuditLog: identity, SettingService: settings, PanelRateLimiter: middleware.NewPanelRateLimiter(nil, settings), Cfg: cfg,
		InternalDeps: &routes.ForkInternalServerDeps{Auth: auth, HMAC: middleware.NewInternalHMAC(cfg.InternalAPI, cfg.InternalAPI, f)}})
	return r, key
}

func signedIntrospectRequest(method, key, body string) *http.Request {
	const name, nonce = "sub2-ext", "introspection_nonce_1"
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	req := httptest.NewRequest(method, internalIntrospectPath, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("Authorization", "Bearer must-not-use-this-token")
	req.Header.Set("X-Sub2-Service", name)
	req.Header.Set("X-Sub2-Timestamp", ts)
	req.Header.Set("X-Sub2-Nonce", nonce)
	digest := sha256.Sum256([]byte(body))
	canonical := fmt.Sprintf("%s\n%s\n%s\n%s\n%s\n\n%x", method, internalIntrospectPath, ts, nonce, name, digest)
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = mac.Write([]byte(canonical))
	req.Header.Set("X-Sub2-Signature", "v1="+hex.EncodeToString(mac.Sum(nil)))
	return req
}

func TestInternalAPIIntrospectContract(t *testing.T) {
	const valid = `{"token":"signed-body-token","client_ip":"::ffff:1.2.3.4","user_agent":"agent"}`
	for _, tc := range []struct {
		name   string
		body   string
		change func(*config.Config, *introspectFakes)
		status int
		code   string
	}{
		{"success", valid, nil, 200, ""},
		{"missing membership store degrades to zero", valid, func(_ *config.Config, f *introspectFakes) { f.noMembership = true; f.claims.SessionID = "" }, 200, ""},
		{"disabled", valid, func(c *config.Config, _ *introspectFakes) { c.InternalAPI.Enabled = false }, 404, ""},
		{"no authorization header fallback", `{}`, nil, 400, "INVALID_REQUEST"},
		{"blank token", `{"token":"  "}`, nil, 400, "INVALID_REQUEST"},
		{"unknown input", `{"token":"signed-body-token","unknown":true}`, nil, 400, "INVALID_REQUEST"},
		{"trailing object", valid + `{}`, nil, 400, "INVALID_REQUEST"},
		{"introspect 16 KiB limit", valid + strings.Repeat(" ", 16<<10), nil, 400, "INVALID_REQUEST"},
		{"expired despite nonnil claims", valid, func(_ *config.Config, f *introspectFakes) { f.tokenErr = service.ErrTokenExpired }, 401, "TOKEN_EXPIRED"},
		{"invalid token", valid, func(_ *config.Config, f *introspectFakes) { f.tokenErr = errors.New("invalid token") }, 401, "INVALID_TOKEN"},
		{"user not found", valid, func(_ *config.Config, f *introspectFakes) { f.userErr = service.ErrUserNotFound }, 401, "USER_NOT_FOUND"},
		{"user lookup failed", valid, func(_ *config.Config, f *introspectFakes) { f.userErr = errors.New("database unavailable") }, 500, "INTERNAL_ERROR"},
		{"inactive account", valid, func(_ *config.Config, f *introspectFakes) { f.user.Status = "disabled" }, 401, "USER_INACTIVE"},
		{"revoked token version", valid, func(_ *config.Config, f *introspectFakes) { f.user.TokenVersion++ }, 401, "TOKEN_REVOKED"},
		{"backend mode before binding", `{"token":"signed-body-token"}`, func(_ *config.Config, f *introspectFakes) { f.backendMode = true }, 403, "BACKEND_MODE"},
		{"admin bypasses backend mode", valid, func(_ *config.Config, f *introspectFakes) { f.backendMode = true; f.user.Role = service.RoleAdmin }, 200, ""},
		{"missing client context", `{"token":"signed-body-token"}`, nil, 400, "CLIENT_CONTEXT_REQUIRED"},
		{"session mismatch", `{"token":"signed-body-token","client_ip":"1.2.3.4","user_agent":"agent"}`, nil, 401, "SESSION_BINDING_MISMATCH"},
		{"opt-in session revocation", `{"token":"signed-body-token","client_ip":"1.2.3.4","user_agent":"agent"}`, func(c *config.Config, _ *introspectFakes) { c.InternalAPI.IntrospectRevokeOnBindingMismatch = true }, 401, "SESSION_BINDING_MISMATCH"},
		{"membership unavailable", valid, func(_ *config.Config, f *introspectFakes) {
			f.membershipErr = errors.New("membership database unavailable")
		}, 500, "INTERNAL_ERROR"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{InternalAPI: config.InternalAPIConfig{Enabled: true}}
			f := &introspectFakes{user: &service.User{ID: 42, Status: service.StatusActive, Role: service.RoleUser,
				TokenVersion: 7, Concurrency: 4, AllowedGroups: []int64{9}, RestrictPublicGroups: true},
				claims: &service.JWTClaims{UserID: 42, TokenVersion: 7, SessionID: "session-42", BindingHash: "a6528371ca7d0e27ca95fd3adcece736"}, bindingRequired: true}
			if tc.change != nil {
				tc.change(cfg, f)
			}
			r, key := introspectFixture(t, cfg, f)
			out := httptest.NewRecorder()
			r.ServeHTTP(out, signedIntrospectRequest(http.MethodPost, key, tc.body))
			require.Equal(t, tc.status, out.Code, out.Body.String())
			if tc.code == "BACKEND_MODE" {
				require.JSONEq(t, `{"active":false,"code":"BACKEND_MODE","message":"Backend mode is enabled"}`, out.Body.String())
			} else if tc.code != "" {
				require.Contains(t, out.Body.String(), `"active":false`)
				require.Contains(t, out.Body.String(), `"code":"`+tc.code+`"`)
			}
			if tc.status != 404 {
				require.Equal(t, 1, f.nonces)
			} else {
				require.Zero(t, f.nonces)
			}
			if tc.code == "TOKEN_EXPIRED" || tc.code == "INVALID_TOKEN" {
				require.Zero(t, f.usersRead)
			}
			if tc.code == "INVALID_REQUEST" {
				require.Empty(t, f.lastToken)
			}
			if cfg.InternalAPI.IntrospectRevokeOnBindingMismatch {
				require.Equal(t, "session-42", f.lastRevoked)
			} else {
				require.Empty(t, f.lastRevoked)
			}
			if tc.status != 200 {
				require.Nil(t, f.touched)
				require.Empty(t, out.Header().Get("X-Sub2-User-Id"))
				return
			}
			level := 3
			if f.noMembership {
				level = 0
			}
			require.Same(t, f.user, f.touched)
			require.Equal(t, "signed-body-token", f.lastToken)
			require.Equal(t, "private, no-store", out.Header().Get("Cache-Control"))
			require.Equal(t, "42", out.Header().Get("X-Sub2-User-Id"))
			require.Equal(t, f.user.Role, out.Header().Get("X-Sub2-Role"))
			require.Equal(t, strconv.Itoa(level), out.Header().Get("X-Sub2-Membership-Level"))
			require.Equal(t, f.claims.SessionID, out.Header().Get("X-Sub2-Session-Id"))
			require.JSONEq(t, fmt.Sprintf(`{"active":true,"user_id":42,"role":%q,"membership_level":%d,"token_version":7,"session_id":%q,"concurrency":4,"restrict_public_groups":true,"allowed_groups":[9]}`,
				f.user.Role, level, f.claims.SessionID), out.Body.String())
			get := httptest.NewRecorder()
			r.ServeHTTP(get, signedIntrospectRequest(http.MethodGet, key, tc.body))
			require.Equal(t, http.StatusNotFound, get.Code)
			require.Equal(t, 1, f.nonces)
		})
	}
}

func TestIntrospectSessionBindingGoldenHashes(t *testing.T) {
	for _, c := range []struct{ ip, ua, normalizedUA, hash string }{
		{"::ffff:1.2.3.4", " agent ", "agent", "a6528371ca7d0e27ca95fd3adcece736"},
		{"203.0.113.10", strings.Repeat("a", 511) + "雪" + strings.Repeat("b", 16), strings.Repeat("a", 511), "c99f7c9c6ddf9643262ce6a4614fd8fe"},
		{"203.0.113.10", " \tprefix\xff\xfesuffix\n", "prefixsuffix", "1d3600e5f97e69b711b6c2f996879381"},
	} {
		binding := service.NormalizeSessionBinding(c.ip, c.ua)
		require.Equal(t, c.ip, binding.IP)
		require.Equal(t, c.normalizedUA, binding.UserAgent)
		require.Equal(t, c.hash, binding.Hash())
	}
}
