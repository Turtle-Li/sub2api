//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestVideoStudioUnifiedGroup_PredicatesAndAdmission(t *testing.T) {
	unified := &Group{
		ID:                   50,
		Name:                 "生视频",
		Platform:             PlatformOpenAI,
		Status:               StatusActive,
		SubscriptionType:     SubscriptionTypeStandard,
		AllowImageGeneration: true,
		ModelAllowlist: GroupModelAllowlist{
			Enabled: true,
			Models:  []string{MuseVideoModel, GoodPutH3Model, GoodPutWanVideoModel, KlingVideoModel},
		},
		VideoModelPrices: map[string]map[string]float64{
			MuseVideoModel:       {VideoBillingResolution720P: 0.1},
			GoodPutWanVideoModel: {VideoBillingResolution480P: 0.33, VideoBillingResolution720P: 0.67, VideoBillingResolution1080P: 1.33},
		},
	}

	require.True(t, IsUnifiedVideoGroup(unified))
	require.False(t, unified.IsMuseMediaOnly())
	require.False(t, IsGoodPutWanVideoGroup(unified))
	require.False(t, IsKlingVideoGroup(unified))

	// A group mixing a chat model must never be classified as a unified video group.
	mixed := *unified
	mixed.ModelAllowlist = GroupModelAllowlist{
		Enabled: true,
		Models:  []string{MuseVideoModel, GoodPutH3Model, "gpt-5.4"},
	}
	require.False(t, IsUnifiedVideoGroup(&mixed))

	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			VideoStudioEnabled: true, CCVideoEnabled: true,
			VideoStudioUnifiedGroupID:  50,
			GoodPutVideoWanEnabled:     true,
			WorkBuddyVideoKlingEnabled: true,
			WorkBuddyVideoPreferH3:     true,
			WorkBuddyVideoBaseURL:      "http://100.108.15.49:17863",
		},
	}
	require.True(t, eligibleStudioAgentChannel(cfg, "video", unified))
	require.False(t, eligibleStudioAgentChannel(cfg, "video", &mixed))

	gw := &OpenAIGatewayService{cfg: cfg}
	require.True(t, gw.StudioModelGroup(unified, MuseVideoModel))
	require.True(t, gw.StudioModelGroup(unified, GoodPutH3Model))
	require.True(t, gw.StudioModelGroup(unified, GoodPutWanVideoModel))
	require.True(t, gw.StudioModelGroup(unified, KlingVideoModel))
	require.False(t, gw.StudioModelGroup(unified, GoodPutH3FastModel))

	require.True(t, gw.CanSubmitGoodPutVideo(unified))
	require.True(t, gw.CanSubmitKlingVideo(unified))
	require.True(t, gw.PreferWorkBuddyVideoH3(unified))
	require.True(t, belongsToWorkBuddyVideoGroup(unified, GoodPutH3Model))
	require.True(t, belongsToWorkBuddyVideoGroup(unified, KlingVideoModel))
	require.True(t, goodPutWanHasConfiguredPriceForModel(unified, GoodPutWanVideoModel, VideoBillingResolution720P))
	require.True(t, goodPutWanHasConfiguredPriceForModel(unified, GoodPutWanVideoModel, VideoBillingResolution480P))
	require.True(t, goodPutWanHasConfiguredPriceForModel(unified, GoodPutWanVideoModel, VideoBillingResolution1080P))

	adminCfg := MediaStudioVideoAdminConfig(cfg)
	require.True(t, adminCfg.Enabled)
	require.Len(t, adminCfg.Models, 16)
	for _, m := range adminCfg.Models {
		require.Equal(t, int64(50), m.GroupID, "model %s should point to unified group", m.ID)
		require.True(t, m.DispatchEnabled, "model %s should be dispatch-enabled", m.ID)
	}

	// Retiring WorkBuddy Kling blocks new submissions while keeping historical reads authorized.
	cfg.Gateway.WorkBuddyVideoKlingEnabled = false
	require.False(t, gw.CanSubmitKlingVideo(unified))
	require.False(t, gw.StudioModelGroup(unified, KlingVideoModel))
	require.True(t, gw.StudioModelGroupForRead(unified, KlingVideoModel))
}

