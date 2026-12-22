package service

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"
)

func ccTestAccount() *Account {
	return &Account{ID: 17, GroupIDs: []int64{23}, Concurrency: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Credentials: map[string]any{"base_url": CCVideoOrigin, "api_key": "dummy"}, Extra: map[string]any{"openai_cc_video_supported": true}}
}
func ccTestCard(model string) (*APIKey, []VideoStudioCatalogueAccount) {
	spec, _ := ccModelSpecFor(model)
	tierPrices := map[string]float64{"480p": 0.36, "720p": 0.55, "1080p": 0.85, "4k": 0.63}
	switch model {
	case CCVideoPortraitModel:
		tierPrices = map[string]float64{"480p": 0.42, "720p": 0.65}
	case CCVideoFlashModel:
		tierPrices = map[string]float64{"480p": 0.28, "720p": 0.42}
	case CCVideo20Model:
		tierPrices = map[string]float64{"720p": 0.75}
	case CCVideo20FastModel:
		tierPrices = map[string]float64{"720p": 0.48}
	case CCVideo20MiniModel:
		tierPrices = map[string]float64{"480p": 0.25, "720p": 0.36}
	case CCVideoKling45Model, CCVideoKling45RefModel:
		tierPrices = map[string]float64{"480p": 0.29, "1080p": 0.81}
	}
	card := ChannelModelPricing{Platform: PlatformOpenAI, Models: []string{model}, BillingMode: BillingModeVideo, Currency: PricingCurrencyCNY}
	for _, res := range spec.Resolutions {
		p := tierPrices[res]
		card.Intervals = append(card.Intervals, PricingInterval{TierLabel: res, PerRequestPrice: &p})
	}
	allowModels := []string{model}
	if model == CCVideo20MiniModel {
		// Multi-model CC group keeps single-model seedance-2.0-mini reserved for HiAPI.
		allowModels = []string{CCVideoModel, CCVideo20MiniModel}
	}
	g := &Group{ID: 23, Status: StatusActive, Platform: PlatformOpenAI, SubscriptionType: SubscriptionTypeStandard, AllowImageGeneration: true, RateMultiplier: 1, ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: allowModels}, ModelPricing: []ChannelModelPricing{card}}
	return &APIKey{UserID: 1, ID: 9, GroupID: &g.ID, Group: g}, []VideoStudioCatalogueAccount{{Account: *ccTestAccount(), HasAPIKey: true}}
}
func TestCCVideoAdditionalSKUAdmission(t *testing.T) {
	for _, model := range []string{CCVideoModel, CCVideoPortraitModel} {
		k, accounts := ccTestCard(model)
		a := &accounts[0].Account
		const sku = "cc-sd2.5-t-480"
		a.Credentials["model_mapping"] = map[string]any{sku: sku}
		require.True(t, a.IsModelSupported(model))
		require.True(t, bundleInventoryAccountSupports(a, BundleEndpoint{Scope: "videos"}, model))
		plan, ok := ResolveCCVideoPlan(k.Group, model, "832x480", 30, false, 1, accounts)
		require.True(t, ok)
		require.Equal(t, sku, plan.UpstreamModel)
	}
}

// Keep all durations profitable in the routing-only matrix, including
// reference-only request SKUs. The floor tests use the unmodified cards.
func ccFullDurationCard(model string) (*APIKey, []VideoStudioCatalogueAccount) {
	k, a := ccTestCard(model)
	for _, tier := range k.Group.ModelPricing[0].Intervals {
		*tier.PerRequestPrice = 1.5
	}
	return k, a
}

func TestCCVideoBreakpoints(t *testing.T) {
	for _, tc := range []struct {
		model, size    string
		video          bool
		cut            int // <= cut uses perSec; > cut uses perReq (0 means always perReq; >max means always perSec)
		perSec, perReq string
	}{
		{CCVideoModel, "832x480", false, 24, "cc-sd2.5-480", "cc-sd2.5-t-480"},
		{CCVideoModel, "480x832", true, 30, "cc-sd2.5-480", "cc-sd2.5-480"},
		{CCVideoModel, "1280x720", false, 19, "cc-sd2.5-720", "cc-sd2.5-t-720"},
		{CCVideoModel, "720x720", true, 19, "cc-sd2.5-720", "cc-sd2.5-t-720"},
		{CCVideoModel, "1440x1080", false, 26, "cc-sd2.5-1080", "cc-sd2.5-t-1080"},
		{CCVideoModel, "2520x1080", true, 26, "cc-sd2.5-1080", "cc-sd2.5-t-1080"},
		{CCVideoPortraitModel, "480x480", false, 17, "sd-2.5-d2", "cc-sd2.5-t-480"},
		{CCVideoPortraitModel, "960x720", false, 13, "sd-2.5-d3", "cc-sd2.5-t-720"},
		{CCVideoPortraitModel, "1280x720", true, 0, "", "cc-sd2.5-t-720"},
		{CCVideoFlashModel, "832x480", false, 28, "cc-sd2.5-flash-480", "cc-sd2.5-flash-t-480"},
		{CCVideoFlashModel, "832x480", true, 30, "cc-sd2.5-flash-480", "cc-sd2.5-flash-480"},
		{CCVideoFlashModel, "1280x720", false, 22, "cc-sd2.5-flash-720", "cc-sd2.5-flash-t-720"},
		{CCVideo20Model, "1280x720", false, 0, "", "cc-sd2-720"},
		{CCVideo20Model, "1280x720", true, 0, "", "sd-2-c8"},
		{CCVideo20FastModel, "1280x720", false, 0, "", "cc-sd2-fast-720"},
		{CCVideo20FastModel, "1280x720", true, 0, "", "sd-2-c4"},
		{CCVideo20FastModel, "960x720", true, 0, "", "sd-2-c7"},
		{CCVideo20MiniModel, "832x480", false, 0, "", "cc-sd2-mini-480"},
		{CCVideo20MiniModel, "1280x720", false, 0, "", "cc-sd2-mini-720"},
		{CCVideoKling45Model, "832x480", false, 18, "cc-kling-4.5-480", "cc-kling-4.5-t-480"},
		{CCVideoKling45Model, "1920x1080", false, 10, "cc-kling-4.5-1080", "cc-kling-4.5-t-1080"},
		{CCVideoKling45RefModel, "832x480", false, 0, "", "cc-kling-4.5-t-480"},
		{CCVideoKling45RefModel, "1920x1080", false, 0, "", "cc-kling-4.5-t-1080"},
	} {
		t.Run(tc.model+"_"+tc.size+"_"+fmt.Sprint(tc.video), func(t *testing.T) {
			spec, ok := ccModelSpecFor(tc.model)
			require.True(t, ok)
			k, a := ccFullDurationCard(tc.model)
			checkSecs := []int{spec.MinSeconds - 1, spec.MinSeconds, spec.MaxSeconds, spec.MaxSeconds + 1}
			if tc.cut >= spec.MinSeconds && tc.cut < spec.MaxSeconds {
				checkSecs = append(checkSecs, tc.cut, tc.cut+1)
			}
			for _, seconds := range checkSecs {
				p, ok := ResolveCCVideoPlan(k.Group, tc.model, tc.size, seconds, tc.video, 1.1, a)
				_, err := ParseCCVideoRequest("application/json", []byte(fmt.Sprintf(`{"model":%q,"size":%q,"seconds":%d,"prompt":"waves"}`, tc.model, tc.size, seconds)))
				if seconds < spec.MinSeconds || seconds > spec.MaxSeconds {
					require.False(t, ok)
					require.Error(t, err)
					continue
				}
				require.NoError(t, err)
				require.True(t, ok)
				require.Equal(t, seconds, normalizeVideoBillingDurationForModel(tc.model, seconds))
				require.Equal(t, seconds, p.Seconds)
				require.Equal(t, "CNY", p.Currency)
				// User-facing billing is always strictly per-second regardless of internal SKU unit.
				require.Equal(t, "second", p.BillingUnit)
				require.Equal(t, seconds, p.BillingQuantity)
				require.InDelta(t, p.UnitPrice*float64(seconds)*1.1, p.FinalAmount, 1e-8)
				if seconds <= tc.cut {
					require.Equal(t, tc.perSec, p.UpstreamModel)
				} else {
					require.Equal(t, tc.perReq, p.UpstreamModel)
				}
			}
			// Verify strictly increasing user-facing price across the entire duration range.
			var prev float64
			for sec := spec.MinSeconds; sec <= spec.MaxSeconds; sec++ {
				p, ok := ResolveCCVideoPlan(k.Group, tc.model, tc.size, sec, tc.video, 1, a)
				require.True(t, ok)
				require.Greater(t, p.FinalAmount, prev, "longer duration must always cost more for users")
				prev = p.FinalAmount
			}
		})
	}
}

