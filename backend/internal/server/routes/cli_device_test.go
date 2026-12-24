package routes

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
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

type routeDeviceMemRepo struct {
	mu          sync.Mutex
	hmacKey     []byte
	grants      map[string]*service.CLIOAuthGrant
	codes       map[string]*service.CLIOAuthCode
	credentials map[string]*service.CLIOAuthCredential
	devices     map[string]*service.CLIOAuthDeviceAuthorization
	users       map[int64]*service.User
	attemptHash string
}

func newRouteDeviceMemRepo() *routeDeviceMemRepo {
	return &routeDeviceMemRepo{
		hmacKey:     []byte("fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"),
		grants:      map[string]*service.CLIOAuthGrant{},
		codes:       map[string]*service.CLIOAuthCode{},
		credentials: map[string]*service.CLIOAuthCredential{},
		devices:     map[string]*service.CLIOAuthDeviceAuthorization{},
		users: map[int64]*service.User{
			7: {ID: 7, Email: "linux@example.org", PasswordHash: "pw-1", Status: service.StatusActive},
		},
	}
}

func (r *routeDeviceMemRepo) CreateAuthorization(_ context.Context, g *service.CLIOAuthGrant, c *service.CLIOAuthCode, _ int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.grants[g.ID], r.codes[c.Hash] = g, c
	return nil
}
func (r *routeDeviceMemRepo) GetCode(_ context.Context, h string) (*service.CLIOAuthCode, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c := r.codes[h]; c != nil {
		cp := *c
		return &cp, nil
	}
	return nil, service.ErrCLIOAuthNotFound
}
func (r *routeDeviceMemRepo) GetCredential(_ context.Context, h string) (*service.CLIOAuthCredential, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c := r.credentials[h]; c != nil {
		cp := *c
		return &cp, nil
	}
	return nil, service.ErrCLIOAuthNotFound
}
func (r *routeDeviceMemRepo) GetGrant(_ context.Context, id string) (*service.CLIOAuthGrant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if g := r.grants[id]; g != nil {
		cp := *g
		return &cp, nil
	}
	return nil, service.ErrCLIOAuthNotFound
}
func (r *routeDeviceMemRepo) ExchangeCode(context.Context, string, string, time.Time, *service.CLIOAuthCredential, *service.CLIOAuthCredential) error {
	return service.ErrCLIOAuthNotFound
}
func (r *routeDeviceMemRepo) RotateRefresh(_ context.Context, hash, grantID, attemptHash string, at time.Time, access, refresh *service.CLIOAuthCredential) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	old := r.credentials[hash]
	if old == nil || old.GrantID != grantID || old.UsedAt != nil || !at.Before(old.ExpiresAt) {
		return service.ErrCLIOAuthNotFound
	}
	old.UsedAt, r.attemptHash = &at, attemptHash
	r.grants[grantID].ExpiresAt = refresh.ExpiresAt
	r.credentials[access.Hash], r.credentials[refresh.Hash] = access, refresh
	return nil
}
func (r *routeDeviceMemRepo) TouchGrant(context.Context, string, time.Time) error { return nil }
func (r *routeDeviceMemRepo) ListGrants(_ context.Context, uid int64) ([]*service.CLIOAuthGrant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []*service.CLIOAuthGrant{}
	for _, g := range r.grants {
		if g.UserID == uid {
			cp := *g
			out = append(out, &cp)
		}
	}
	return out, nil
}
func (r *routeDeviceMemRepo) RevokeGrant(_ context.Context, uid int64, id string, at time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if g := r.grants[id]; g != nil && g.UserID == uid {
		g.RevokedAt = &at
		return nil
	}
	return service.ErrCLIOAuthNotFound
}
func (r *routeDeviceMemRepo) DeviceCodeHMACKey(context.Context) ([]byte, error) {
	return r.hmacKey, nil
}
func (r *routeDeviceMemRepo) CreateDeviceAuthorization(_ context.Context, rec *service.CLIOAuthDeviceAuthorization, _ time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *rec
	cp.RequestedScopes = append([]string(nil), rec.RequestedScopes...)
	r.devices[rec.DeviceCodeHash] = &cp
	return nil
}
func (r *routeDeviceMemRepo) GetDeviceAuthorizationByUserCodeHash(_ context.Context, h string) (*service.CLIOAuthDeviceAuthorization, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, d := range r.devices {
		if d.UserCodeHash == h {
			cp := *d
			cp.RequestedScopes = append([]string(nil), d.RequestedScopes...)
			if d.GrantID != nil {
				gid := *d.GrantID
				cp.GrantID = &gid
			}
			return &cp, nil
		}
	}
	return nil, service.ErrCLIOAuthNotFound
}
func (r *routeDeviceMemRepo) GetDeviceAuthorizationByCodeHash(_ context.Context, h string) (*service.CLIOAuthDeviceAuthorization, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d := r.devices[h]
	if d == nil {
		return nil, service.ErrCLIOAuthNotFound
	}
	cp := *d
	cp.RequestedScopes = append([]string(nil), d.RequestedScopes...)
	if d.GrantID != nil {
		gid := *d.GrantID
		cp.GrantID = &gid
	}
	return &cp, nil
}
func (r *routeDeviceMemRepo) ApproveDeviceAuthorization(_ context.Context, h string, grant *service.CLIOAuthGrant, _ int, now time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	d := r.devices[h]
	if d == nil {
		return service.ErrCLIOAuthNotFound
	}
	gCopy := *grant
	gCopy.Scopes = append([]string(nil), grant.Scopes...)
	r.grants[grant.ID] = &gCopy
	gid := grant.ID
	d.GrantID = &gid
	d.Status = service.CLIDeviceStatusApproved
	d.DecidedAt = &now
	return nil
}
func (r *routeDeviceMemRepo) DenyDeviceAuthorization(_ context.Context, h string, now time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	d := r.devices[h]
	if d == nil {
		return service.ErrCLIOAuthNotFound
	}
	d.Status = service.CLIDeviceStatusDenied
	d.DecidedAt = &now
	return nil
}
func (r *routeDeviceMemRepo) RecordDevicePoll(_ context.Context, h string, now time.Time, step time.Duration) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d := r.devices[h]
	if d == nil {
		return "", service.ErrCLIOAuthNotFound
	}
	if d.Status == service.CLIDeviceStatusApproved {
		return d.Status, service.ErrCLIOAuthDeviceApproved
	}
	if now.Before(d.NextPollAt) {
		d.PollInterval += int(step / time.Second)
		d.NextPollAt = now.Add(time.Duration(d.PollInterval) * time.Second)
		return d.Status, service.ErrCLIOAuthDeviceSlowDown
	}
	d.NextPollAt = now.Add(time.Duration(d.PollInterval) * time.Second)
	return d.Status, service.ErrCLIOAuthDevicePending
}
func (r *routeDeviceMemRepo) ExchangeDeviceAuthorization(_ context.Context, h, gid string, uid int64, now, fullExp time.Time, access, refresh *service.CLIOAuthCredential, check func(*service.User, *service.CLIOAuthGrant) bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	u := r.users[uid]
	g := r.grants[gid]
	d := r.devices[h]
	if u == nil || g == nil || d == nil || d.Status != service.CLIDeviceStatusApproved {
		return service.ErrCLIOAuthNotFound
	}
	if check != nil && !check(u, g) {
		return service.ErrCLIOAuthDeviceNotEligible
	}
	g.ExpiresAt = fullExp
	d.Status = service.CLIDeviceStatusConsumed
	d.ConsumedAt = &now
	r.credentials[access.Hash] = access
	r.credentials[refresh.Hash] = refresh
	return nil
}
func (r *routeDeviceMemRepo) ListPendingExchangeGrantIDs(_ context.Context, uid int64, now time.Time) (map[string]bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string]bool{}
	for _, d := range r.devices {
		if d.Status == service.CLIDeviceStatusApproved && d.GrantID != nil && now.Before(d.ExpiresAt) {
			if g := r.grants[*d.GrantID]; g != nil && g.UserID == uid {
				out[g.ID] = true
			}
		}
	}
	return out, nil
}

