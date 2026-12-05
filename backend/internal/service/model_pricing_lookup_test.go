//go:build unit

package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestCustomModelPricingDefaultsHotOverlayAndNativeCNY(t *testing.T) {
	ctx := context.Background()
	settingRepo := &claudePaidFallbackSettingRepo{values: map[string]string{}}
	settings := NewSettingService(settingRepo, nil)
	pricingSvc := NewPricingService(&config.Config{}, nil)
	billingSvc := NewBillingService(&config.Config{}, pricingSvc)
	settings.SetCustomModelPricingChangeHook(pricingSvc.SetDynamicPricingOverrides)

	// Initially unknown model fails closed for authoring.
	require.False(t, billingSvc.HasIdentifiedTokenPricing("brand-new-model-x"))
	_, err := billingSvc.GetModelPricingForAuthoring("brand-new-model-x", PricingCurrencyCNY)
	require.ErrorIs(t, err, ErrModelPricingUnavailable)

	// Save a native CNY custom default price -> immediately recognized for both CNY and USD.
	items, err := settings.UpsertCustomModelPricingDefaults(ctx, []CustomModelPricingEntry{
		{
			Model:             "brand-new-model-x",
			Platform:          PlatformKimi,
			Currency:          PricingCurrencyCNY,
			InputPrice:        12e-6,
			OutputPrice:       60e-6,
			CacheWritePrice:   12e-6,
			CacheWrite1hPrice: 24e-6,
			CacheReadPrice:    1.2e-6,
			Source:            "ai_custom_api",
			SourceURL:         "https://platform.kimi.com/docs/pricing/chat",
		},
	})
	require.NoError(t, err)
	require.Len(t, items, 1)

	require.True(t, billingSvc.HasIdentifiedTokenPricing("brand-new-model-x"))
	cnyCard, err := billingSvc.GetModelPricingForAuthoring("brand-new-model-x", PricingCurrencyCNY)
	require.NoError(t, err)
	require.InDelta(t, 12e-6, cnyCard.InputPricePerToken, 1e-12)
	require.InDelta(t, 60e-6, cnyCard.OutputPricePerToken, 1e-12)
	require.InDelta(t, 24e-6, cnyCard.CacheCreation1hPrice, 1e-12)
	require.True(t, cnyCard.SupportsCacheBreakdown)

	usdCard, err := billingSvc.GetModelPricingForAuthoring("brand-new-model-x", PricingCurrencyUSD)
	require.NoError(t, err)
	require.Greater(t, usdCard.InputPricePerToken, 0.0)

	// Delete custom default -> immediately disappears from memory overlay.
	remaining, err := settings.DeleteCustomModelPricingDefault(ctx, "brand-new-model-x")
	require.NoError(t, err)
	require.Empty(t, remaining)
	require.False(t, billingSvc.HasIdentifiedTokenPricing("brand-new-model-x"))
}

func TestModelPricingLookupSettingsMaskAndPreserveKey(t *testing.T) {
	ctx := context.Background()
	settingRepo := &claudePaidFallbackSettingRepo{values: map[string]string{}}
	cfg := &config.Config{}
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	cfg.Security.URLAllowlist.AllowPrivateHosts = true
	settings := NewSettingService(settingRepo, cfg)

	saved, err := settings.UpdateModelPricingLookupSettings(ctx, &ModelPricingLookupSettings{
		Enabled:             true,
		EnablePublicCatalog: true,
		AIMode:              ModelPricingLookupAIModeCustomAPI,
		CustomBaseURL:       "https://api.example.com/v1",
		CustomAPIKey:        "sk-secret-key",
		CustomModel:         "sonar-pro",
		TimeoutSeconds:      30,
	})
	require.NoError(t, err)
	require.True(t, saved.CustomAPIKeySet)
	require.Empty(t, saved.CustomAPIKey, "API key must never be returned in masked response")

	// Updating another field with empty CustomAPIKey must preserve saved key.
	saved2, err := settings.UpdateModelPricingLookupSettings(ctx, &ModelPricingLookupSettings{
		Enabled:             true,
		EnablePublicCatalog: true,
		AIMode:              ModelPricingLookupAIModeCustomAPI,
		CustomBaseURL:       "https://api.example.com/v1",
		CustomAPIKey:        "",
		CustomModel:         "sonar-reasoning",
		TimeoutSeconds:      45,
	})
	require.NoError(t, err)
	require.True(t, saved2.CustomAPIKeySet)

	raw, err := settings.getModelPricingLookupSettingsRaw(ctx)
	require.NoError(t, err)
	require.Equal(t, "sk-secret-key", raw.CustomAPIKey)
	require.Equal(t, "sonar-reasoning", raw.CustomModel)
}

