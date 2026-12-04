package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type fakeStudioPlainAPIKeyRepo struct {
	service.APIKeyRepository
	mu      sync.Mutex
	nextID  int64
	keys    []service.APIKey
	created int
}

func (r *fakeStudioPlainAPIKeyRepo) ActiveStudioAgentKey(ctx context.Context, user int64, kind string) (*service.StudioAgentKey, error) {
	return nil, nil
}
func (r *fakeStudioPlainAPIKeyRepo) CreateStudioAgentKey(ctx context.Context, user int64, kind, hash string, channels []service.StudioAgentChannel, maxKeys int) (int64, error) {
	return 0, nil
}
func (r *fakeStudioPlainAPIKeyRepo) RevokeStudioAgentKey(ctx context.Context, user int64, kind string, id int64) error {
	return nil
}
func (r *fakeStudioPlainAPIKeyRepo) FindStudioAgentKey(ctx context.Context, kind, hash string) (*service.StudioAgentKey, error) {
	return nil, service.ErrStudioAgentInvalid
}
func (r *fakeStudioPlainAPIKeyRepo) StudioAgentBinding(ctx context.Context, kind, hash string, group int64) (int64, int64, error) {
	return 0, 0, service.ErrStudioAgentInvalid
}
func (r *fakeStudioPlainAPIKeyRepo) StudioAgentCharges(ctx context.Context, user, key, group int64) ([]service.StudioAgentCharge, error) {
	return nil, nil
}

func (r *fakeStudioPlainAPIKeyRepo) ListAllByUserID(ctx context.Context, userID int64, filters service.APIKeyListFilters) ([]service.APIKey, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []service.APIKey
	for _, k := range r.keys {
		if k.UserID != userID {
			continue
		}
		if filters.Status != "" && k.Status != filters.Status {
			continue
		}
		if filters.GroupID != nil && (k.GroupID == nil || *k.GroupID != *filters.GroupID) {
			continue
		}
		out = append(out, k)
	}
	return out, nil
}

func (r *fakeStudioPlainAPIKeyRepo) ListByUserID(ctx context.Context, userID int64, params pagination.PaginationParams, filters service.APIKeyListFilters) ([]service.APIKey, *pagination.PaginationResult, error) {
	items, err := r.ListAllByUserID(ctx, userID, filters)
	return items, &pagination.PaginationResult{Total: int64(len(items)), Page: 1, PageSize: len(items)}, err
}

func (r *fakeStudioPlainAPIKeyRepo) Create(ctx context.Context, key *service.APIKey) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.nextID++
	key.ID = r.nextID
	if key.CreatedAt.IsZero() {
		key.CreatedAt = time.Now()
	}
	r.keys = append(r.keys, *key)
	r.created++
	return nil
}

type fakeStudioPlainUserRepo struct {
	service.UserRepository
	user *service.User
}

func (r *fakeStudioPlainUserRepo) GetByID(ctx context.Context, id int64) (*service.User, error) {
	cp := *r.user
	return &cp, nil
}

type fakeStudioPlainGroupRepo struct {
	service.GroupRepository
	groups []service.Group
}

func (r *fakeStudioPlainGroupRepo) ListActive(ctx context.Context) ([]service.Group, error) {
	out := make([]service.Group, len(r.groups))
	copy(out, r.groups)
	return out, nil
}

func (r *fakeStudioPlainGroupRepo) GetByID(ctx context.Context, id int64) (*service.Group, error) {
	for i := range r.groups {
		if r.groups[i].ID == id {
			cp := r.groups[i]
			return &cp, nil
		}
	}
	return nil, service.ErrGroupNotFound
}

type fakeStudioPlainSubRepo struct {
	service.UserSubscriptionRepository
}

func (r *fakeStudioPlainSubRepo) ListActiveByUserID(ctx context.Context, userID int64) ([]service.UserSubscription, error) {
	return nil, nil
}

type fakeStudioWalletSettings struct {
	cfg service.ImageStudioWalletConfig
}

func (f fakeStudioWalletSettings) ImageStudioWalletConfig(ctx context.Context) (service.ImageStudioWalletConfig, error) {
	return f.cfg, nil
}

func (f fakeStudioWalletSettings) SetImageStudioWalletConfig(ctx context.Context, expected, config service.ImageStudioWalletConfig) (service.ImageStudioWalletConfig, error) {
	return config, nil
}

func setupStudioAgentPlainKeyRouter(t *testing.T, repo *fakeStudioPlainAPIKeyRepo, groups []service.Group, walletGroupID int64, user *service.User) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{}
	cfg.Gateway.VideoStudioEnabled = true
	cfg.Gateway.VideoStudioUnifiedGroupID = 50
	svc := service.NewAPIKeyService(
		repo,
		&fakeStudioPlainUserRepo{user: user},
		&fakeStudioPlainGroupRepo{groups: groups},
		&fakeStudioPlainSubRepo{},
		nil,
		nil,
		cfg,
	)
	h := NewAPIKeyHandler(svc)
	if walletGroupID > 0 {
		h.SetImageStudioWalletSettings(fakeStudioWalletSettings{
			cfg: service.ImageStudioWalletConfig{GroupID: walletGroupID, AccountIDs: []int64{3}},
		})
	}
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: user.ID})
		c.Next()
	})
	g := r.Group("/api/v1/studio-agent/:kind")
	g.GET("/settings", h.StudioAgentManage)
	g.POST("/plain-key", h.StudioAgentEnsurePlainKey)
	return r
}

