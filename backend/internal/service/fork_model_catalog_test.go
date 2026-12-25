package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func catalogFloatPtr(v float64) *float64 { return &v }
func catalogIntPtr(v int) *int           { return &v }

func TestBuildPublicChatModels_ExcludesExclusiveCompositeBundlesAndMedia(t *testing.T) {
	sitePolicy := PricingCurrencySettings{SettlementCurrency: PricingCurrencyCNY, USDToCNYRate: 7.2}

	groups := []PlazaGroup{
		{
			ID:               1,
			Name:             "OpenAI Standard",
			Platform:         PlatformOpenAI,
			SubscriptionType: SubscriptionTypeStandard,
			RateMultiplier:   1.0,
			DisplayCurrency:  PricingCurrencyCNY,
			DisplayUSDRate:   1.0,
			Models: []PlazaModel{
				{
					Name:     "gpt-5.4",
					Platform: PlatformOpenAI,
					Pricing: &ChannelModelPricing{
						BillingMode: BillingModeToken,
						InputPrice:  catalogFloatPtr(2.5e-6),
						OutputPrice: catalogFloatPtr(10e-6),
					},
					OfficialPricing: &PlazaOfficialPricing{
						InputPrice:  catalogFloatPtr(2.5e-6),
						OutputPrice: catalogFloatPtr(10e-6),
					},
				},
				{
					Name:     "gpt-image-2.6-flare",
					Platform: PlatformOpenAI,
					GPTImage: true,
					Pricing: &ChannelModelPricing{
						BillingMode:     BillingModeImage,
						PerRequestPrice: catalogFloatPtr(0.08),
					},
				},
			},
		},
		{
			ID:               2,
			Name:             "OpenAI Discount",
			Platform:         PlatformOpenAI,
			SubscriptionType: SubscriptionTypeStandard,
			RateMultiplier:   0.6,
			DisplayCurrency:  PricingCurrencyCNY,
			DisplayUSDRate:   1.0,
			Models: []PlazaModel{
				{
					Name:     "gpt-5.4",
					Platform: PlatformOpenAI,
					Pricing: &ChannelModelPricing{
						BillingMode: BillingModeToken,
						InputPrice:  catalogFloatPtr(2.5e-6),
						OutputPrice: catalogFloatPtr(10e-6),
					},
				},
			},
		},
		{
			ID:               3,
			Name:             "Exclusive VIP Group",
			Platform:         PlatformAnthropic,
			IsExclusive:      true,
			SubscriptionType: SubscriptionTypeStandard,
			RateMultiplier:   0.5,
			Models: []PlazaModel{
				{Name: "claude-secret-vip", Platform: PlatformAnthropic},
			},
		},
		{
			ID:               4,
			Name:             "Composite Aggregator",
			Platform:         PlatformComposite,
			SubscriptionType: SubscriptionTypeStandard,
			RateMultiplier:   1.0,
			Models: []PlazaModel{
				{Name: "claude-from-composite", Platform: PlatformAnthropic},
			},
		},
		{
			ID:               5,
			Name:             "Virtual Bundle Group",
			Platform:         PlatformAnthropic,
			SourceGroup:      &Group{ID: 5, IsBundle: true},
			SubscriptionType: SubscriptionTypeStandard,
			RateMultiplier:   1.0,
			Models: []PlazaModel{
				{Name: "claude-from-bundle", Platform: PlatformAnthropic},
			},
		},
		{
			ID:               6,
			Name:             "Graph Bundle Group",
			Platform:         PlatformOpenAI,
			SubscriptionType: SubscriptionTypeStandard,
			RateMultiplier:   1.0,
			Models: []PlazaModel{
				{Name: "gpt-from-graph-bundle", Platform: PlatformOpenAI},
			},
		},
		{
			ID:               7,
			Name:             "Antigravity Claude Pool",
			Platform:         PlatformAntigravity,
			SubscriptionType: SubscriptionTypeStandard,
			RateMultiplier:   0.8,
			DisplayCurrency:  PricingCurrencyCNY,
			DisplayUSDRate:   7.2,
			Models: []PlazaModel{
				{
					Name:     "claude-opus-4-6",
					Platform: PlatformAntigravity,
					Pricing: &ChannelModelPricing{
						BillingMode: BillingModeToken,
						InputPrice:  catalogFloatPtr(5e-6),
						OutputPrice: catalogFloatPtr(25e-6),
					},
				},
			},
		},
		{
			ID:               8,
			Name:             "Muse Media",
			Platform:         PlatformOpenAI,
			CatalogProvider:  "muse",
			SubscriptionType: SubscriptionTypeStandard,
			RateMultiplier:   1.0,
			Models: []PlazaModel{
				{Name: MuseImageModel, Platform: PlatformOpenAI, UnitPricing: &PlazaUnitPricing{Unit: "image"}},
			},
		},
	}

	bundleIDs := map[int64]bool{6: true}

	models := buildPublicChatModels(groups, bundleIDs, sitePolicy)
	require.Len(t, models, 2)

	// Sorted by vendor rank: openai before anthropic.
	require.Equal(t, "gpt-5.4", models[0].ID)
	require.Equal(t, "openai", models[0].Vendor)
	require.Len(t, models[0].Channels, 2)
	// Cheaper channel (0.6x) sorted first.
	require.Equal(t, int64(2), models[0].Channels[0].GroupID)
	require.InDelta(t, 0.6, models[0].MinRateMultiplier, 1e-9)
	require.NotNil(t, models[0].BestInputPerMillion)
	require.InDelta(t, 1.5, *models[0].BestInputPerMillion, 1e-6)
	require.NotNil(t, models[0].BestOutputPerMillion)
	require.InDelta(t, 6.0, *models[0].BestOutputPerMillion, 1e-6)

	// Antigravity internal platform must normalize to consumer-facing "anthropic".
	require.Equal(t, "claude-opus-4-6", models[1].ID)
	require.Equal(t, "Claude Opus 4.6", models[1].Label)
	require.Equal(t, "anthropic", models[1].Vendor)
	require.Len(t, models[1].Channels, 1)
}