func TestModelPricingLookupL1PublicCatalogAndL2AIModes(t *testing.T) {
	ctx := context.Background()
	modelsDevServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"openai": map[string]any{
				"id":   "openai",
				"name": "OpenAI",
				"doc":  "https://openai.com/api/pricing/",
				"models": map[string]any{
					"gpt-6.9-nova": map[string]any{
						"id":   "gpt-6.9-nova",
						"name": "GPT-6.9 Nova",
						"cost": map[string]float64{
							"input":       3.0,
							"output":      15.0,
							"cache_read":  0.3,
							"cache_write": 3.75,
						},
					},
				},
			},
		})
	}))
	defer modelsDevServer.Close()

	openRouterServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{
					"id":   "anthropic/claude-opus-5.8",
					"name": "Claude Opus 5.8",
					"pricing": map[string]string{
						"prompt":            "0.000005",
						"completion":        "0.000025",
						"input_cache_read":  "0.0000005",
						"input_cache_write": "0.00000625",
					},
				},
			},
		})
	}))
	defer openRouterServer.Close()

	aiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		resp := map[string]any{
			"choices": []map[string]any{
				{
					"message": map[string]any{
						"content": "```json\n" + `{
							"found": true,
							"currency": "CNY",
							"input_per_mtok": 14.0,
							"output_per_mtok": 70.0,
							"cache_write_per_mtok": 14.0,
							"cache_read_per_mtok": 1.4,
							"source_url": "https://platform.moonshot.cn/docs/pricing/chat",
							"source_title": "Kimi Official Pricing",
							"confidence": "high",
							"notes": "Verified from official docs"
						}` + "\n```",
					},
				},
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer aiServer.Close()

	settingRepo := &claudePaidFallbackSettingRepo{values: map[string]string{}}
	cfg := &config.Config{}
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	cfg.Security.URLAllowlist.AllowPrivateHosts = true
	settings := NewSettingService(settingRepo, cfg)
	_, err := settings.UpdateModelPricingLookupSettings(ctx, &ModelPricingLookupSettings{
		Enabled:             true,
		EnablePublicCatalog: true,
		AIMode:              ModelPricingLookupAIModeCustomAPI,
		CustomBaseURL:       aiServer.URL + "/v1",
		CustomAPIKey:        "test-key",
		CustomModel:         "search-model",
		TimeoutSeconds:      15,
	})
	require.NoError(t, err)

	pricingSvc := NewPricingService(cfg, nil)
	billingSvc := NewBillingService(cfg, pricingSvc)
	lookupSvc := NewModelPricingLookupService(cfg, settings, pricingSvc, billingSvc, nil, nil, nil, nil, nil)
	lookupSvc.modelsDevURL = modelsDevServer.URL
	lookupSvc.openRouterURL = openRouterServer.URL
	lookupSvc.httpClient = modelsDevServer.Client()

	results, err := lookupSvc.LookupBatch(ctx, ModelPricingLookupRequest{
		Models:   []string{"gpt-6.9-nova", "claude-opus-5-8", "kimi-k4-ultra"},
		Currency: PricingCurrencyUSD,
	})
	require.NoError(t, err)
	require.Len(t, results, 3)

	// 1. models.dev hit
	require.True(t, results[0].Found)
	require.Equal(t, "models_dev", results[0].Source)
	require.InDelta(t, 3e-6, *results[0].InputPrice, 1e-12)
	require.InDelta(t, 15e-6, *results[0].OutputPrice, 1e-12)
	require.Equal(t, "https://openai.com/api/pricing/", results[0].SourceURL)

	// 2. OpenRouter hit with hyphen/dot exact version normalization (claude-opus-5-8 -> anthropic/claude-opus-5.8)
	require.True(t, results[1].Found)
	require.Equal(t, "openrouter", results[1].Source)
	require.InDelta(t, 5e-6, *results[1].InputPrice, 1e-12)
	require.InDelta(t, 25e-6, *results[1].OutputPrice, 1e-12)

	// 3. L2 AI custom API hit (CNY native quote converted to requested USD)
	require.True(t, results[2].Found)
	require.Equal(t, "ai_custom_api", results[2].Source)
	require.Equal(t, PricingCurrencyCNY, results[2].OriginalCurrency)
	require.Equal(t, PricingCurrencyUSD, results[2].Currency)
	require.NotNil(t, results[2].InputPrice)
	require.Greater(t, *results[2].InputPrice, 0.0)
	require.Equal(t, "https://platform.moonshot.cn/docs/pricing/chat", results[2].SourceURL)

	// Guardrail: reject absurd out-of-range AI prices.
	outOfRangeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"content": `{"found":true,"currency":"USD","input_per_mtok":999999,"output_per_mtok":10}`}},
			},
		})
	}))
	defer outOfRangeServer.Close()
	_, err = settings.UpdateModelPricingLookupSettings(ctx, &ModelPricingLookupSettings{
		Enabled:             true,
		EnablePublicCatalog: false,
		AIMode:              ModelPricingLookupAIModeCustomAPI,
		CustomBaseURL:       outOfRangeServer.URL + "/v1",
		CustomAPIKey:        "test-key",
		CustomModel:         "search-model",
		TimeoutSeconds:      15,
	})
	require.NoError(t, err)
	badRes, err := lookupSvc.LookupBatch(ctx, ModelPricingLookupRequest{Models: []string{"fake-hallucinated-model"}, Currency: PricingCurrencyUSD})
	require.NoError(t, err)
	require.Len(t, badRes, 1)
	require.False(t, badRes[0].Found)
	require.Contains(t, badRes[0].Error, "out-of-range")
}