func TestAggregatedImageWallet_AllowsRegularAPIKeyAcrossPlatformsAndPrices(t *testing.T) {
	priceGeminiPro := 0.413952
	priceMuse := 0.10
	groupID := int64(45)
	group := &Group{
		ID:                           groupID,
		Name:                         "生图",
		Platform:                     PlatformOpenAI,
		Status:                       StatusActive,
		SubscriptionType:             SubscriptionTypeStandard,
		RateMultiplier:               1.0,
		ImageRateIndependent:         true,
		ImageRateMultiplier:          1.0,
		BatchImageDiscountMultiplier: 1.0,
		AllowImageGeneration:         true,
		AllowBatchImageGeneration:    true,
		ModelAllowlist: GroupModelAllowlist{
			Enabled: true,
			Models:  []string{"gemini-3-pro-image", "muse-image"},
		},
		ModelPricing: []ChannelModelPricing{
			{
				Models:      []string{"gemini-3-pro-image"},
				Platform:    PlatformOpenAI,
				Currency:    PricingCurrencyCNY,
				BillingMode: BillingModeImage,
				Intervals: []PricingInterval{
					{TierLabel: "1K", PerRequestPrice: &priceGeminiPro},
				},
			},
			{
				Models:      []string{"muse-image"},
				Platform:    PlatformOpenAI,
				Currency:    PricingCurrencyCNY,
				BillingMode: BillingModeImage,
				Intervals: []PricingInterval{
					{TierLabel: "1K", PerRequestPrice: &priceMuse},
				},
			},
		},
	}

	groupRepo := &aggregatedWalletGroupRepoStub{group: group}
	svc := &BatchImagePublicService{
		GroupRepo: groupRepo,
		Config:    &config.Config{BatchImage: config.BatchImageConfig{Enabled: true}},
	}
	owner := BatchImageOwner{
		UserID:           9,
		APIKeyID:         196,
		GroupID:          &groupID,
		AggregatedWallet: true,
		StudioAccountIDs: []int64{3, 227},
	}

	require.NoError(t, svc.ensureBatchImageOwnerGroup(context.Background(), owner, "gemini-3-pro-image"))
	require.NoError(t, svc.ensureBatchImageOwnerGroup(context.Background(), owner, "muse-image"))
	require.ErrorIs(t, svc.ensureBatchImageOwnerGroup(context.Background(), owner, "gpt-5.4"), ErrBatchImageInvalidModel)

	geminiSnap, err := svc.resolvePricingSnapshot(context.Background(), owner, BatchImageSubmitRequest{
		Model:     "gemini-3-pro-image",
		ImageSize: "1K",
		Items:     []BatchImageSubmitItem{{CustomID: "1", Prompt: "a cat"}},
	}, BatchImageProviderVertex, &Account{ID: 3, Platform: PlatformGemini})
	require.NoError(t, err)
	require.InDelta(t, 0.413952, geminiSnap.BillableUnitPrice, 1e-9)
	require.InDelta(t, 1.0, geminiSnap.BatchDiscountMultiplier, 1e-9)

	museSnap, err := svc.resolvePricingSnapshot(context.Background(), owner, BatchImageSubmitRequest{
		Model:     "muse-image",
		ImageSize: "1K",
		Items:     []BatchImageSubmitItem{{CustomID: "1", Prompt: "a cat"}},
	}, BatchImageProviderMuse, &Account{ID: 227, Platform: PlatformOpenAI})
	require.NoError(t, err)
	require.InDelta(t, 0.10, museSnap.BillableUnitPrice, 1e-9)

	// Disabling batch image generation on the group blocks regular API keys even when AggregatedWallet is set.
	group.AllowBatchImageGeneration = false
	require.ErrorIs(t, svc.ensureBatchImageOwnerGroup(context.Background(), owner, "gemini-3-pro-image"), ErrBatchImageGroupDisabled)
}

type aggregatedWalletGroupRepoStub struct {
	group *Group
}

func (s *aggregatedWalletGroupRepoStub) GetByIDLite(_ context.Context, id int64) (*Group, error) {
	if s.group != nil && s.group.ID == id {
		return s.group, nil
	}
	return nil, ErrGroupNotFound
}
