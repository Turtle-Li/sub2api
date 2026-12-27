//go:build unit

package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type currentUserJWTRepo struct {
	userHandlerRepoStub
	reads, avatars, bonusReads int
}

func (r *currentUserJWTRepo) GetByID(ctx context.Context, id int64) (*service.User, error) {
	r.reads++
	u, err := r.userHandlerRepoStub.GetByID(ctx, id)
	u.AvatarURL = ""
	return u, err
}

func (r *currentUserJWTRepo) GetUserAvatar(ctx context.Context, id int64) (*service.UserAvatar, error) {
	r.avatars++
	return r.userHandlerRepoStub.GetUserAvatar(ctx, id)
}

func (r *currentUserJWTRepo) GetActiveBonusBuckets(context.Context, int64) ([]service.UserBonusBucket, error) {
	r.bonusReads++
	return []service.UserBonusBucket{{RemainingAmount: 12.5}}, nil
}

func TestAuthHandlerGetCurrentUserJWTLoadsProfileOnce(t *testing.T) {
	cfg := &config.Config{}
	cfg.JWT.Secret = "jwt-profile-test-secret-32-bytes"
	cfg.JWT.AccessTokenExpireMinutes = 60
	repo := &currentUserJWTRepo{userHandlerRepoStub: userHandlerRepoStub{user: &service.User{
		ID: 31, Email: "profile@example.com", Status: service.StatusActive, Role: service.RoleUser,
		AvatarURL: "https://cdn.example.com/me.png", AvatarSource: "remote_url",
	}}}
	auth := service.NewAuthService(nil, repo, nil, nil, cfg, nil, nil, nil, nil, nil, nil, nil, nil)
	h := &AuthHandler{userService: service.NewUserService(repo, nil, nil, nil)}
	token, err := auth.GenerateToken(context.Background(), repo.user)
	require.NoError(t, err)
	r := gin.New()
	r.GET("/auth/me", gin.HandlerFunc(middleware2.NewJWTAuthMiddleware(auth, h.userService, nil, nil)), h.GetCurrentUser)
	req := httptest.NewRequest("GET", "/auth/me", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, 200, w.Code)
	require.Equal(t, 1, repo.reads)
	require.Equal(t, 1, repo.avatars)
	require.Equal(t, 1, repo.bonusReads)
	var resp struct{ Data map[string]any }
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.Equal(t, repo.user.AvatarURL, resp.Data["avatar_url"])
	require.Equal(t, 12.5, resp.Data["bonus_balance"])
	require.NotEmpty(t, resp.Data["last_active_at"])
	require.Equal(t, config.RunModeStandard, resp.Data["run_mode"])
}

func TestAuthHandlerGetCurrentUserReturnsProfileCompatibilityFields(t *testing.T) {
	gin.SetMode(gin.TestMode)

	verifiedAt := time.Date(2026, 4, 20, 8, 30, 0, 0, time.UTC)
	repo := &userHandlerRepoStub{
		user: &service.User{
			ID:            31,
			Email:         "me@example.com",
			Username:      "linuxdo-handle",
			Role:          service.RoleUser,
			Status:        service.StatusActive,
			CanCreateTeam: true,
			AvatarURL:     "https://cdn.example.com/linuxdo.png",
			AvatarSource:  "remote_url",
		},
		identities: []service.UserAuthIdentityRecord{
			{
				ProviderType:    "linuxdo",
				ProviderKey:     "linuxdo",
				ProviderSubject: "linuxdo-subject-31",
				VerifiedAt:      &verifiedAt,
				Metadata: map[string]any{
					"username":   "linuxdo-handle",
					"avatar_url": "https://cdn.example.com/linuxdo.png",
				},
			},
		},
	}

	handler := &AuthHandler{
		userService: service.NewUserService(repo, nil, nil, nil),
	}

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 31})

	handler.GetCurrentUser(c)

	require.Equal(t, http.StatusOK, recorder.Code)

	var resp struct {
		Code int            `json:"code"`
		Data map[string]any `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &resp))
	require.Equal(t, 0, resp.Code)
	require.Equal(t, true, resp.Data["email_bound"])
	require.Equal(t, true, resp.Data["linuxdo_bound"])
	require.Equal(t, true, resp.Data["can_create_team"])
	require.Equal(t, "https://cdn.example.com/linuxdo.png", resp.Data["avatar_url"])

	authBindings, ok := resp.Data["auth_bindings"].(map[string]any)
	require.True(t, ok)
	linuxdoBinding, ok := authBindings["linuxdo"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, true, linuxdoBinding["bound"])

	avatarSource, ok := resp.Data["avatar_source"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "linuxdo", avatarSource["provider"])
	require.Equal(t, "linuxdo", avatarSource["source"])

	profileSources, ok := resp.Data["profile_sources"].(map[string]any)
	require.True(t, ok)
	usernameSource, ok := profileSources["username"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "linuxdo", usernameSource["provider"])
	require.Equal(t, "linuxdo", usernameSource["source"])
}