func TestCCVideoCatalogueAndIsolation(t *testing.T) {
	allModels := []string{CCVideoModel, CCVideoPortraitModel, CCVideoFlashModel, CCVideo20Model, CCVideo20FastModel, CCVideo20MiniModel, CCVideoKling45Model, CCVideoKling45RefModel}
	for _, model := range allModels {
		spec, ok := ccModelSpecFor(model)
		require.True(t, ok)
		k, a := ccFullDurationCard(model)
		m := ccPriceTable(k.Group, model, 1, a).catalogue(k)
		require.Regexp(t, "^[0-9a-f]{64}$", m.QuoteID)
		require.Equal(t, "per_second", m.BillingStrategy)
		require.Equal(t, "cc", m.Provider)
		require.Equal(t, spec.MinSeconds, m.MinSeconds)
		require.Equal(t, spec.MaxSeconds, m.MaxSeconds)
		require.Equal(t, spec.MaxReferenceImages+spec.MaxReferenceAudios+spec.MaxReferenceVideos, m.MaxReferences)
		require.Equal(t, spec.SupportsCombinedFramesAndReferences, m.SupportsCombinedFramesAndReferences)
		require.Equal(t, spec.MaxReferenceImages, m.MaxReferenceImages)
		require.Equal(t, spec.MaxReferenceAudios, m.MaxReferenceAudios)
		require.Equal(t, spec.MaxReferenceVideos, m.MaxReferenceVideos)
		require.Equal(t, 15000, m.MaxPromptChars)
		require.Equal(t, spec.SupportsFrames, m.SupportsFrames)
		require.False(t, m.SupportsSeed)
		if spec.MaxReferenceVideos > 0 {
			require.Equal(t, []string{"image", "audio", "video"}, m.ReferenceKinds)
			require.NotEqual(t, m.QuoteID, m.ReferenceVideoQuoteID)
		} else if spec.MaxReferenceAudios > 0 {
			require.Equal(t, []string{"image", "audio"}, m.ReferenceKinds)
			require.Empty(t, m.ReferenceVideoQuoteID)
			require.Empty(t, m.ReferenceVideoSizeQuotes)
		} else {
			require.Equal(t, []string{"image"}, m.ReferenceKinds)
			require.Empty(t, m.ReferenceVideoQuoteID)
			require.Empty(t, m.ReferenceVideoSizeQuotes)
		}
		require.Len(t, m.Sizes, len(mediaStudioVideoOfficialTiers(model))*6)
		require.NotEmpty(t, m.Quotes, "default quotes table must be populated even without 720p")
		expectedDurationCount := spec.MaxSeconds - spec.MinSeconds + 1
		for _, size := range m.Sizes {
			require.Len(t, m.SizeQuotes[size], expectedDurationCount)
			for sec := spec.MinSeconds; sec <= spec.MaxSeconds; sec++ {
				p, ok := ResolveCCVideoPlan(k.Group, model, size, sec, false, 1, a)
				require.True(t, ok)
				require.Equal(t, p.Resolution, videoStudioOfficialTier(model, size))
				require.Equal(t, p.FinalAmount, m.SizeQuotes[size][sec])
			}
		}
		data, err := json.Marshal(m)
		require.NoError(t, err)
		require.NotContains(t, string(data), "cc-sd2")
		require.NotContains(t, string(data), "sd-2-")
		require.NotContains(t, string(data), "cc-kling-")
		require.NotContains(t, string(data), "route_revision")
		for _, size := range []string{"7680x4320", "480p", "4K"} {
			_, ok := ResolveCCVideoPlan(k.Group, model, size, spec.MinSeconds, false, 1, a)
			require.False(t, ok)
		}
	}

	// Unsupported reference-video resolution combinations must never quote.
	kp, ap := ccTestCard(CCVideoPortraitModel)
	_, ok := ResolveCCVideoPlan(kp.Group, CCVideoPortraitModel, "832x480", 5, true, 1, ap)
	require.False(t, ok, "seedance-2.5-portrait 480p has no reference-video upstream SKU")
	kf, af := ccTestCard(CCVideoFlashModel)
	_, ok = ResolveCCVideoPlan(kf.Group, CCVideoFlashModel, "1280x720", 5, true, 1, af)
	require.False(t, ok, "seedance-2.5-flash 720p has no reference-video upstream SKU")
	km, am := ccTestCard(CCVideo20MiniModel)
	_, ok = ResolveCCVideoPlan(km.Group, CCVideo20MiniModel, "1280x720", 5, true, 1, am)
	require.False(t, ok, "seedance-2.0-mini does not support reference video")

	// Single-model seedance-2.0-mini group stays strictly isolated to HiAPI.
	hiAPIGroup := &Group{
		ID: 99, Status: StatusActive, Platform: PlatformOpenAI, SubscriptionType: SubscriptionTypeStandard,
		AllowImageGeneration: true, IsExclusive: true,
		ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{HiAPISeedanceMiniModel}},
	}
	require.True(t, IsHiAPIVideoGroup(hiAPIGroup))
	require.False(t, IsCCVideoGroup(hiAPIGroup))
	require.False(t, IsUnifiedVideoGroup(hiAPIGroup))

	// Legacy per-second pricing intervals remain readable without capping at legacy request prices.
	k, a := ccTestCard(CCVideoModel)
	legacySec, legacyReq := 0.30, 4.40
	k.Group.ModelPricing[0].Intervals = []PricingInterval{
		{TierLabel: "480p:nv:second", PerRequestPrice: &legacySec},
		{TierLabel: "480p:all:request", PerRequestPrice: &legacyReq},
	}
	p30, ok := ResolveCCVideoPlan(k.Group, CCVideoModel, "832x480", 30, false, 1, a)
	require.True(t, ok)
	require.Equal(t, "cc-sd2.5-t-480", p30.UpstreamModel)
	require.Equal(t, "second", p30.BillingUnit)
	require.Equal(t, 30, p30.BillingQuantity)
	require.InDelta(t, 9.0, p30.FinalAmount, 1e-8)

	// Legacy request-only cards must never be misinterpreted as per-second rates.
	k.Group.ModelPricing[0].Intervals = []PricingInterval{{TierLabel: "480p:all:request", PerRequestPrice: &legacyReq}}
	_, ok = ResolveCCVideoPlan(k.Group, CCVideoModel, "832x480", 30, false, 1, a)
	require.False(t, ok)

	k, a = ccTestCard(CCVideoModel)
	acc := &a[0].Account
	require.False(t, acc.IsModelSupported("gpt-5"))
	require.False(t, supportsOpenAIRequestModel(acc, "gpt-5", false))
	require.False(t, acc.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityGoodPutVideo))
	require.True(t, acc.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityCCVideo))
	acc.Credentials["base_url"] = "https://hi.example.org"
	require.False(t, acc.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityCCVideo))
	acc.Credentials["base_url"] = CCVideoOrigin
	delete(acc.Extra, "openai_cc_video_supported")
	require.False(t, acc.supportsCCVideo())
	acc.Credentials["openai_capabilities"] = []any{"cc_video"}
	require.True(t, acc.supportsCCVideo())
	acc.Credentials["model_mapping"] = map[string]any{"cc-sd2.5-480": "flash"}
	_, ok = ResolveCCVideoPlan(k.Group, CCVideoModel, "832x480", 20, false, 1, a)
	require.False(t, ok)
	delete(acc.Credentials, "model_mapping")
	k.Group.ModelPricing[0].Currency = "USD"
	_, ok = ResolveCCVideoPlan(k.Group, CCVideoModel, "832x480", 30, false, 1, a)
	require.False(t, ok)
}