func TestEffectiveVideoTiers_AppliesPublicEffectiveRate(t *testing.T) {
	policy := PricingCurrencySettings{SettlementCurrency: PricingCurrencyCNY, USDToCNYRate: 7.2}
	g := &Group{ID: 10, RateMultiplier: 1.5}

	t.Run("per_second CC model", func(t *testing.T) {
		cm := &cachedMediaPlazaModel{
			videoIsCC: true,
			model: MediaPlazaModel{
				Pricing: MediaPlazaPricing{
					Mode:     MediaPlazaPricingModePerSecond,
					Currency: PricingCurrencyCNY,
					Tiers: []MediaPlazaPricingTier{
						{Label: "480p", PricePerSecond: catalogFloatPtr(0.4)},
						{Label: "1080p", PricePerSecond: catalogFloatPtr(1.2)},
					},
				},
			},
		}
		tiers := effectiveVideoTiers(g, cm, 1.5, policy)
		require.Len(t, tiers, 2)
		require.Equal(t, "480p", tiers[0].Label)
		require.NotNil(t, tiers[0].PricePerSecond)
		require.InDelta(t, 0.6, *tiers[0].PricePerSecond, 1e-6)
		require.Equal(t, "1080p", tiers[1].Label)
		require.NotNil(t, tiers[1].PricePerSecond)
		require.InDelta(t, 1.8, *tiers[1].PricePerSecond, 1e-6)
	})

	t.Run("base_plus_second CC model", func(t *testing.T) {
		cm := &cachedMediaPlazaModel{
			videoIsCC:         true,
			videoBasePlusStep: true,
			model: MediaPlazaModel{
				Pricing: MediaPlazaPricing{
					Mode:     MediaPlazaPricingModeBasePlusSecond,
					Currency: PricingCurrencyCNY,
					Tiers: []MediaPlazaPricingTier{
						{Label: "1080p", BaseSeconds: catalogIntPtr(4), BasePrice: catalogFloatPtr(2.0), StepPrice: catalogFloatPtr(0.5)},
					},
				},
			},
		}
		tiers := effectiveVideoTiers(g, cm, 1.2, policy)
		require.Len(t, tiers, 1)
		require.NotNil(t, tiers[0].BaseSeconds)
		require.Equal(t, 4, *tiers[0].BaseSeconds)
		require.NotNil(t, tiers[0].BasePrice)
		require.InDelta(t, 2.4, *tiers[0].BasePrice, 1e-6)
		require.NotNil(t, tiers[0].StepPrice)
		require.InDelta(t, 0.6, *tiers[0].StepPrice, 1e-6)
	})
}

