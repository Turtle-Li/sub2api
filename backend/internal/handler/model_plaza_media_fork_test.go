//go:build unit

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type mediaHandlerSettingRepoStub struct {
	service.SettingRepository
	values map[string]string
}

func (r *mediaHandlerSettingRepoStub) GetValue(_ context.Context, key string) (string, error) {
	if v, ok := r.values[key]; ok {
		return v, nil
	}
	return "", service.ErrSettingNotFound
}

func (r *mediaHandlerSettingRepoStub) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	out := make(map[string]string, len(keys))
	for _, k := range keys {
		if v, ok := r.values[k]; ok {
			out[k] = v
		}
	}
	return out, nil
}

type mediaHandlerGroupRepoStub struct {
	service.GroupRepository
	groups map[int64]*service.Group
}

func (r *mediaHandlerGroupRepoStub) GetByID(_ context.Context, id int64) (*service.Group, error) {
	g, ok := r.groups[id]
	if !ok {
		return nil, service.ErrGroupNotFound
	}
	clone := *g
	return &clone, nil
}

func (r *mediaHandlerGroupRepoStub) GetByIDLite(ctx context.Context, id int64) (*service.Group, error) {
	return r.GetByID(ctx, id)
}

type mediaHandlerAccountRepoStub struct {
	service.AccountRepository
	accounts []service.Account
}

func (r *mediaHandlerAccountRepoStub) ListSchedulableByGroupID(_ context.Context, _ int64) ([]service.Account, error) {
	return r.accounts, nil
}

type mediaHandlerUserRepoFailStub struct {
	service.UserRepository
}

func (r *mediaHandlerUserRepoFailStub) GetByID(_ context.Context, _ int64) (*service.User, error) {
	return nil, errors.New("db unavailable")
}

func TestModelPlazaMediaPublicMetadata(t *testing.T) {
	catalog := &service.MediaPlazaCatalog{Groups: []service.MediaPlazaGroup{{Name: "渠道", Description: "relay", Models: []service.MediaPlazaModel{
		{ID: "seedance-2.5", Label: "上游", Provider: "cooling", ReplacementModel: "UPSTREAM-2", Availability: "delisted", Official: []service.MediaPlazaOfficialPrice{{SourceName: "代理"}}},
		{ID: "channel-test"},
	}}}, Bundles: []service.MediaPlazaBundle{{Slots: []service.MediaPlazaBundleSlot{{LeafGroupName: "冷却", ModelPreview: []string{"relay"}}}}}}
	sanitizePublicMediaCatalog(catalog)
	raw, err := json.Marshal(catalog)
	require.NoError(t, err)
	for _, word := range []string{"渠道", "relay", "上游", "cooling", "upstream", "代理", "channel", "冷却"} {
		require.NotContains(t, strings.ToLower(string(raw)), word)
	}
	require.Contains(t, string(raw), "seedance-2.5")
	require.Contains(t, string(raw), "delisted")
}