func TestCCVideoQuoteBindsRouteAndPrice(t *testing.T) {
	k, a := ccTestCard(CCVideoModel)
	quote := func(rate float64) (CCVideoPlan, string) {
		p, id, ok := ResolveCCVideoQuote(k, CCVideoModel, "832x480", 20, false, rate, a)
		require.True(t, ok)
		return p, id
	}
	p, id := quote(1)
	require.Equal(t, "second", p.BillingUnit)
	require.Equal(t, "cc-sd2.5-480", p.UpstreamModel)
	require.InDelta(t, 7.2, p.FinalAmount, 1e-8)
	_, next := quote(1.02)
	require.NotEqual(t, id, next)
	*k.Group.ModelPricing[0].Intervals[1].PerRequestPrice = .60
	_, next = quote(1)
	require.NotEqual(t, id, next)
	*k.Group.ModelPricing[0].Intervals[1].PerRequestPrice = .55
	a[0].ID++
	_, next = quote(1)
	require.Equal(t, id, next, "account rotation does not change the SKU set")
	a[0].ID--
	a[0].Credentials["model_mapping"] = map[string]any{"cc-sd2.5-t-480": "cc-sd2.5-t-480"}
	p2, next := quote(1)
	require.Equal(t, p.FinalAmount, p2.FinalAmount)
	require.Equal(t, "second", p2.BillingUnit)
	require.Equal(t, "cc-sd2.5-t-480", p2.UpstreamModel)
	require.NotEqual(t, id, next)
}

func TestCCVideoBasePlusStepPricing(t *testing.T) {
	require.Equal(t, []string{"480p", "720p", "1080p", "4k"}, CCVideoAdminPriceTiers(CCVideoModel))
	require.Equal(t, []string{"720p:base", "720p:step"}, CCVideoAdminPriceTiers(CCVideo20Model))
	require.Equal(t, []string{"720p:base", "720p:step"}, CCVideoAdminPriceTiers(CCVideo20FastModel))
	require.Equal(t, []string{"480p:base", "480p:step", "720p:base", "720p:step"}, CCVideoAdminPriceTiers(CCVideo20MiniModel))

	status := CCVideoAdminRoutingStatus(CCVideo20FastModel)
	require.NotNil(t, status)
	require.Equal(t, "base_plus_second", status.PricingModel)
	require.NotNil(t, status.Tiers["720p"].PerRequestCost)
	require.InDelta(t, 1.6, *status.Tiers["720p"].PerRequestCost, 1e-8)
	require.NotNil(t, status.Tiers["720p"].MaxRequestCost)
	require.InDelta(t, 2.8, *status.Tiers["720p"].MaxRequestCost, 1e-8)

	// Base + step pricing for Seedance 2.0 Fast: base 2.80 (4s) + 0.20 per extra second.
	k, accounts := ccTestCard(CCVideo20FastModel)
	base, step := 2.80, 0.20
	k.Group.ModelPricing[0].Intervals = []PricingInterval{
		{TierLabel: "720p:base", PerRequestPrice: &base},
		{TierLabel: "720p:step", PerRequestPrice: &step},
	}

	cat := ccPriceTable(k.Group, CCVideo20FastModel, 1, accounts).catalogue(k)
	require.Equal(t, "base_plus_second", cat.BillingStrategy)
	prev := 0.0
	for sec := 4; sec <= 15; sec++ {
		want := 2.80 + float64(sec-4)*0.20
		require.InDelta(t, want, cat.SizeQuotes["1280x720"][sec], 1e-8)
		require.Greater(t, cat.SizeQuotes["1280x720"][sec], prev)
		prev = cat.SizeQuotes["1280x720"][sec]
	}

	// Reservation validation succeeds at both 1x and non-1x multipliers.
	for _, factor := range []float64{1, 1.25} {
		plan, quoteID, ok := ResolveCCVideoQuote(k, CCVideo20FastModel, "1280x720", 15, false, factor, accounts)
		require.True(t, ok)
		require.Equal(t, "request", plan.BillingUnit)
		require.Equal(t, 1, plan.BillingQuantity)
		require.InDelta(t, 5.0, plan.UnitPrice, 1e-8)
		require.InDelta(t, 5.0*factor, plan.FinalAmount, 1e-8)
		require.Equal(t, "cc-sd2-fast-720", plan.UpstreamModel)
		job := DurableVideoJob{
			UserID: k.UserID, GroupID: k.Group.ID, Model: plan.LogicalModel,
			RelayOrigin: CCVideoOrigin, Multiplier: factor, AccountID: plan.AccountID,
			Resolution: plan.Resolution, Seconds: plan.Seconds, Currency: plan.Currency,
			HoldAmount: plan.FinalAmount, ReferenceAmount: plan.UnitPrice,
			CCPlan: plan, CCQuoteID: quoteID,
		}
		require.True(t, ValidCCReservation(job, k.Group, factor, accounts))
	}

	// Half-configured pair (base without step, no legacy per-second fallback) fails closed.
	k.Group.ModelPricing[0].Intervals = []PricingInterval{
		{TierLabel: "720p:base", PerRequestPrice: &base},
	}
	_, ok := ResolveCCVideoPlan(k.Group, CCVideo20FastModel, "1280x720", 4, false, 1, accounts)
	require.False(t, ok)

	// Legacy per-second interval still works seamlessly as fallback, and base+step wins when both exist.
	legacySec := 0.34
	k.Group.ModelPricing[0].Intervals = []PricingInterval{
		{TierLabel: "720p", PerRequestPrice: &legacySec},
	}
	pLegacy, ok := ResolveCCVideoPlan(k.Group, CCVideo20FastModel, "1280x720", 10, false, 1, accounts)
	require.True(t, ok)
	require.Equal(t, "second", pLegacy.BillingUnit)
	require.InDelta(t, 3.4, pLegacy.FinalAmount, 1e-8)

	// Three-key hybrid ramp on any model follows unified min(perSec*s, base+(s-min)*step) semantics.
	hybridSec := 0.45
	k.Group.ModelPricing[0].Intervals = []PricingInterval{
		{TierLabel: "720p", PerRequestPrice: &hybridSec},
		{TierLabel: "720p:base", PerRequestPrice: &base},
		{TierLabel: "720p:step", PerRequestPrice: &step},
	}
	// At 5s: 0.45*5 = 2.25 < 2.80+0.20 = 3.00 -> per-second wins.
	pShort, ok := ResolveCCVideoPlan(k.Group, CCVideo20FastModel, "1280x720", 5, false, 1, accounts)
	require.True(t, ok)
	require.Equal(t, "second", pShort.BillingUnit)
	require.InDelta(t, 2.25, pShort.FinalAmount, 1e-8)
	// At 10s: 0.45*10 = 4.50 > 2.80+6*0.20 = 4.00 -> ramp curve wins.
	pPair, ok := ResolveCCVideoPlan(k.Group, CCVideo20FastModel, "1280x720", 10, false, 1, accounts)
	require.True(t, ok)
	require.Equal(t, "request", pPair.BillingUnit)
	require.InDelta(t, 4.0, pPair.FinalAmount, 1e-8)
}

