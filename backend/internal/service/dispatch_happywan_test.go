//go:build unit

package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDispatchHappyWanRegistryCapabilityRoutingAndLimits(t *testing.T) {
	resetCCVideoCatalogForTest(t)
	old := currentRegistry()
	t.Cleanup(func() { installRegistry(old) })

	// 1. Seed registry stays unchanged at capability 2 and Seedance 2.5 stays at 30 reference images.
	seed := seedRegistry()
	require.Equal(t, 2, requiredRegistryCapability(seed))
	require.Equal(t, 30, old.models[CCVideoModel].MaxReferenceImages)

	// 2. Register happywan-1.0 (50 images, 0 videos, hybrid ramp) and happywan-1.0-prime (50 images, 10 videos, base+step).
	stdModel := ccModelSpec{
		ID:                 "happywan-1.0",
		Family:             "happywan",
		ProtocolAdapter:    "cc_happywan_v1",
		Origin:             CCVideoOrigin,
		Status:             "canary",
		PricingMode:        "per_second",
		Label:              "HappyWan",
		MinSeconds:         4,
		MaxSeconds:         45,
		DefaultSeconds:     5,
		Resolutions:        []string{"480p", "720p", "1080p"},
		Ratios:             append([]string(nil), ccRatios...),
		SupportsFrames:     true,
		SupportsMedia:      true,
		FrameRefExclusive:  true,
		MaxReferenceImages: 50,
		MaxReferenceAudios: 10,
		MaxReferenceVideos: 0,
		MaxPromptChars:     CCMaxPromptChars,
	}
	stdSKUs := []ccSKU{
		{ID: "happywan-480", LogicalModel: "happywan-1.0", Resolution: "480p", Material: "nv", UpstreamUnit: "second", UpstreamCost: 0.13, MinSeconds: 4, MaxSeconds: 45, BillingGranularity: "per_second", BaselineCostMin: 0.07, BaselineCostMax: 0.26, Status: "canary"},
		{ID: "cc-happywan-t-480", LogicalModel: "happywan-1.0", Resolution: "480p", Material: "nv", UpstreamUnit: "request", UpstreamCost: 2.70, MinSeconds: 4, MaxSeconds: 45, BillingGranularity: "per_request", BaselineCostMin: 1.35, BaselineCostMax: 5.40, Status: "canary"},
		{ID: "happywan-720", LogicalModel: "happywan-1.0", Resolution: "720p", Material: "nv", UpstreamUnit: "second", UpstreamCost: 0.20, MinSeconds: 4, MaxSeconds: 45, BillingGranularity: "per_second", BaselineCostMin: 0.10, BaselineCostMax: 0.40, Status: "canary"},
		{ID: "cc-happywan-t-720", LogicalModel: "happywan-1.0", Resolution: "720p", Material: "nv", UpstreamUnit: "request", UpstreamCost: 4.20, MinSeconds: 4, MaxSeconds: 45, BillingGranularity: "per_request", BaselineCostMin: 2.10, BaselineCostMax: 8.40, Status: "canary"},
		{ID: "happywan-1080", LogicalModel: "happywan-1.0", Resolution: "1080p", Material: "nv", UpstreamUnit: "second", UpstreamCost: 0.43, MinSeconds: 4, MaxSeconds: 45, BillingGranularity: "per_second", BaselineCostMin: 0.22, BaselineCostMax: 0.86, Status: "canary"},
		{ID: "cc-happywan-t-1080", LogicalModel: "happywan-1.0", Resolution: "1080p", Material: "nv", UpstreamUnit: "request", UpstreamCost: 7.80, MinSeconds: 4, MaxSeconds: 45, BillingGranularity: "per_request", BaselineCostMin: 3.90, BaselineCostMax: 15.60, Status: "canary"},
	}

	r1, err := candidateRegistry(old, dispatchProposal{Action: "upsert_model", Required: 5, Video: &dispatchVideo{Model: stdModel, SKUs: stdSKUs}})
	require.NoError(t, err)
	require.Equal(t, 5, r1.payload.RequiredCapability)
	require.False(t, gateFor([]dispatchProcess{{ID: "gw", Capability: 4}}, r1.payload.RequiredCapability).OK)
	require.True(t, gateFor([]dispatchProcess{{ID: "gw", Capability: 5}}, r1.payload.RequiredCapability).OK)

	primeModel := stdModel
	primeModel.ID = "happywan-1.0-prime"
	primeModel.Label = "HappyWan Prime"
	primeModel.PricingMode = "base_plus_second"
	primeModel.MaxReferenceVideos = 10
	primeSKUs := []ccSKU{
		{ID: "happywan-prime-480", LogicalModel: "happywan-1.0-prime", Resolution: "480p", Material: "nv", UpstreamUnit: "second", UpstreamCost: 0.16, MinSeconds: 4, MaxSeconds: 45, BillingGranularity: "per_second", BaselineCostMin: 0.08, BaselineCostMax: 0.32, Status: "canary"},
		{ID: "cc-happywan-prime-t-480", LogicalModel: "happywan-1.0-prime", Resolution: "480p", Material: "all", UpstreamUnit: "request", UpstreamCost: 2.80, MinSeconds: 4, MaxSeconds: 45, BillingGranularity: "per_request", BaselineCostMin: 1.40, BaselineCostMax: 5.60, Status: "canary"},
		{ID: "happywan-prime-720", LogicalModel: "happywan-1.0-prime", Resolution: "720p", Material: "nv", UpstreamUnit: "second", UpstreamCost: 0.29, MinSeconds: 4, MaxSeconds: 45, BillingGranularity: "per_second", BaselineCostMin: 0.15, BaselineCostMax: 0.58, Status: "canary"},
		{ID: "cc-happywan-prime-t-720", LogicalModel: "happywan-1.0-prime", Resolution: "720p", Material: "all", UpstreamUnit: "request", UpstreamCost: 3.40, MinSeconds: 4, MaxSeconds: 45, BillingGranularity: "per_request", BaselineCostMin: 1.70, BaselineCostMax: 6.80, Status: "canary"},
		{ID: "happywan-prime-1080", LogicalModel: "happywan-1.0-prime", Resolution: "1080p", Material: "nv", UpstreamUnit: "second", UpstreamCost: 0.54, MinSeconds: 4, MaxSeconds: 45, BillingGranularity: "per_second", BaselineCostMin: 0.27, BaselineCostMax: 1.08, Status: "canary"},
		{ID: "cc-happywan-prime-t-1080", LogicalModel: "happywan-1.0-prime", Resolution: "1080p", Material: "all", UpstreamUnit: "request", UpstreamCost: 4.00, MinSeconds: 4, MaxSeconds: 45, BillingGranularity: "per_request", BaselineCostMin: 2.00, BaselineCostMax: 8.00, Status: "canary"},
	}

	r2, err := candidateRegistry(r1, dispatchProposal{Action: "upsert_model", Required: 5, Video: &dispatchVideo{Model: primeModel, SKUs: primeSKUs}})
	require.NoError(t, err)
	installRegistry(r2)
	applyCCVideoCatalogSnapshot(freshCCFixture(r2))

	// 3. Vendor classification & unknown-video namespace checks.
	require.Equal(t, "qwen", inferCatalogVendor("happywan-1.0", PlatformOpenAI))
	require.Equal(t, "qwen", inferCatalogVendor("happywan-1.0-prime", PlatformOpenAI))
	require.True(t, isSeedanceCatalogName("happywan-720"))
	require.True(t, isSeedanceCatalogName("cc-happywan-prime-t-1080"))
	require.True(t, discoveredInScope("happywan-720", "happywan-1.0", []string{"720p"}))
	require.True(t, discoveredInScope("cc-happywan-t-720", "happywan-1.0", []string{"720p"}))
	require.True(t, discoveredInScope("happywan-prime-1080", "happywan-1.0-prime", []string{"1080p"}))
	require.True(t, discoveredInScope("cc-happywan-prime-t-1080", "happywan-1.0-prime", []string{"1080p"}))
	require.False(t, discoveredInScope("cc-happywan-t-480-720", "happywan-1.0", []string{"720p"}))
	require.True(t, isToleratedUnknownVideoModel("happywan-2.0"))

	// 4. Reference limits: happywan accepts up to 50 images, rejects 51; seedance-2.5 still capped at 30.
	mkImages := func(n int) CCMediaList {
		list := make(CCMediaList, n)
		for i := range list {
			list[i] = CCVideoMedia{Type: "reference_image", URL: "https://cdn.example.org/img.png"}
		}
		return list
	}
	require.NoError(t, mkImages(50).ValidateForModel("happywan-1.0"))
	require.Error(t, mkImages(51).ValidateForModel("happywan-1.0"))
	require.NoError(t, mkImages(30).ValidateForModel(CCVideoModel))
	require.Error(t, mkImages(31).ValidateForModel(CCVideoModel))

	// JSON unmarshal accepts 50 images + 10 audios + 10 videos = 70 references.
	var payloadMedia []CCVideoMedia
	payloadMedia = append(payloadMedia, mkImages(50)...)
	for i := 0; i < 10; i++ {
		payloadMedia = append(payloadMedia, CCVideoMedia{Type: "reference_voice", URL: "https://cdn.example.org/a.mp3"})
		payloadMedia = append(payloadMedia, CCVideoMedia{Type: "reference_video", URL: "https://cdn.example.org/v.mp4"})
	}
	raw, err := json.Marshal(payloadMedia)
	require.NoError(t, err)
	var decoded CCMediaList
	require.NoError(t, json.Unmarshal(raw, &decoded))
	require.Len(t, decoded, 70)
	require.NoError(t, decoded.ValidateForModel("happywan-1.0-prime"))

	// 5. Least-cost runtime routing on happywan-1.0-prime:
	//    4s without reference video routes to cheap per-second official relay (¥0.54*4 = ¥2.16);
	//    10s or with reference video routes to per-request SKU (¥4.00).
	floatPtr := func(v float64) *float64 { return &v }
	g := &Group{
		ID: 50, Platform: PlatformOpenAI, Status: StatusActive, SubscriptionType: SubscriptionTypeStandard,
		AllowImageGeneration: true,
		ModelAllowlist:       GroupModelAllowlist{Enabled: true, Models: []string{"happywan-1.0-prime"}},
		ModelPricing: []ChannelModelPricing{{
			Platform: PlatformOpenAI, Models: []string{"happywan-1.0-prime"}, BillingMode: BillingModeVideo, Currency: PricingCurrencyCNY,
			Intervals: []PricingInterval{
				{TierLabel: "480p:base", PerRequestPrice: floatPtr(5.10)},
				{TierLabel: "480p:step", PerRequestPrice: floatPtr(0.05)},
				{TierLabel: "720p:base", PerRequestPrice: floatPtr(6.20)},
				{TierLabel: "720p:step", PerRequestPrice: floatPtr(0.06)},
				{TierLabel: "1080p:base", PerRequestPrice: floatPtr(7.20)},
				{TierLabel: "1080p:step", PerRequestPrice: floatPtr(0.07)},
			},
		}},
	}
	acct := VideoStudioCatalogueAccount{
		HasAPIKey: true,
		Account: Account{
			ID: 262, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
			Credentials: map[string]any{"base_url": CCVideoOrigin},
			Extra:       map[string]any{"openai_cc_video_supported": true},
		},
	}
	tbl := r2.priceTable(g, "happywan-1.0-prime", 0.85, []VideoStudioCatalogueAccount{acct}, r2.available("happywan-1.0-prime", true))
	planShortNV, ok := tbl.resolve("1920x1080", 4, false)
	require.True(t, ok)
	require.Equal(t, "happywan-prime-1080", planShortNV.UpstreamModel)

	planLongNV, ok := tbl.resolve("1920x1080", 10, false)
	require.True(t, ok)
	require.Equal(t, "cc-happywan-prime-t-1080", planLongNV.UpstreamModel)

	planShortRefVid, ok := tbl.resolve("1920x1080", 4, true)
	require.True(t, ok)
	require.Equal(t, "cc-happywan-prime-t-1080", planShortRefVid.UpstreamModel)

	// Encode upstream body and confirm standard /v1/videos payload shape (no Kling-style frame rewrite).
	reqBody, err := (CCVideoRequest{
		Model:   "happywan-1.0-prime",
		Prompt:  "cinematic shot",
		Seconds: 4,
		Media:   CCMediaList{{Type: "first_frame", URL: "https://cdn.example.org/f.png"}},
	}).body(t.Context(), DurableVideoJob{CCPlan: planShortNV}, nil, "")
	require.NoError(t, err)
	require.Contains(t, string(reqBody), `"model":"happywan-prime-1080"`)
	require.Contains(t, string(reqBody), `"type":"first_frame"`)
	require.True(t, strings.Contains(string(reqBody), `"prompt_extend":false`))
}