type routeDeviceUserRepo struct {
	service.UserRepository
	users map[int64]*service.User
}

func (r *routeDeviceUserRepo) GetByID(_ context.Context, id int64) (*service.User, error) {
	if u := r.users[id]; u != nil {
		cp := *u
		return &cp, nil
	}
	return nil, service.ErrUserNotFound
}

func TestCLIDeviceFlowEndToEndAndIsolation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	cfg := &config.Config{}
	cfg.Server.FrontendURL = "https://panel.example"
	settings := service.NewSettingService(&channelMonitorRouteSettingRepoStub{}, cfg)
	repo := newRouteDeviceMemRepo()
	oauthSvc := service.NewCLIOAuthService(repo, &routeDeviceUserRepo{users: repo.users})
	h := mcpRouteHandlers()
	h.CLIOAuth = handler.NewCLIOAuthHandler(oauthSvc, nil, settings, cfg)
	panelLimiter := middleware.NewPanelRateLimiter(rdb, settings)

	// 1. Verify MCP private router (browserConsent=false) does NOT expose device consent routes.
	mcpRouter := gin.New()
	registerUserPrincipalRoutes(mcpRouter.Group("/api/v1"), h, func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7})
		c.Next()
	}, mcpRouteNext, settings, panelLimiter, false)
	for _, rt := range mcpRouter.Routes() {
		require.NotContains(t, rt.Path, "/user/cli/device")
	}

	// 2. Full browser + public CLI router.
	r := gin.New()
	v1 := r.Group("/api/v1")
	RegisterCLIRoutes(r, v1, h, mcpRouteNext, settings, panelLimiter, nil, nil, cfg, rdb)
	registerUserPrincipalRoutes(v1, h, func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7})
		c.Next()
	}, mcpRouteNext, settings, panelLimiter, true)

	// Metadata advertises device_authorization_endpoint and device grant type.
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/cli/oauth/metadata", nil))
	require.Equal(t, 200, w.Code)
	var meta map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &meta))
	require.Equal(t, "https://panel.example/api/v1/cli/oauth/device", meta["device_authorization_endpoint"])
	require.Contains(t, meta["grant_types_supported"], service.CLIOAuthDeviceGrantType)

	// Reject unexpected query/extra params on /device.
	badReq := httptest.NewRequest("POST", "/api/v1/cli/oauth/device", strings.NewReader(url.Values{
		"client_id":    {service.CLIClientID},
		"redirect_uri": {"http://127.0.0.1:9999/callback"},
	}.Encode()))
	badReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, badReq)
	require.Equal(t, 400, w.Code)

	// Start device authorization.
	startForm := url.Values{
		"client_id":   {service.CLIClientID},
		"resource":    {service.CLIResource},
		"device_name": {"Linux amd64 · Remote CLI"},
	}
	startReq := httptest.NewRequest("POST", "/api/v1/cli/oauth/device", strings.NewReader(startForm.Encode()))
	startReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, startReq)
	require.Equal(t, 200, w.Code)
	var startResp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &startResp))
	require.Equal(t, "https://panel.example/oauth/cli/device", startResp["verification_uri"])
	require.NotContains(t, startResp, "verification_uri_complete", "phishing protection: must not return URL with embedded code")
	userCode, ok := startResp["user_code"].(string)
	require.True(t, ok)
	deviceCode, ok := startResp["device_code"].(string)
	require.True(t, ok)

	// Browser preview.
	previewBody, _ := json.Marshal(map[string]string{"user_code": userCode})
	previewReq := httptest.NewRequest("POST", "/api/v1/user/cli/device/preview", bytes.NewReader(previewBody))
	previewReq.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, previewReq)
	require.Equal(t, 200, w.Code)
	var previewEnvelope struct {
		Data service.CLIOAuthDevicePreview `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &previewEnvelope))
	require.NotEmpty(t, previewEnvelope.Data.PreviewToken)

	// Browser approve.
	decideBody, _ := json.Marshal(service.CLIOAuthDeviceDecisionInput{
		UserCode:     userCode,
		PreviewToken: previewEnvelope.Data.PreviewToken,
		Approved:     true,
		Scopes:       []string{useraccess.AccountRead, useraccess.ImageCreate},
	})
	decideReq := httptest.NewRequest("POST", "/api/v1/user/cli/device/decide", bytes.NewReader(decideBody))
	decideReq.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, decideReq)
	require.Equal(t, 200, w.Code)

	// Terminal token exchange.
	tokForm := url.Values{
		"grant_type":  {service.CLIOAuthDeviceGrantType},
		"client_id":   {service.CLIClientID},
		"device_code": {deviceCode},
		"resource":    {service.CLIResource},
	}
	tokReq := httptest.NewRequest("POST", "/api/v1/cli/oauth/token", strings.NewReader(tokForm.Encode()))
	tokReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, tokReq)
	require.Equal(t, 200, w.Code)
	var tokResp service.CLIOAuthTokenResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &tokResp))
	require.True(t, strings.HasPrefix(tokResp.AccessToken, service.CLIAccessTokenPrefix))
	require.EqualValues(t, 43200, tokResp.ExpiresIn)

	// Access /api/v1/cli/v1/me with the exchanged token.
	meReq := httptest.NewRequest("GET", "/api/v1/cli/v1/me", nil)
	meReq.Header.Set("Authorization", "Bearer "+tokResp.AccessToken)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, meReq)
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), "Linux amd64")

	// Feature kill-switch disables new device starts and hides metadata declaration.
	t.Setenv("SUB2API_CLI_DEVICE_FLOW_ENABLED", "false")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/cli/oauth/metadata", nil))
	require.Equal(t, 200, w.Code)
	var disabledMeta map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &disabledMeta))
	require.NotContains(t, disabledMeta, "device_authorization_endpoint")
	require.Equal(t, true, disabledMeta["refresh_recovery_supported"])

	// Exercise the form binding and verify that only a digest reaches the repository.
	const attempt = "cli.refresh-test_01"
	refreshForm := url.Values{"grant_type": {"refresh_token"}, "client_id": {service.CLIClientID}, "refresh_token": {tokResp.RefreshToken}, "refresh_attempt_id": {attempt}}
	refreshReq := httptest.NewRequest(http.MethodPost, "/api/v1/cli/oauth/token", strings.NewReader(refreshForm.Encode()))
	refreshReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, refreshReq)
	require.Equal(t, http.StatusOK, w.Code)
	digest := sha256.Sum256([]byte(attempt))
	require.Equal(t, hex.EncodeToString(digest[:]), repo.attemptHash)
	require.NotContains(t, w.Body.String(), attempt)
	// Already issued access token remains valid when kill-switch is turned off!
	meReq2 := httptest.NewRequest("GET", "/api/v1/cli/v1/me", nil)
	meReq2.Header.Set("Authorization", "Bearer "+tokResp.AccessToken)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, meReq2)
	require.Equal(t, 200, w.Code)
}

func TestCLIDeviceBrowserRateLimitFailClose(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	cfg := &config.Config{}
	cfg.Server.FrontendURL = "https://panel.example"
	repo := newRouteDeviceMemRepo()
	oauthSvc := service.NewCLIOAuthService(repo, &routeDeviceUserRepo{users: repo.users})
	h := mcpRouteHandlers()
	h.CLIOAuth = handler.NewCLIOAuthHandler(oauthSvc, nil, nil, cfg)

	// Nil limiter must fail-close with 503.
	registerUserPrincipalRoutes(r.Group("/api/v1"), h, func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7})
		c.Next()
	}, mcpRouteNext, nil, nil, true)

	req := httptest.NewRequest("POST", "/api/v1/user/cli/device/preview", strings.NewReader(`{"user_code":"ABCDE-FGHJK"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusServiceUnavailable, w.Code)
	require.Contains(t, w.Body.String(), "CLI_LIMIT_UNAVAILABLE")
}
