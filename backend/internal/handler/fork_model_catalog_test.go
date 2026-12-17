package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestToForkCatalogResponseDTO_LocalizesAndWhitelistsFields(t *testing.T) {
	inPrice := 2.5e-6
	outPrice := 10e-6
	effIn := 1.5
	effOut := 6.0

	src := &service.PublicModelCatalog{
		Revision:     "rev-1",
		Description:  "Standard pricing",
		Currency:     "CNY",
		USDToCNYRate: 7.2,
		Chat: service.PublicCatalogChat{
			Models: []service.PublicChatModel{
				{
					ID:                   "gpt-5.4",
					Label:                "GPT 5.4",
					Vendor:               "openai",
					BestInputPerMillion:  &effIn,
					BestOutputPerMillion: &effOut,
					BestCurrency:         "CNY",
					MinRateMultiplier:    0.6,
					HasPayg:              true,
					OfficialPricing: &service.PlazaOfficialPricing{
						InputPrice:  &inPrice,
						OutputPrice: &outPrice,
					},
					Channels: []service.PublicChatChannel{
						{
							GroupID:          11,
							GroupName:        "默认英文名",
							GroupDescription: "Default desc",
							GroupI18n: service.GroupI18n{
								"zh": {Name: "标准按量通道", Description: "中文说明"},
								"en": {Name: "Standard PayG", Description: "English desc"},
							},
							Platform:                  "openai",
							SubscriptionType:          "standard",
							RateMultiplier:            0.6,
							DisplayCurrency:           "CNY",
							DisplayUSDRate:            1,
							EffectiveInputPerMillion:  &effIn,
							EffectiveOutputPerMillion: &effOut,
							Pricing: &service.ChannelModelPricing{
								ID:          999,
								ChannelID:   888,
								BillingMode: service.BillingModeToken,
								InputPrice:  &inPrice,
								OutputPrice: &outPrice,
							},
							TimePricing: &service.TimePricingSchedule{
								Timezone: "Asia/Shanghai",
								Periods:  []service.TimePricingPeriod{{StartTime: "00:30", EndTime: "08:30", Multiplier: 0.5}},
							},
						},
					},
				},
			},
		},
	}

	dtoZh := toForkCatalogResponseDTO(src, "zh-CN,zh;q=0.9")
	require.Len(t, dtoZh.Chat.Models, 1)
	require.Equal(t, "标准按量通道", dtoZh.Chat.Models[0].Channels[0].GroupName)
	require.Equal(t, "中文说明", dtoZh.Chat.Models[0].Channels[0].GroupDescription)

	dtoEn := toForkCatalogResponseDTO(src, "en-US,en;q=0.9")
	require.Equal(t, "Standard PayG", dtoEn.Chat.Models[0].Channels[0].GroupName)

	raw, err := json.Marshal(dtoZh)
	require.NoError(t, err)
	body := string(raw)
	// Must use snake_case JSON fields and never leak internal ChannelID.
	require.Contains(t, body, `"input_price"`)
	require.Contains(t, body, `"timezone":"Asia/Shanghai"`)
	require.NotContains(t, body, `"channel_id"`)
	require.NotContains(t, body, `"InputPrice"`)
}

func TestForkModelCatalogHandler_RespectsRuntimeFlags(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("returns 404 when plaza disabled", func(t *testing.T) {
		settings := service.NewSettingService(&stubCatalogSettingRepo{
			values: map[string]string{
				service.SettingKeyModelPlazaEnabled: "false",
			},
		}, &config.Config{})
		h := NewForkModelCatalogHandler(service.NewForkModelCatalogService(nil, settings, nil, nil, nil, nil, nil, nil, nil, &config.Config{}), settings)

		r := gin.New()
		r.GET("/api/v1/catalog", h.Get)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/catalog", nil))
		require.Equal(t, http.StatusNotFound, w.Code)
	})

	t.Run("returns 401 when require_auth enabled and anonymous", func(t *testing.T) {
		settings := service.NewSettingService(&stubCatalogSettingRepo{
			values: map[string]string{
				service.SettingKeyModelPlazaEnabled:     "true",
				service.SettingKeyModelPlazaRequireAuth: "true",
			},
		}, &config.Config{})
		h := NewForkModelCatalogHandler(service.NewForkModelCatalogService(nil, settings, nil, nil, nil, nil, nil, nil, nil, &config.Config{}), settings)

		r := gin.New()
		r.GET("/api/v1/catalog", h.Get)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/catalog", nil))
		require.Equal(t, http.StatusUnauthorized, w.Code)
	})

	t.Run("returns 200 public catalog when enabled", func(t *testing.T) {
		settings := service.NewSettingService(&stubCatalogSettingRepo{
			values: map[string]string{
				service.SettingKeyModelPlazaEnabled:     "true",
				service.SettingKeyModelPlazaRequireAuth: "false",
			},
		}, &config.Config{})
		h := NewForkModelCatalogHandler(service.NewForkModelCatalogService(nil, settings, nil, nil, nil, nil, nil, nil, nil, &config.Config{}), settings)

		r := gin.New()
		r.GET("/api/v1/catalog", h.Get)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/catalog", nil))
		require.Equal(t, http.StatusOK, w.Code)
		require.Contains(t, w.Header().Get("Cache-Control"), "public")
		require.Contains(t, w.Header().Get("Vary"), "Accept-Language")
	})
}

type stubCatalogSettingRepo struct {
	service.SettingRepository
	values map[string]string
}

func (s *stubCatalogSettingRepo) GetValue(_ context.Context, key string) (string, error) {
	if v, ok := s.values[key]; ok {
		return v, nil
	}
	return "", service.ErrSettingNotFound
}

func (s *stubCatalogSettingRepo) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	out := make(map[string]string, len(keys))
	for _, k := range keys {
		if v, ok := s.values[k]; ok {
			out[k] = v
		}
	}
	return out, nil
}