func TestCCVideoReceiptValidation(t *testing.T) {
	for _, body := range []string{`{"status":"SUCCEEDED"}`, `{"status":"SUCCEEDED","task_id":"job","object":{}}`, `{"status":"SUCCEEDED","object":"http://bad"}`} {
		r, err := decodeCCReceipt(strings.NewReader(body), "job")
		require.NoError(t, err)
		require.Equal(t, "SUCCEEDED", r.Status)
	}
	for _, body := range []string{`{"status":"SUCCEEDED","task_id":"different"}`, `{"status":"FAILED","object":"https://cdn.example.org/file"}`, `{"status":"RUNNING","task_id":"different"}`, `{"status":"UNKNOWN"}`, `not json`} {
		_, err := decodeCCReceipt(strings.NewReader(body), "job")
		require.ErrorIs(t, err, errCCUnconfirmed)
	}
}

func TestCCVideoRejectionDomains(t *testing.T) {
	for _, status := range []string{`400`, `false`, `"error"`, `"fAiLeD"`, `"INVALID_ARGUMENT"`} {
		body := fmt.Sprintf(`{"status":%s,"error":{"status":"INVALID_ARGUMENT","id":"trace-42","url":"https://docs.example","message":"bad size"}}`, status)
		r, ok := parseCCExplicitRejection(strings.NewReader(body), 400)
		require.True(t, ok, body)
		require.Equal(t, "bad size", r.Reason)
	}
	for _, field := range []string{"task_id", "taskId", "job_id", "jobId", "video_url", "object", "id", "url"} {
		for _, domain := range []string{"data", "result", "task", "job"} {
			body := fmt.Sprintf(`{"status":"FAILED: denied","error":{"message":"denied","%s":[{"%s":"video"}]}}`, domain, field)
			_, ok := parseCCExplicitRejection(strings.NewReader(body), 400)
			require.False(t, ok, body)
			_, err := decodeCCReceipt(strings.NewReader(body), "")
			require.ErrorIs(t, err, errCCUnconfirmed, body)
		}
	}
	for _, text := range []string{"Accepted", "Queued", "Processing", "IN_PROGRESS", "created", "SUCCESS", "check later", "已受理", "排队中", "处理中", "生成中"} {
		for _, pattern := range []string{`invalid: %s`, `{"error":"%s"}`, `{"error":{"message":"denied","code":"%s"}}`, `{"status":"FAILED","error":{"message":"%s"}}`, `{"message":"denied","detail":"%s"}`, `{"msg":"%s"}`, `{"status":"FAILED: %s"}`} {
			body := fmt.Sprintf(pattern, text)
			_, ok := parseCCExplicitRejection(strings.NewReader(body), 429)
			require.False(t, ok, body)
		}
	}
	for _, body := range []string{`please wait`, `something happened`, `{"taskId":"paid","taskId":null,"message":"denied"}`, `{"error":{"message":"denied","data":{"status":"pEnDiNg"}}}`, `{"error":"invalid"} garbage`, `{"error":"denied","extra":[[[[[[[[[0]]]]]]]]]}`} {
		_, ok := parseCCExplicitRejection(strings.NewReader(body), 400)
		require.False(t, ok, body)
	}
}

func TestCCVideoExplicitChannelRejection(t *testing.T) {
	for _, body := range []string{
		`{"error":{"message":"当前分组 default 下对于模型 cc-sd2.5-nv-720 无可用渠道","type":"new_api_error","code":"model_not_found"}}`,
		`{"success":false,"error":{"code":"channel_not_found","message":"Unavailable"}}`,
		`{"code":"model_not_available"}`, `{"message":"模型不存在"}`, `{"detail":"模型未上架"}`,
		`{"error":"模型 cc-sd2.5-nv-720 尚未上架"}`,
		`未找到可用渠道`, `No available channel for requested model`,
	} {
		r, ok := parseCCExplicitRejection(strings.NewReader(body), 503)
		require.True(t, ok, body)
		require.Equal(t, "FAILED", r.Status)
		require.True(t, r.ChannelUnavailable)
		require.NotEmpty(t, r.Reason)
		_, ok = parseCCExplicitRejection(strings.NewReader(body), 502)
		require.False(t, ok)
	}
	for _, body := range []string{
		``, `not found`, `service unavailable`, `{"status":"FAILED"}`, `{"error":"upstream overloaded"}`,
		`<html>no available channel</html>`, `{"error":"no available channel","task_id":"native"}`,
		`{"error":"no available channel","task_id":null}`, `{"error":"no available channel","task_id":"x","task_id":null}`,
		`{"error":{"code":"model_not_found","message":"queued"}}`, `{"message":"无可用渠道","data":[{"job_id":"native"}]}`,
		`{"message":"模型不存在","meta":{"note":"\u0071ueued"}}`, `{"error":"模型不存在","success":true}`,
		`{"error":"模型不存在","error":"模型不存在"}`, `{"message":"无可用渠道"} trailing`, `queued: no available channel`,
		`{"error":"timeout","code":"model_not_found"}`, `{"error":"no available channel","result":{"status":"accepted"}}`,
		`{"prompt":"no available channel","message":"gateway failure"}`, `无可用渠道` + strings.Repeat(" ", ccReceiptLimit),
		`{"error":"无可用渠道","task-id":"native-123"}`, `{"error":"无可用渠道","is_accepted":true}`,
		`{"error":"无可用渠道","timeout":true}`, `{"message":"No available channel for status lookup; submission outcome unknown"}`,
		`{"error":"无可用渠道","extra":{"nested":"ok"}}`,
		`{"error":"无可用渠道","code":"SUBMISSION_OUTCOME_UNKNOWN"}`,
		`{"error":"无可用渠道","code":"RETRY_LATER"}`,
	} {
		_, ok := parseCCExplicitRejection(strings.NewReader(body), 503)
		require.False(t, ok, body[:min(len(body), 100)])
	}
}