func TestStudioAgentPlainKey_ImageAndVideoReuseOrAutoCreateOnlyUnifiedGroup(t *testing.T) {
	groups := []service.Group{
		{
			ID:                        6,
			Name:                      "按量",
			Platform:                  service.PlatformOpenAI,
			Status:                    service.StatusActive,
			SubscriptionType:          service.SubscriptionTypeStandard,
			AllowImageGeneration:      true,
			AllowBatchImageGeneration: true,
		},
		{
			ID:                        45,
			Name:                      "生图",
			Platform:                  service.PlatformOpenAI,
			Status:                    service.StatusActive,
			SubscriptionType:          service.SubscriptionTypeStandard,
			AllowImageGeneration:      true,
			AllowBatchImageGeneration: true,
		},
		{
			ID:                   50,
			Name:                 "生视频",
			Platform:             service.PlatformOpenAI,
			Status:               service.StatusActive,
			SubscriptionType:     service.SubscriptionTypeStandard,
			AllowImageGeneration: true,
			ModelAllowlist: service.GroupModelAllowlist{
				Enabled: true,
				Models:  []string{"muse-video", "minimax/h3", "kling-video-v3"},
			},
		},
	}

	user := &service.User{ID: 7, Status: service.StatusActive}
	repo := &fakeStudioPlainAPIKeyRepo{nextID: 10}
	router := setupStudioAgentPlainKeyRouter(t, repo, groups, 45, user)

	for _, tc := range []struct {
		kind      string
		wantGroup int64
		wantName  string
	}{
		{kind: "image", wantGroup: 45, wantName: "生图-AI接入"},
		{kind: "video", wantGroup: 50, wantName: "生视频-AI接入"},
	} {
		// 1) Initial settings: target_channel is the dedicated unified group, plain_key is null.
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/studio-agent/"+tc.kind+"/settings", nil)
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)

		var settingsResp struct {
			Data struct {
				TargetChannel *service.StudioAgentChannel `json:"target_channel"`
				PlainKey      *struct {
					ID      int64  `json:"id"`
					Key     string `json:"key"`
					GroupID *int64 `json:"group_id"`
				} `json:"plain_key"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &settingsResp))
		require.NotNil(t, settingsResp.Data.TargetChannel)
		require.Equal(t, tc.wantGroup, settingsResp.Data.TargetChannel.ID)
		require.Nil(t, settingsResp.Data.PlainKey)

		// 2) First POST /plain-key creates one key bound strictly to the unified group.
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodPost, "/api/v1/studio-agent/"+tc.kind+"/plain-key", nil)
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)

		var ensureResp struct {
			Data struct {
				Created bool `json:"created"`
				Key     struct {
					ID      int64  `json:"id"`
					Key     string `json:"key"`
					Name    string `json:"name"`
					GroupID *int64 `json:"group_id"`
				} `json:"key"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &ensureResp))
		require.True(t, ensureResp.Data.Created)
		require.NotEmpty(t, ensureResp.Data.Key.Key)
		require.Equal(t, tc.wantName, ensureResp.Data.Key.Name)
		require.NotNil(t, ensureResp.Data.Key.GroupID)
		require.Equal(t, tc.wantGroup, *ensureResp.Data.Key.GroupID)
		firstID := ensureResp.Data.Key.ID
		firstSecret := ensureResp.Data.Key.Key

		// 3) Second POST /plain-key reuses the existing key without creating a duplicate.
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodPost, "/api/v1/studio-agent/"+tc.kind+"/plain-key", nil)
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)

		ensureResp.Data.Created = true
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &ensureResp))
		require.False(t, ensureResp.Data.Created)
		require.Equal(t, firstID, ensureResp.Data.Key.ID)
		require.Equal(t, firstSecret, ensureResp.Data.Key.Key)

		// 4) Subsequent GET /settings returns plain_key directly.
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/api/v1/studio-agent/"+tc.kind+"/settings", nil)
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)

		settingsResp.Data.PlainKey = nil
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &settingsResp))
		require.NotNil(t, settingsResp.Data.PlainKey)
		require.Equal(t, firstID, settingsResp.Data.PlainKey.ID)
		require.Equal(t, firstSecret, settingsResp.Data.PlainKey.Key)
	}
	require.Equal(t, 2, repo.created)
}

func TestStudioAgentPlainKey_RefusesOtherGroupsWhenUnifiedGroupUnavailable(t *testing.T) {
	// User only sees a non-unified group (#6 按量), not the configured unified image group (#45).
	groups := []service.Group{
		{
			ID:                        6,
			Name:                      "按量",
			Platform:                  service.PlatformOpenAI,
			Status:                    service.StatusActive,
			SubscriptionType:          service.SubscriptionTypeStandard,
			AllowImageGeneration:      true,
			AllowBatchImageGeneration: true,
		},
	}
	user := &service.User{ID: 7, Status: service.StatusActive}
	repo := &fakeStudioPlainAPIKeyRepo{nextID: 10}
	router := setupStudioAgentPlainKeyRouter(t, repo, groups, 45, user)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/studio-agent/image/settings", nil)
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var settingsResp struct {
		Data struct {
			TargetChannel *service.StudioAgentChannel `json:"target_channel"`
			PlainKey      any                         `json:"plain_key"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &settingsResp))
	require.Nil(t, settingsResp.Data.TargetChannel)
	require.Nil(t, settingsResp.Data.PlainKey)

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/studio-agent/image/plain-key", nil)
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Zero(t, repo.created)
}