func TestInferCatalogVendor_NeverLeaksInternalPlatforms(t *testing.T) {
	cases := map[string][2]string{
		"claude-sonnet-4-6":      {"antigravity", "anthropic"},
		"gpt-5.4":                {"composite", "openai"},
		"gemini-3.1-flash-image": {"gemini", "google"},
		"seedance-2.5":           {"openai", "bytedance"},
		"kling-4.5-ref":          {"openai", "kling"},
		"qwen-audio-3.1-tts":     {"openai", "qwen"},
		"suno-v6":                {"kie", "suno"},
		"unknown-model":          {"antigravity", "other"},
		"unknown-composite":      {"composite", "other"},
	}
	for id, pair := range cases {
		got := inferCatalogVendor(id, pair[0])
		require.Equal(t, pair[1], got, "model=%s platform=%s", id, pair[0])
	}
}

func TestBuildPublicBGMModels_StaticCatalogAndSparePoolDiscount(t *testing.T) {
	reg := NewBGMProviderRegistry(catalogStubBGMProvider{
		models: []AudioStudioModel{
			{
				ID:                     "suno-v6",
				Name:                   "Suno V6",
				Provider:               "custom-bgm",
				PricePerRequest:        1.2,
				Currency:               PricingCurrencyCNY,
				SparePoolDiscountRatio: 0.5,
			},
		},
	})
	svc := &ForkModelCatalogService{
		audioStudio: NewAudioStudioService(nil, nil, reg),
	}
	out := svc.buildPublicBGMModels(context.Background(), PricingCurrencySettings{SettlementCurrency: PricingCurrencyCNY, USDToCNYRate: 7.2})
	require.Len(t, out, 1)
	require.Equal(t, "suno-v6", out[0].ID)
	require.Equal(t, "Suno V6", out[0].Label)
	require.Equal(t, "suno", out[0].Vendor)
	require.True(t, out[0].Recommended)
	require.InDelta(t, 1.2, out[0].PricePerTrack, 1e-6)
	require.NotNil(t, out[0].SparePoolPrice)
	require.InDelta(t, 0.6, *out[0].SparePoolPrice, 1e-6)
}

type catalogStubBGMProvider struct {
	models []AudioStudioModel
}

func (s catalogStubBGMProvider) ID() string                                       { return "custom-bgm" }
func (s catalogStubBGMProvider) CatalogModels(context.Context) []AudioStudioModel { return s.models }
func (s catalogStubBGMProvider) Submit(context.Context, BGMGenerationRequest) (string, error) {
	return "", nil
}
func (s catalogStubBGMProvider) Poll(context.Context, string) (BGMTaskStatus, error) {
	return BGMTaskStatus{}, nil
}