func TestCCVideoTrackableReceipts(t *testing.T) {
	for status, want := range map[string]string{"pending": "PENDING", "running": "RUNNING", "QUEUED": "PENDING", "pRoCeSsInG": "RUNNING", "in_progress": "RUNNING", "accepted": "PENDING"} {
		r, err := decodeCCReceipt(strings.NewReader(fmt.Sprintf(`{"status":"%s","task_id":"native"}`, status)), "")
		require.NoError(t, err)
		require.Equal(t, want, r.Status)
		require.Equal(t, "native", r.ID)
	}
	for _, body := range []string{`{"status":"FAILED","video_url":"https://example.org/a"}`, `{"status":"failed: denied","data":{"status":"SUCCEEDED"}}`, `{"status":"FAILED","task_id":"native"}`, `{"status":"FAILED","id":"native","object":"video"}`, `{"status":"FAILED: processing"}`, `{"status":"FAILED","error":{"code":"queued"}}`} {
		_, err := decodeCCReceipt(strings.NewReader(body), "")
		require.ErrorIs(t, err, errCCUnconfirmed, body)
	}
	for _, body := range []string{
		`{"id":"other","object":"video","status":"FAILED"}`,
		`{"task_id":"native","id":"other","status":"RUNNING"}`,
		`{"id":"native","object":"https://cdn.example.org/file.mp4","status":"FAILED"}`,
		`{"id":"native","object":"video","video_url":"https://cdn.example.org/file.mp4","status":"FAILED"}`,
	} {
		_, err := decodeCCReceipt(strings.NewReader(body), "native")
		require.ErrorIs(t, err, errCCUnconfirmed, body)
	}
	for _, body := range []string{
		`{"status":"failed: denied","task_id":"native"}`,
		`{"id":"native","object":"video","status":"FAILED"}`,
		`{"id":"native","object":"video","status":"FAILED: upstream rejected","created_at":1797342225,"model":"cc-sd2.5-480"}`,
		`{"task_id":"native","status":"FAILURE"}`,
		`{"task_id":"native","status":"TIMEOUT"}`,
		`{"task_id":"native","status":"TIMED_OUT: auto refunded after 180m"}`,
		`{"task_id":"native","object":"video","status":"CANCELLED"}`,
		`{"task_id":"native","status":"CANCELED"}`,
		`{"task_id":"native","status":"EXPIRED","error":{"message":"task expired"}}`,
	} {
		r, err := decodeCCReceipt(strings.NewReader(body), "native")
		require.NoError(t, err, body)
		require.Equal(t, "FAILED", r.Status)
	}
	// Poll-only terminal failure statuses must NEVER trigger refund on create (expected==""),
	// and must still fail closed on poll when carrying conflicting acceptance or media evidence.
	for _, body := range []string{
		`{"status":"FAILURE"}`,
		`{"status":"TIMEOUT"}`,
		`{"status":"TIMED_OUT"}`,
		`{"status":"CANCELLED"}`,
		`{"status":"CANCELED"}`,
		`{"status":"EXPIRED"}`,
	} {
		_, err := decodeCCReceipt(strings.NewReader(body), "")
		require.ErrorIs(t, err, errCCUnconfirmed, body)
	}
	for _, body := range []string{
		`{"task_id":"native","status":"TIMEOUT: processing"}`,
		`{"task_id":"native","status":"CANCELLED","video_url":"https://cdn.example.org/out.mp4"}`,
		`{"task_id":"native","status":"EXPIRED","data":{"status":"SUCCEEDED"}}`,
		`{"task_id":"other","status":"TIMEOUT"}`,
	} {
		_, err := decodeCCReceipt(strings.NewReader(body), "native")
		require.ErrorIs(t, err, errCCUnconfirmed, body)
	}
}

func TestCCVideoSubmitDiagnostic(t *testing.T) {
	private := "prompt=private-input https://private.example/media Bearer fixture-123"
	err := fmt.Errorf("%s: %w", private, &pq.Error{
		Code: "23514", Constraint: "cc_video_jobs_resolution_check", Message: private, Detail: private,
	})
	got := CCVideoSubmitDiagnostic(err)
	require.Contains(t, got, "23514")
	require.Contains(t, got, "cc_video_jobs_resolution_check")
	require.Equal(t, errCCNotSent.Error(), CCVideoSubmitDiagnostic(fmt.Errorf("%s: %w", private, errCCNotSent)))
	for _, diagnostic := range []string{got, CCVideoSubmitDiagnostic(fmt.Errorf("%s", private))} {
		for _, secret := range []string{"private", "fixture-123", "Bearer", "https://"} {
			require.NotContains(t, diagnostic, secret)
		}
	}
}

func TestCCVideoOverloadClassification(t *testing.T) {
	for _, text := range []string{"The requested model is temporarily overloaded.", "overload", "Too Many Requests", "rate limit exceeded", "rate_limit_exceeded", "model is busy", "temporarily busy", "at capacity", "insufficient capacity"} {
		require.True(t, isCCOverloadFailure(ccReceipt{Status: "FAILED", Reason: text}), text)
	}
	for _, text := range []string{"invalid parameter: capacity", "capacity parameter is required", "input length exceeds capacity", "content policy: model is busy", "unsafe content", "channel unavailable: overloaded", "model not found", "timeout", "capacity_limit_invalid", "insufficient quota"} {
		require.False(t, isCCOverloadFailure(ccReceipt{Status: "FAILED", Reason: text, RateLimited: true}), text)
	}
	require.False(t, isCCOverloadFailure(ccReceipt{Status: "FAILED", Reason: "overloaded", ChannelUnavailable: true}))
	for _, raw := range []string{`{"status":"FAILED","reason":"temporarily busy"}`, `{"status":"FAILED","error":{"code":"MODEL_OVERLOADED"}}`} {
		r, err := decodeCCReceiptBytes([]byte(raw), "old")
		require.NoError(t, err)
		require.True(t, isCCOverloadFailure(r), raw)
	}
	_, err := decodeCCReceiptBytes([]byte(`{"status":"FAILED","reason":"overloaded but already accepted"}`), "old")
	require.ErrorIs(t, err, errCCUnconfirmed)
	for _, raw := range []string{`{"status":"TIMEOUT: overload"}`, `{"status":"CANCELLED: overload"}`, `{"status":"FAILED: overload","error":{"code":"CONTENT_POLICY"}}`} {
		r, err := decodeCCReceiptBytes([]byte(raw), "old")
		require.NoError(t, err)
		require.False(t, isCCOverloadFailure(r), raw)
	}
}

