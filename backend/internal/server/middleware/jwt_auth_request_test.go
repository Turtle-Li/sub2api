package middleware

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type requestAuthRepo struct {
	service.UserRepository
	user                   service.User
	err                    error
	reads, avatars, grants int
}

func (r *requestAuthRepo) GetByID(context.Context, int64) (*service.User, error) {
	r.reads++
	u := r.user
	return &u, r.err
}

func (r *requestAuthRepo) GetUserAvatar(context.Context, int64) (*service.UserAvatar, error) {
	r.avatars++
	return nil, nil
}

func (r *requestAuthRepo) HasStepUpGrant(_ context.Context, uid int64, session string) (bool, error) {
	r.grants++
	return uid == r.user.ID && session != "" && session != "u7", nil
}

func TestJWTAuthStepUpReusesOnlyFreshAuthenticatedUser(t *testing.T) {
	cfg := &config.Config{}
	cfg.JWT.Secret = strings.Repeat("x", 32)
	cfg.JWT.AccessTokenExpireMinutes = 60
	repo := &requestAuthRepo{user: service.User{ID: 7, Email: "jwt@example.com", Role: service.RoleUser, Status: service.StatusActive, TotpEnabled: true, TokenVersion: 3, PasswordHash: "hash", AllowedGroups: []int64{3}, RestrictPublicGroups: true, Concurrency: 9}}
	floor := 13
	repo.user.MembershipConcurrency = &floor
	auth := service.NewAuthService(nil, repo, nil, nil, cfg, nil, nil, nil, nil, nil, nil, nil, nil)
	users := service.NewUserService(repo, nil, nil, nil)
	token, err := auth.GenerateToken(context.Background(), &repo.user)
	require.NoError(t, err)
	r := gin.New()
	r.GET("/", jwtAuth(auth, users, nil, nil, nil), stepUpAuth(repo, users, nil), func(c *gin.Context) {
		subject, ok := GetAuthSubjectFromContext(c)
		require.True(t, ok)
		require.Equal(t, repo.user.AllowedGroups, subject.AllowedGroups)
		require.True(t, subject.RestrictPublicGroups)
		require.Equal(t, floor, subject.Concurrency)
		c.Status(204)
	})
	check := func(status int, reason string) {
		t.Helper()
		repo.reads = 0
		req := httptest.NewRequest("GET", "/", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, status, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), reason)
		require.Equal(t, 1, repo.reads)
		require.Zero(t, repo.avatars)
	}
	check(204, "")
	repo.user.TotpEnabled = false
	check(403, "STEP_UP_TOTP_NOT_ENABLED")
	repo.user.TokenVersion++
	check(401, "TOKEN_REVOKED")
	repo.user.Status = "disabled"
	check(401, "USER_INACTIVE")
	repo.user.Status = service.StatusActive
	repo.user.Email = "team-principal-7" + service.TeamPrincipalEmailDomain
	check(401, "USER_INACTIVE")
	require.Equal(t, 1, repo.grants)
}

type requestKeyRepo struct {
	service.ScopedAdminKeyRepository
	key *service.ScopedAdminKey
	err error
}

func (r *requestKeyRepo) InsertScopedAdminKey(_ context.Context, k *service.ScopedAdminKey) error {
	r.key = k
	return nil
}
func (r *requestKeyRepo) GetScopedAdminKey(context.Context, string) (*service.ScopedAdminKey, error) {
	return r.key, r.err
}
func (r *requestKeyRepo) TouchScopedAdminKey(context.Context, string, string, time.Time, string, time.Time) error {
	return errors.New("telemetry unavailable")
}

func TestAdminAuthCustomAdminStoreFailure(t *testing.T) {
	repo := &requestKeyRepo{}
	settings := service.NewSettingService(nil, nil)
	settings.SetScopedAdminKeyRepository(repo)
	key, _, err := settings.CreateScopedAdminKey(context.Background(), service.ScopedAdminKeyInput{Name: "read", Enabled: true}, 7)
	require.NoError(t, err)
	repo.key.Policy.FullAccess = true
	owner := &requestAuthRepo{user: service.User{ID: 7, Role: service.RoleAdmin, Status: service.StatusActive}}
	r := gin.New()
	r.GET("/api/v1/admin/users", gin.HandlerFunc(NewAdminAuthMiddleware(nil, service.NewUserService(owner, nil, nil, nil), settings, nil)), func(c *gin.Context) { c.Status(204) })
	check := func(status int, reason string) {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/v1/admin/users", nil)
		req.Header.Set("x-api-key", key)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, status, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), reason)
		require.NotContains(t, w.Body.String(), "private error")
	}
	repo.err = errors.New("private error")
	check(503, "SERVICE_UNAVAILABLE")
	repo.err = service.ErrScopedAdminKeyNotFound
	check(401, "INVALID_ADMIN_KEY")
	repo.err = nil
	owner.err = errors.New("private error")
	check(503, "SERVICE_UNAVAILABLE")
	owner.err = service.ErrUserNotFound
	check(401, "INVALID_ADMIN_KEY")
	owner.err = nil
	check(204, "")
	repo.key.Enabled = false
	check(401, "INVALID_ADMIN_KEY")
}