func TestBuildPublicChatModels_SplitsByModelCapabilityRegardlessOfGroupMix(t *testing.T) {
	plazaGroups := []PlazaGroup{
		{
			ID:               6,
			Name:             "按量",
			Platform:         PlatformOpenAI,
			SubscriptionType: SubscriptionTypeStandard,
			RateMultiplier:   0.6,
			DisplayCurrency:  PricingCurrencyCNY,
			DisplayUSDRate:   1,
			Models: []PlazaModel{
				{Name: "gpt-6-astra", Platform: PlatformOpenAI, Pricing: &ChannelModelPricing{BillingMode: BillingModeToken, InputPrice: catalogFloatPtr(10e-6), OutputPrice: catalogFloatPtr(50e-6)}},
				{Name: "gpt-6.1-sol", Platform: PlatformOpenAI, Pricing: &ChannelModelPricing{BillingMode: BillingModeToken, InputPrice: catalogFloatPtr(2e-6), OutputPrice: catalogFloatPtr(10e-6)}},
				{Name: "gpt-image-2.6-flare", Platform: PlatformOpenAI, GPTImage: true, Pricing: &ChannelModelPricing{BillingMode: BillingModeImage}},
				{Name: "seedance-2.5", Platform: PlatformOpenAI},
				{Name: "kling-4.5", Platform: PlatformOpenAI},
				{Name: "minimax/h3", Platform: PlatformOpenAI},
				{Name: "wan/wan2.7-t2v", Platform: PlatformOpenAI},
			},
		},
		{
			ID:               7,
			Name:             "按量-GEMINI",
			Platform:         PlatformGemini,
			SubscriptionType: SubscriptionTypeStandard,
			RateMultiplier:   0.5,
			DisplayCurrency:  PricingCurrencyCNY,
			DisplayUSDRate:   1,
			Models: []PlazaModel{
				{Name: "gemini-3.1-pro-preview", Platform: PlatformGemini, Pricing: &ChannelModelPricing{BillingMode: BillingModeToken, InputPrice: catalogFloatPtr(2e-6), OutputPrice: catalogFloatPtr(12e-6)}},
				{Name: "gemini-3.5-flash", Platform: PlatformGemini, Pricing: &ChannelModelPricing{BillingMode: BillingModeToken, InputPrice: catalogFloatPtr(1.5e-6), OutputPrice: catalogFloatPtr(9e-6)}},
				{Name: "gemini-3-pro-image", Platform: PlatformGemini, Pricing: &ChannelModelPricing{BillingMode: BillingModeImage}},
				{Name: "gemini-3.8-flash-tts", Platform: PlatformGemini, Pricing: &ChannelModelPricing{BillingMode: BillingModeToken, InputPrice: catalogFloatPtr(1e-6), OutputPrice: catalogFloatPtr(18e-6)}},
			},
		},
	}

	chatModels := buildPublicChatModels(plazaGroups, map[int64]bool{}, PricingCurrencySettings{SettlementCurrency: PricingCurrencyCNY, USDToCNYRate: 7})
	var ids []string
	for _, m := range chatModels {
		ids = append(ids, m.ID)
	}
	require.ElementsMatch(t, []string{"gpt-6-astra", "gpt-6.1-sol", "gemini-3.1-pro-preview", "gemini-3.5-flash"}, ids)
}

func TestFormatCatalogVideoLabel_DistinguishesWanVariants(t *testing.T) {
	require.Equal(t, "通义万相 2.7 文生视频", formatCatalogVideoLabel("wan/wan2.7-t2v", "通义万相视频", ""))
	require.Equal(t, "通义万相 2.7 图生视频", formatCatalogVideoLabel("wan/wan2.7-i2v", "通义万相视频", ""))
	require.Equal(t, "通义万相 2.7 参考生视频", formatCatalogVideoLabel("wan/wan2.7-r2v", "通义万相视频", ""))
	require.Equal(t, "通义万相 3.0", formatCatalogVideoLabel("wan/wan3.0-video", "通义万相视频", ""))
	require.Equal(t, "通义万相 3.0 Prime", formatCatalogVideoLabel("wan/wan3.0-video-prime", "通义万相视频", ""))
	require.Equal(t, "可灵 4.5", formatCatalogVideoLabel("kling-4.5", "可灵 4.5", ""))
}

func TestApplyDigitalHumanCatalogMetadata(t *testing.T) {
	fast := PublicVideoModel{ID: DigitalHumanModelInfiniteTalkFast}
	applyDigitalHumanCatalogMetadata(&fast, nil)
	require.Equal(t, VideoLaneDigitalHuman, fast.Category)
	require.True(t, fast.SupportsPlateVideo)
	require.True(t, fast.SupportsPortraitImage)
	require.True(t, fast.Recommended)
	require.Equal(t, DigitalHumanLongClipThresholdSeconds, fast.LongClipThresholdSeconds)
	require.InDelta(t, DigitalHumanLongClipSurchargeMultiplier, fast.LongClipSurchargeMultiplier, 1e-9)
	require.NotEmpty(t, fast.BestFor)

	lite := PublicVideoModel{ID: DigitalHumanModelLatentSyncLite}
	applyDigitalHumanCatalogMetadata(&lite, nil)
	require.Equal(t, VideoLaneDigitalHuman, lite.Category)
	require.True(t, lite.SupportsPlateVideo)
	require.False(t, lite.SupportsPortraitImage)

	regular := PublicVideoModel{ID: "seedance-2.5"}
	applyDigitalHumanCatalogMetadata(&regular, nil)
	require.Empty(t, regular.Category)
	require.Zero(t, regular.LongClipThresholdSeconds)
}