func TestCCVideoDiagnosticRedaction(t *testing.T) {
	b := []byte(`{"error":{"message":"Service unavailable https://private.example/path Bearer fixture-123"},"message":"overloaded","msg":"prompt=private-input","detail":"upstream","code":"503","status":"error","data":{},"result":{},"id":1,"type":"test","state":"error","taskId":"secret","https://private.example":"prompt"}`)
	fields := ccDiagnosticFields(b, nil)
	enc := zapcore.NewMapObjectEncoder()
	for _, field := range fields {
		field.AddTo(enc)
	}
	require.EqualValues(t, len(b), enc.Fields["body_len"])
	require.Len(t, enc.Fields["top_keys"], 10)
	require.Contains(t, enc.Fields["diagnostic"], "Service unavailable")
	for _, secret := range []string{"private", "fixture-123", "Bearer", "https://", "secret"} {
		require.NotContains(t, fmt.Sprint(fields), secret)
	}
	for _, raw := range []string{`Bearer fixture-123`, `token=fixture-123`, `api_key: fixture-123`, `HTTPS://fixture-123`, `https:\/\/fixture-123`, `{"access_token":"fixture-123"}`} {
		require.NotContains(t, sanitizeCCDiagnostic(raw), "fixture-123")
	}
	require.Len(t, []rune(sanitizeCCDiagnostic(strings.Repeat("测", 300))), 200)
}

func TestCCVideoSeedanceExclusiveModes(t *testing.T) {
	for _, model := range []string{CCVideoModel, CCVideoPortraitModel, CCVideoFlashModel, CCVideo20Model, CCVideo20FastModel, CCVideo20MiniModel} {
		spec, ok := ccModelSpecFor(model)
		require.True(t, ok)
		require.False(t, spec.SupportsCombinedFramesAndReferences)
		for _, frame := range []string{"first_frame", "last_frame"} {
			for _, ref := range []string{"reference_image", "reference_audio", "reference_voice", "reference_video"} {
				media := CCMediaList{{Type: ref, URL: "https://cdn.example.org/ref"}, {Type: frame, URL: "https://cdn.example.org/frame"}}
				require.ErrorIs(t, media.ValidateForModel(model), ErrCCFramesAndReferencesConflict, model, frame, ref)
			}
		}
		frames := fmt.Sprintf(`{"model":%q,"prompt":"pan","seconds":5,"first_frame_url":"https://cdn.example.org/f","end_frame_url":"https://cdn.example.org/l"}`, model)
		r, err := ParseCCVideoRequest("application/json", []byte(frames))
		require.NoError(t, err)
		require.Len(t, r.Media, 2)
		require.Equal(t, "last_frame", r.Media[1].Type)
	}
}

func TestCCVideoRequestEnvelopes(t *testing.T) {
	const media = `[{"type":"reference_image","url":"https://cdn.example.org/i"},{"type":"reference_audio","url":"http://cdn.example.org/a"},{"type":"reference_video","url":"https://cdn.example.org/v"}]`
	for _, model := range []string{CCVideoModel, CCVideoPortraitModel} {
		var want *CCVideoRequest
		for _, fields := range []string{
			`"prompt":"pan","size":"720x1280","seconds":8,"media":` + media,
			`"input":{"prompt":"pan","media":` + media + `},"parameters":{"duration":8,"resolution":"720p","ratio":"9:16"}`,
			`"input":{"prompt":"pan","media":` + media + `},"parameters":{"seconds":8,"aspect_ratio":"9:16","size":"720x1280"}`,
			`"prompt":"pan","duration":8,"seconds":8,"aspect_ratio":"9:16","images":["https://cdn.example.org/i"],"reference_voice":"http://cdn.example.org/a","videoUrls":["https://cdn.example.org/v"]`,
		} {
			r, err := ParseCCVideoRequest("application/json; charset=utf-8", []byte(fmt.Sprintf(`{"model":%q,"quote_id":"revision",%s}`, model, fields)))
			require.NoError(t, err, fields)
			if want == nil {
				want = r
			}
			require.Equal(t, want, r)
			require.True(t, r.Media.HasVideo())
			require.Equal(t, "reference_voice", r.Media[1].Type)
			require.Equal(t, "revision", r.QuoteID)
			require.Equal(t, "9:16", r.Info().AspectRatio)
			require.Len(t, r.Info().InputImageURLs, 1)
		}
	}
	for _, group := range ccMediaAliases {
		for _, alias := range group.names {
			prefix := ""
			if group.role == "last_frame" {
				prefix = `"first_frame":"https://cdn.example.org/start",`
			}
			for _, value := range []string{`"https://cdn.example.org/x"`, `["https://cdn.example.org/x"]`} {
				body := fmt.Sprintf(`{"model":"seedance-2.5","prompt":"p","duration":5,%s%q:%s}`, prefix, alias, value)
				r, err := ParseCCVideoRequest("application/json", []byte(body))
				if group.limit == 1 && value[0] == '[' {
					require.Error(t, err)
					continue
				}
				require.NoError(t, err, alias)
				require.Equal(t, group.role, r.Media[len(r.Media)-1].Type)
				require.Equal(t, "1280x720", r.Size)
			}
		}
	}
}