func TestModelPricingLookupInternalAccountMode(t *testing.T) {
	ctx := context.Background()
	anthropicServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "sk-ant-internal", r.Header.Get("x-api-key"))
		_ = json.NewEncoder(w).Encode(map[string]any{
			"content": []map[string]any{
				{
					"type": "text",
					"text": `{"found":true,"currency":"USD","input_per_mtok":6.0,"output_per_mtok":30.0,"source_url":"https://docs.anthropic.com/pricing","confidence":"high"}`,
				},
			},
		})
	}))
	defer anthropicServer.Close()

	acc := &Account{
		ID:          42,
		Name:        "internal-claude",
		Platform:    PlatformAnthropic,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Credentials: map[string]any{
			"api_key":  "sk-ant-internal",
			"base_url": anthropicServer.URL,
		},
	}
	accountRepo := &claudePaidFallbackTestAccountRepo{accounts: []*Account{acc}}
	settingRepo := &claudePaidFallbackSettingRepo{values: map[string]string{}}
	settings := NewSettingService(settingRepo, &config.Config{})
	_, err := settings.UpdateModelPricingLookupSettings(ctx, &ModelPricingLookupSettings{
		Enabled:             true,
		EnablePublicCatalog: false,
		AIMode:              ModelPricingLookupAIModeInternal,
		InternalAccountID:   42,
		InternalModel:       "claude-sonnet-4-5",
		UseWebSearch:        false,
		TimeoutSeconds:      15,
	})
	require.NoError(t, err)

	lookupSvc := NewModelPricingLookupService(&config.Config{}, settings, nil, nil, accountRepo, nil, nil, nil, nil)
	lookupSvc.httpClient = anthropicServer.Client()

	opts, err := lookupSvc.ListInternalAccountOptions(ctx)
	require.NoError(t, err)
	require.Len(t, opts, 1)
	require.EqualValues(t, 42, opts[0].ID)

	results, err := lookupSvc.LookupBatch(ctx, ModelPricingLookupRequest{Models: []string{"unreleased-model-z"}, Currency: PricingCurrencyUSD})
	require.NoError(t, err)
	require.Len(t, results, 1)
	require.True(t, results[0].Found)
	require.Equal(t, "ai_internal", results[0].Source)
	require.InDelta(t, 6e-6, *results[0].InputPrice, 1e-12)
	require.InDelta(t, 30e-6, *results[0].OutputPrice, 1e-12)
}
