package service

import (
	"encoding/json"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestVideoStudioDurationCapabilities(t *testing.T) {
	for _, tc := range []struct {
		id            string
		mode          VideoStudioDurationMode
		min, max, def int
	}{{MuseVideoModel, VideoStudioDurationSelectable, 4, 30, 6}, {GoodPutH3Model, VideoStudioDurationSelectable, 4, 15, 5}, {GoodPutH3FastModel, VideoStudioDurationSelectable, 5, 14, 5}} {
		t.Run(tc.id, func(t *testing.T) {
			m := studioModel(tc.id)
			if m.DurationMode != tc.mode || m.MinSeconds != tc.min || m.MaxSeconds != tc.max || m.DefaultSeconds != tc.def {
				t.Fatalf("incorrect duration capabilities: %+v", m)
			}
			if tc.id == MuseVideoModel {
				require.Equal(t, []string{"16:9", "9:16", "1:1", "4:3", "3:4", "21:9"}, m.Sizes)
				require.NotNil(t, m.MuseOptions)
				require.Equal(t, []string{"edit", "extend"}, m.MuseOptions.VideoModes)
			}
		})
	}
}

func TestVideoStudioMusePricingModesPerRequestAndPerSecond(t *testing.T) {
	newGateway := func(g *Group) (*OpenAIGatewayService, *APIKey) {
		bs := NewBillingService(&config.Config{}, nil)
		bs.currencyPolicy.Store(PricingCurrencySettings{SettlementCurrency: "CNY", USDToCNYRate: 6.75})
		resolver := NewModelPricingResolver(nil, bs)
		svc := &OpenAIGatewayService{billingService: bs, resolver: resolver}
		gid := g.ID
		return svc, &APIKey{ID: VideoStudioWalletSlot, UserID: 7, GroupID: &gid, Group: g}
	}

	t.Run("per_request charges flat CNY amount across 4 to 30 seconds", func(t *testing.T) {
		g := &Group{
			ID: 27, Platform: PlatformOpenAI, SubscriptionType: SubscriptionTypeStandard,
			RateMultiplier: 1, Hydrated: true,
			ModelPricing: []ChannelModelPricing{{
				Platform: PlatformOpenAI, Models: []string{MuseVideoModel},
				BillingMode: BillingModePerRequest, Currency: PricingCurrencyCNY,
				PerRequestPrice: new(0.80),
			}},
		}
		svc, key := newGateway(g)
		require.True(t, svc.HasMuseVideoPrice(t.Context(), key))
		m := studioModel(MuseVideoModel)
		require.True(t, svc.priceVideoStudioModel(t.Context(), key, &m, 1))
		require.Equal(t, MuseVideoBillingPerRequest, m.BillingStrategy)
		require.Equal(t, "CNY", m.Currency)
		require.InDelta(t, 0.80, m.Quotes[4], 1e-8)
		require.InDelta(t, 0.80, m.Quotes[6], 1e-8)
		require.InDelta(t, 0.80, m.Quotes[30], 1e-8)
		quoteCtx := WithVideoStudioQuote(t.Context(), m.Quotes[30], m.Currency)
		require.True(t, svc.StudioMuseQuoteMatches(quoteCtx, key, 30))
	})

	t.Run("per_second scales linearly up to 30 seconds without 15s cap", func(t *testing.T) {
		g := &Group{
			ID: 28, Platform: PlatformOpenAI, SubscriptionType: SubscriptionTypeStandard,
			RateMultiplier: 1, Hydrated: true,
			ModelPricing: []ChannelModelPricing{{
				Platform: PlatformOpenAI, Models: []string{MuseVideoModel},
				BillingMode: BillingModeVideo, Currency: PricingCurrencyUSD,
				PerRequestPrice: new(0.10),
			}},
		}
		svc, key := newGateway(g)
		require.True(t, svc.HasMuseVideoPrice(t.Context(), key))
		m := studioModel(MuseVideoModel)
		require.True(t, svc.priceVideoStudioModel(t.Context(), key, &m, 1))
		require.Equal(t, MuseVideoBillingPerSecond, m.BillingStrategy)
		require.Equal(t, "CNY", m.Currency)
		require.InDelta(t, 0.40, m.Quotes[4], 1e-8)
		require.InDelta(t, 0.60, m.Quotes[6], 1e-8)
		require.InDelta(t, 3.00, m.Quotes[30], 1e-8)
		quoteCtx := WithVideoStudioQuote(t.Context(), m.Quotes[30], m.Currency)
		require.True(t, svc.StudioMuseQuoteMatches(quoteCtx, key, 30))
	})
}
func TestVideoStudioQuoteBindsBothPriceAndWalletCurrency(t *testing.T) {
	ctx := WithVideoStudioQuote(t.Context(), 0.75, "CNY")
	if !acceptsStudioQuote(ctx, 0.75, "CNY") || acceptsStudioQuote(ctx, 0.75, "USD") || acceptsStudioQuote(ctx, 0.76, "CNY") {
		t.Fatal("changed wallet amount or denomination must require a new quote")
	}
	if !acceptsStudioQuote(t.Context(), 0.75, "USD") {
		t.Fatal("existing non-studio API requests have no studio quote")
	}
}

func TestVideoStudioBooleanCapabilitiesJSON(t *testing.T) {
	for _, id := range videoStudioCatalogueModels {
		t.Run(id, func(t *testing.T) {
			body, err := json.Marshal(studioModel(id))
			require.NoError(t, err)
			var item map[string]any
			require.NoError(t, json.Unmarshal(body, &item))
			wantAudio := id == GoodPutWanVideoModel || id == GoodPutWanVideoPrimeModel
			wantWan := IsGoodPutWanVideoModel(id)
			require.Equal(t, wantAudio, item["supports_audio"], "supports_audio")
			require.Equal(t, wantWan, item["supports_watermark"], "supports_watermark")
			require.Equal(t, wantWan, item["supports_prompt_extend"], "supports_prompt_extend")
		})
	}
}