func TestCCVideoInvalidEnvelopes(t *testing.T) {
	for _, fields := range []string{
		`"seconds":6`, `"duration":6`, `"duration":null`, `"MODEL":"seedance-2.5"`, `"seed":1`, `"Prompt":"x"`,
		`"resolution":"1080p"`, `"resolution":"4k"`, `"ratio":"1:1","aspect_ratio":"9:16"`, `"ratio":"5:4"`,
		`"size":"832x480","resolution":"720p"`, `"size":"832x480","ratio":"1:1"`, `"size":"1920x1080"`,
		`"first_frame":[]`, `"last_frame":"https://cdn.example.org/l"`, `"audio":true`, `"video":[null]`, `"images":null`,
		`"media":[],"videos":[]`, `"images":"https://cdn.example.org/i","image":"https://cdn.example.org/other"`,
		`"media":[{"type":"reference_video","url":"https://cdn.example.org/x","other":1}]`,
		`"media":[{"Type":"reference_video","url":"https://cdn.example.org/x"}]`,
		`"media":[{"type":"reference_video","url":"https://cdn.example.org/x","url":"https://cdn.example.org/y"}]`,
		`"media":[{"type":"other","url":"https://cdn.example.org/x"}]`,
		`"media":[{"type":"first_frame","url":"https://cdn.example.org/x"},{"type":"first_frame","url":"https://cdn.example.org/y"}]`,
		`"reference_audio":"data:video/mp4;base64,MDAwMGZ0eXBpc29tdGVzdA=="`, `"reference_image":"data:image/png;base64,eA=="`,
	} {
		_, err := ParseCCVideoRequest("application/json", []byte(`{"model":"seedance-2.5-portrait","prompt":"p","seconds":5,`+fields+`}`))
		require.Error(t, err, fields)
	}
	for _, fields := range []string{
		`"input":{"prompt":"x","seed":2},"parameters":{"duration":5}`,
		`"input":{"prompt":"x"},"parameters":{"duration":5,"other":1}`,
		`"input":{"prompt":"x"},"parameters":{"duration":5,"seconds":6}`,
		`"prompt":"p","input":{"prompt":"x"},"parameters":{"duration":5}`,
		`"input":{"prompt":"x","media":[]},"parameters":{"duration":5},"video":"https://cdn.example.org/v"`,
		`"input":{"prompt":"x"},"parameters":{"duration":5},"seconds":6`,
	} {
		_, err := ParseCCVideoRequest("application/json", []byte(`{"model":"seedance-2.5",`+fields+`}`))
		require.Error(t, err, fields)
	}
	for _, value := range []string{"http://127.0.0.1", "http://10.0.0.1/a", "http://169.254.169.254/", "http://[::1]", "http://[::ffff:192.168.1.1]", "http://localhost./", "http://127.1", "http://2130706433", "http://0x7f000001", "https://user@public.example.org", "ftp://public.example.org/x", "file:///local", "https://public.example.org/#frag"} {
		_, err := ParseCCVideoRequest("application/json", []byte(fmt.Sprintf(`{"model":"seedance-2.5","seconds":5,"prompt":"x","video":%q}`, value)))
		require.Error(t, err, value)
	}
}

func TestCCVideoRequestLimits(t *testing.T) {
	video := make([]byte, (8<<20)+1)
	copy(video, "0000ftypisom")
	for _, n := range []int{8 << 20, len(video)} {
		media := CCMediaList{{Type: "reference_video", URL: "data:video/mp4;base64," + base64.StdEncoding.EncodeToString(video[:n])}}
		require.Equal(t, n == 8<<20, media.Validate() == nil)
	}
	for _, model := range []string{CCVideoModel, CCVideoPortraitModel} {
		check := func(media CCMediaList, prompt string) error {
			b, err := json.Marshal(CCVideoRequest{Model: model, Prompt: prompt, Seconds: 5, Media: media})
			require.NoError(t, err)
			_, err = ParseCCVideoRequest("application/json", b)
			return err
		}
		var all CCMediaList
		for role, limit := range map[string]int{"first_frame": 1, "last_frame": 1, "reference_image": 30, "reference_voice": 10, "reference_video": 10} {
			var part CCMediaList
			item := CCVideoMedia{Type: role, URL: "https://cdn.example.org/asset"}
			for range limit {
				part = append(part, item)
			}
			if strings.HasPrefix(role, "reference_") {
				all = append(all, part...)
			}
			if role == "reference_voice" {
				item.Type = "reference_audio"
			}
			if role == "last_frame" {
				part = append(part, CCVideoMedia{Type: "first_frame", URL: item.URL})
			}
			require.NoError(t, check(part, "x"))
			require.Error(t, check(append(part, item), "x"), role)
		}
		require.Len(t, all, 50)
		require.ErrorIs(t, check(append(all, CCVideoMedia{Type: "first_frame", URL: "https://cdn.example.org/f"}), "x"), ErrCCFramesAndReferencesConflict)
		for _, ch := range []string{"镜", "🎬"} {
			require.NoError(t, check(all, strings.Repeat(ch, 15000)))
			require.Error(t, check(nil, strings.Repeat(ch, 15001)))
		}
	}
	_, err := ParseCCVideoRequest("application/json", append([]byte(`{"model":"seedance-2.5","prompt":"x","seconds":5}`), bytes.Repeat([]byte{' '}, 24<<20)...))
	require.Error(t, err)

	// Verify tighter per-model limits on 2.5 Flash and 2.0 series.
	for _, tc := range []struct {
		model                      string
		minSec, maxSec             int
		maxImg, maxAudio, maxVideo int
	}{
		{CCVideoFlashModel, 5, 30, 10, 5, 5},
		{CCVideo20Model, 4, 15, 9, 3, 3},
		{CCVideo20FastModel, 4, 15, 9, 3, 3},
		{CCVideo20MiniModel, 4, 15, 9, 3, 0},
	} {
		check := func(sec int, media CCMediaList) error {
			b, err := json.Marshal(CCVideoRequest{Model: tc.model, Prompt: "x", Seconds: sec, Size: "1280x720", Media: media})
			require.NoError(t, err)
			_, err = ParseCCVideoRequest("application/json", b)
			return err
		}
		require.NoError(t, check(tc.minSec, nil), tc.model)
		require.NoError(t, check(tc.maxSec, nil), tc.model)
		require.Error(t, check(tc.minSec-1, nil), tc.model)
		require.Error(t, check(tc.maxSec+1, nil), tc.model)
		for role, limit := range map[string]int{"reference_image": tc.maxImg, "reference_voice": tc.maxAudio, "reference_video": tc.maxVideo} {
			var part CCMediaList
			item := CCVideoMedia{Type: role, URL: "https://cdn.example.org/asset"}
			for range limit {
				part = append(part, item)
			}
			require.NoError(t, check(tc.minSec, part), tc.model+":"+role)
			require.Error(t, check(tc.minSec, append(part, item)), tc.model+":"+role+"+1")
		}
	}
}