func TestModelPlazaMediaHandler_FeatureFlagAndAuthGuards(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("nil_setting_service_returns_404", func(t *testing.T) {
		h := &ModelPlazaMediaHandler{}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/model-plaza/media", nil)
		h.Get(c)
		require.Equal(t, http.StatusNotFound, w.Code)
	})

	t.Run("default_disabled_returns_404", func(t *testing.T) {
		settingSvc := service.NewSettingService(&mediaHandlerSettingRepoStub{values: map[string]string{
			service.SettingKeyModelPlazaEnabled: "true",
		}}, &config.Config{})
		mediaSvc := service.NewModelPlazaMediaService(&mediaHandlerGroupRepoStub{}, settingSvc, nil, nil, nil, nil, nil, &config.Config{})
		h := NewModelPlazaMediaHandler(mediaSvc, nil, settingSvc)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/model-plaza/media", nil)
		h.Get(c)
		require.Equal(t, http.StatusNotFound, w.Code)
	})

	t.Run("plaza_disabled_returns_404_even_if_media_enabled", func(t *testing.T) {
		settingSvc := service.NewSettingService(&mediaHandlerSettingRepoStub{values: map[string]string{
			service.SettingKeyModelPlazaEnabled: "false",
			"model_plaza_media_projection":      `{"enabled":true}`,
		}}, &config.Config{})
		mediaSvc := service.NewModelPlazaMediaService(&mediaHandlerGroupRepoStub{}, settingSvc, nil, nil, nil, nil, nil, &config.Config{})
		h := NewModelPlazaMediaHandler(mediaSvc, nil, settingSvc)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/model-plaza/media", nil)
		h.Get(c)
		require.Equal(t, http.StatusNotFound, w.Code)
	})

	t.Run("require_auth_blocks_anonymous_with_401", func(t *testing.T) {
		settingSvc := service.NewSettingService(&mediaHandlerSettingRepoStub{values: map[string]string{
			service.SettingKeyModelPlazaEnabled:     "true",
			service.SettingKeyModelPlazaRequireAuth: "true",
			"model_plaza_media_projection":          `{"enabled":true}`,
		}}, &config.Config{})
		mediaSvc := service.NewModelPlazaMediaService(&mediaHandlerGroupRepoStub{}, settingSvc, nil, nil, nil, nil, nil, &config.Config{})
		h := NewModelPlazaMediaHandler(mediaSvc, nil, settingSvc)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/model-plaza/media", nil)
		h.Get(c)
		require.Equal(t, http.StatusUnauthorized, w.Code)
	})

	t.Run("authed_visibility_failure_does_not_degrade_to_anonymous", func(t *testing.T) {
		settingSvc := service.NewSettingService(&mediaHandlerSettingRepoStub{values: map[string]string{
			service.SettingKeyModelPlazaEnabled: "true",
			"model_plaza_media_projection":      `{"enabled":true}`,
		}}, &config.Config{})
		mediaSvc := service.NewModelPlazaMediaService(&mediaHandlerGroupRepoStub{}, settingSvc, nil, nil, nil, nil, nil, &config.Config{})
		apiKeySvc := service.NewAPIKeyService(nil, &mediaHandlerUserRepoFailStub{}, &mediaHandlerGroupRepoStub{}, nil, nil, nil, &config.Config{})
		h := NewModelPlazaMediaHandler(mediaSvc, apiKeySvc, settingSvc)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/model-plaza/media", nil)
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 99, Concurrency: 1})
		h.Get(c)
		require.Equal(t, http.StatusInternalServerError, w.Code)
	})

	t.Run("enabled_anonymous_returns_localized_catalog_and_headers", func(t *testing.T) {
		ttsPrice := 120.0
		g51 := &service.Group{
			ID: 51, Name: "配音组", Description: "中文描述",
			I18n: service.GroupI18n{
				"en": {Name: "Voice Group", Description: "English desc"},
			},
			Platform: service.PlatformComposite, Status: service.StatusActive,
			SubscriptionType: service.SubscriptionTypeStandard, RateMultiplier: 1.0,
			AudioTTSPricePerMillionChars: &ttsPrice,
			ModelAllowlist:               service.GroupModelAllowlist{Enabled: true, Models: []string{"tts-1"}},
			UpdatedAt:                    time.Now().UTC(),
		}
		cfg := &config.Config{}
		settingSvc := service.NewSettingService(&mediaHandlerSettingRepoStub{values: map[string]string{
			service.SettingKeyModelPlazaEnabled: "true",
			"model_plaza_media_projection":      `{"enabled":true,"include_published_bundles":false}`,
			"audio_studio_wallet":               `{"group_id":51,"account_ids":[]}`,
		}}, cfg)
		groupRepo := &mediaHandlerGroupRepoStub{groups: map[int64]*service.Group{51: g51}}
		accRepo := &mediaHandlerAccountRepoStub{accounts: []service.Account{{
			ID: 1, GroupIDs: []int64{51}, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
			Status: service.StatusActive, Schedulable: true,
			Credentials: map[string]any{"api_key": "k", "model_mapping": map[string]any{"tts-1": "tts-1"}},
		}}}
		bill := service.NewBillingService(cfg, nil)
		apiKeySvc := service.NewAPIKeyService(nil, nil, groupRepo, nil, nil, nil, cfg)
		gw := service.NewOpenAIGatewayService(accRepo, nil, nil, nil, nil, nil, nil, cfg, nil, nil, bill, nil, nil, nil, nil, nil, nil, service.NewModelPricingResolver(nil, bill), nil, nil, settingSvc, nil)
		mediaSvc := service.NewModelPlazaMediaService(groupRepo, settingSvc, gw, nil, apiKeySvc, nil, bill, cfg)
		h := NewModelPlazaMediaHandler(mediaSvc, apiKeySvc, settingSvc)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/model-plaza/media", nil)
		c.Request.Header.Set("Accept-Language", "en-US,en;q=0.9")
		h.Get(c)

		require.Equal(t, http.StatusOK, w.Code)
		require.Contains(t, w.Header().Values("Vary"), "Accept-Language")
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))

		var resp struct {
			Code int                       `json:"code"`
			Data service.MediaPlazaCatalog `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		require.Equal(t, 0, resp.Code)
		require.Len(t, resp.Data.Groups, 1)
		require.Equal(t, "Voice Group", resp.Data.Groups[0].Name)
		require.Equal(t, "English desc", resp.Data.Groups[0].Description)
	})
}