func TestCCVideoKling45PayloadValidationAndPricing(t *testing.T) {
	// Default canvas without 720p falls back to 480p (832x480); 720p is rejected.
	req, err := ParseCCVideoRequest("application/json", []byte(`{"model":"kling-4.5","prompt":"ocean tide","seconds":5}`))
	require.NoError(t, err)
	require.Equal(t, "832x480", req.Size)
	_, err = ParseCCVideoRequest("application/json", []byte(`{"model":"kling-4.5","prompt":"ocean tide","seconds":5,"resolution":"720p"}`))
	require.Error(t, err)
	_, err = ParseCCVideoRequest("application/json", []byte(`{"model":"kling-4.5","prompt":"ocean tide","seconds":5,"size":"1280x720"}`))
	require.Error(t, err)

	// kling-4.5 allows first/last frame or 1-2 reference_image aliases, forbids mixing and forbids audio/video or >2 images.
	reqFrames, err := ParseCCVideoRequest("application/json", []byte(`{"model":"kling-4.5","prompt":"pan","seconds":10,"size":"1920x1080","media":[{"type":"last_frame","url":"https://cdn.example.org/end.png"},{"type":"first_frame","url":"https://cdn.example.org/start.png"}]}`))
	require.NoError(t, err)
	_, err = ParseCCVideoRequest("application/json", []byte(`{"model":"kling-4.5","prompt":"pan","seconds":10,"size":"1920x1080","media":[{"type":"reference_image","url":"https://cdn.example.org/a.png"},{"type":"reference_image","url":"https://cdn.example.org/b.png"}]}`))
	require.NoError(t, err)
	for _, bad := range []string{
		`{"model":"kling-4.5","prompt":"pan","seconds":10,"media":[{"type":"reference_image","url":"https://cdn.example.org/1.png"},{"type":"reference_image","url":"https://cdn.example.org/2.png"},{"type":"reference_image","url":"https://cdn.example.org/3.png"}]}`,
		`{"model":"kling-4.5","prompt":"pan","seconds":10,"media":[{"type":"first_frame","url":"https://cdn.example.org/1.png"},{"type":"reference_image","url":"https://cdn.example.org/2.png"}]}`,
		`{"model":"kling-4.5","prompt":"pan","seconds":10,"media":[{"type":"reference_voice","url":"https://cdn.example.org/a.mp3"}]}`,
		`{"model":"kling-4.5","prompt":"pan","seconds":10,"media":[{"type":"reference_video","url":"https://cdn.example.org/a.mp4"}]}`,
	} {
		_, err := ParseCCVideoRequest("application/json", []byte(bad))
		require.Error(t, err, bad)
	}

	// Upstream wire payload for cc-kling-4.5-* normalizes [first_frame, last_frame] -> [reference_image #1, reference_image #2].
	klingBody, err := reqFrames.body(t.Context(), DurableVideoJob{
		ID: "job-kling-1",
		CCPlan: CCVideoPlan{
			LogicalModel:  CCVideoKling45Model,
			UpstreamModel: "cc-kling-4.5-1080",
			Resolution:    "1080p",
			Ratio:         "16:9",
			Seconds:       10,
		},
	}, nil, "")
	require.NoError(t, err)
	require.JSONEq(t, `{
		"model":"cc-kling-4.5-1080",
		"input":{"prompt":"pan","media":[
			{"type":"reference_image","url":"https://cdn.example.org/start.png"},
			{"type":"reference_image","url":"https://cdn.example.org/end.png"}
		]},
		"parameters":{"duration":10,"ratio":"16:9","resolution":"1080p","prompt_extend":false,"watermark":false}
	}`, string(klingBody))

	// Seedance wire payload keeps native first_frame / last_frame untouched.
	sdBody, err := reqFrames.body(t.Context(), DurableVideoJob{
		ID: "job-sd-1",
		CCPlan: CCVideoPlan{
			LogicalModel:  CCVideoModel,
			UpstreamModel: "cc-sd2.5-1080",
			Resolution:    "1080p",
			Ratio:         "16:9",
			Seconds:       10,
		},
	}, nil, "")
	require.NoError(t, err)
	require.Contains(t, string(sdBody), `"type":"first_frame"`)
	require.Contains(t, string(sdBody), `"type":"last_frame"`)
	require.Contains(t, string(sdBody), `"prompt_extend":false`)
	require.Contains(t, string(sdBody), `"watermark":false`)

	// kling-4.5-ref supports 1-6 reference_image items, rejects frames, >6 images, audio, and video.
	sixImgs := make(CCMediaList, 6)
	for i := range sixImgs {
		sixImgs[i] = CCVideoMedia{Type: "reference_image", URL: fmt.Sprintf("https://cdn.example.org/%d.png", i+1)}
	}
	b6, err := json.Marshal(CCVideoRequest{Model: CCVideoKling45RefModel, Prompt: "story", Seconds: 45, Size: "1920x1080", Media: sixImgs})
	require.NoError(t, err)
	_, err = ParseCCVideoRequest("application/json", b6)
	require.NoError(t, err)
	b7, err := json.Marshal(CCVideoRequest{Model: CCVideoKling45RefModel, Prompt: "story", Seconds: 45, Size: "1920x1080", Media: append(sixImgs, CCVideoMedia{Type: "reference_image", URL: "https://cdn.example.org/7.png"})})
	require.NoError(t, err)
	_, err = ParseCCVideoRequest("application/json", b7)
	require.Error(t, err)
	_, err = ParseCCVideoRequest("application/json", []byte(`{"model":"kling-4.5-ref","prompt":"story","seconds":5,"media":[{"type":"first_frame","url":"https://cdn.example.org/1.png"}]}`))
	require.Error(t, err)

	// kling-4.5-ref uses base_plus_second admin tiers and quotes cleanly across 4-45s.
	require.False(t, CCVideoUsesBasePlusStep(CCVideoKling45Model))
	require.Equal(t, []string{"480p", "1080p"}, CCVideoAdminPriceTiers(CCVideoKling45Model))
	require.True(t, CCVideoUsesBasePlusStep(CCVideoKling45RefModel))
	require.Equal(t, []string{"480p:base", "480p:step", "1080p:base", "1080p:step"}, CCVideoAdminPriceTiers(CCVideoKling45RefModel))

	base480, step480, base1080, step1080 := 4.40, 0.18, 6.90, 0.30
	k, accounts := ccTestCard(CCVideoKling45RefModel)
	k.Group.ModelPricing[0].Intervals = []PricingInterval{
		{TierLabel: "480p:base", PerRequestPrice: &base480},
		{TierLabel: "480p:step", PerRequestPrice: &step480},
		{TierLabel: "1080p:base", PerRequestPrice: &base1080},
		{TierLabel: "1080p:step", PerRequestPrice: &step1080},
	}
	cat := ccPriceTable(k.Group, CCVideoKling45RefModel, 1, accounts).catalogue(k)
	require.Equal(t, "base_plus_second", cat.BillingStrategy)
	require.InDelta(t, 4.40, cat.SizeQuotes["832x480"][4], 1e-8)
	require.InDelta(t, 11.78, cat.SizeQuotes["832x480"][45], 1e-8)
	require.InDelta(t, 6.90, cat.SizeQuotes["1920x1080"][4], 1e-8)
	require.InDelta(t, 19.20, cat.SizeQuotes["1920x1080"][45], 1e-8)
	require.InDelta(t, 4.40, cat.Quotes[4], 1e-8, "default quotes table should point to 832x480 when 720p does not exist")
}

func TestCCVideo4KResolutionPlanAndDispatch(t *testing.T) {
	req, err := ParseCCVideoRequest("application/json", []byte(`{"model":"seedance-2.5","prompt":"aerial coastline","seconds":5,"resolution":"4k","ratio":"16:9"}`))
	require.NoError(t, err)
	require.Equal(t, "3840x2160", req.Size)
	res, ratio := ccCanvas(CCVideoModel, req.Size)
	require.Equal(t, "4k", res)
	require.Equal(t, "16:9", ratio)

	k, accounts := ccTestCard(CCVideoModel)
	d, quoteID := ccPriceTable(k.Group, CCVideoModel, 1, accounts).quote(k, "3840x2160", 5, false)
	require.True(t, d.OK)
	require.NotEmpty(t, quoteID)
	require.Equal(t, "cc-sd2.5-4k", d.Plan.UpstreamModel)
	require.Equal(t, "4k", d.Plan.Resolution)
	require.InDelta(t, 3.15, d.Plan.FinalAmount, 1e-8)
}
