//go:build unit

package service

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type mediaPlazaTestSettingRepo struct {
	SettingRepository
	values map[string]string
}

func (r *mediaPlazaTestSettingRepo) GetValue(_ context.Context, key string) (string, error) {
	if v, ok := r.values[key]; ok {
		return v, nil
	}
	return "", ErrSettingNotFound
}

func (r *mediaPlazaTestSettingRepo) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	out := make(map[string]string, len(keys))
	for _, k := range keys {
		if v, ok := r.values[k]; ok {
			out[k] = v
		}
	}
	return out, nil
}

type mediaPlazaTestGroupRepo struct {
	GroupRepository
	groups map[int64]*Group
}

func (r *mediaPlazaTestGroupRepo) GetByID(_ context.Context, id int64) (*Group, error) {
	g, ok := r.groups[id]
	if !ok || g == nil {
		return nil, ErrGroupNotFound
	}
	clone := *g
	return &clone, nil
}

func (r *mediaPlazaTestGroupRepo) GetByIDLite(ctx context.Context, id int64) (*Group, error) {
	return r.GetByID(ctx, id)
}

func (r *mediaPlazaTestGroupRepo) ListActive(_ context.Context) ([]Group, error) {
	out := make([]Group, 0, len(r.groups))
	for _, g := range r.groups {
		if g != nil && g.IsActive() {
			out = append(out, *g)
		}
	}
	return out, nil
}

type mediaPlazaTestAccountRepo struct {
	AccountRepository
	accounts map[int64]*Account
}

func (r *mediaPlazaTestAccountRepo) GetByIDs(_ context.Context, ids []int64) ([]*Account, error) {
	out := make([]*Account, 0, len(ids))
	for _, id := range ids {
		if a, ok := r.accounts[id]; ok && a != nil {
			clone := *a
			out = append(out, &clone)
		}
	}
	return out, nil
}

func (r *mediaPlazaTestAccountRepo) ListSchedulableByGroupID(_ context.Context, groupID int64) ([]Account, error) {
	var out []Account
	for _, a := range r.accounts {
		if a != nil && a.IsSchedulable() && slices.Contains(a.GroupIDs, groupID) {
			out = append(out, *a)
		}
	}
	return out, nil
}

func (r *mediaPlazaTestAccountRepo) ListSchedulableByGroupIDAndPlatform(_ context.Context, groupID int64, platform string) ([]Account, error) {
	var out []Account
	for _, a := range r.accounts {
		if a != nil && a.IsSchedulable() && a.Platform == platform && slices.Contains(a.GroupIDs, groupID) {
			out = append(out, *a)
		}
	}
	return out, nil
}

func (r *mediaPlazaTestAccountRepo) ListSchedulableByPlatform(_ context.Context, platform string) ([]Account, error) {
	var out []Account
	for _, a := range r.accounts {
		if a != nil && a.IsSchedulable() && a.Platform == platform {
			out = append(out, *a)
		}
	}
	return out, nil
}

type mediaPlazaTestAPIKeyRepo struct {
	APIKeyRepository
	VirtualBundleStore
	graph BundleGraph
}

func (r *mediaPlazaTestAPIKeyRepo) ReadBundleGraph(_ context.Context, _ int64, _ bool) (BundleGraph, error) {
	return r.graph, nil
}

type mediaPlazaTestBatchImageRepo struct {
	BatchImageRepository
}

type mediaPlazaTestBatchImageProvider struct {
	BatchImageProvider
	name     string
	platform string
}

func (p mediaPlazaTestBatchImageProvider) Name() string { return p.name }
func (p mediaPlazaTestBatchImageProvider) SupportsAccount(a *Account) bool {
	return a != nil && a.Platform == p.platform
}

func ptrF64(v float64) *float64 { return &v }

// Regression Golden Test: Adding media groups (#45/#50/#51) and published bundles (#52)
// with zero channel_groups rows MUST NOT change ModelPlazaService.ListGroups() output by a single byte.
func TestModelPlazaListGroups_GoldenUnchangedWithMediaAndBundles(t *testing.T) {
	chatGroup := Group{
		ID: 10, Name: "chat-main", Description: "chat", Platform: PlatformAnthropic,
		Status: StatusActive, SubscriptionType: SubscriptionTypeStandard, RateMultiplier: 1.0,
	}
	ch := plazaPricedChannel(1, "ch-claude", []int64{10}, PlatformAnthropic, "claude-sonnet-4-5")

	baselineSvc := newPlazaService([]Channel{ch}, []Group{chatGroup}, nil)
	baseline, err := baselineSvc.ListGroups(t.Context())
	require.NoError(t, err)
	baselineJSON, err := json.Marshal(baseline)
	require.NoError(t, err)

	imgPrice := 0.20
	ttsPrice := 120.0
	withMediaGroups := []Group{
		chatGroup,
		{
			ID: 45, Name: "生图钱包", Platform: PlatformOpenAI, Status: StatusActive,
			SubscriptionType: SubscriptionTypeStandard, AllowImageGeneration: true, AllowBatchImageGeneration: true,
			RateMultiplier: 1.0, ImagePrice1K: &imgPrice,
			ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{"gpt-image-1"}},
		},
		{
			ID: 50, Name: "统一视频", Platform: PlatformOpenAI, Status: StatusActive,
			SubscriptionType: SubscriptionTypeStandard, AllowImageGeneration: true,
			RateMultiplier: 1.0,
			ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{CCVideoModel, CCVideoKling45Model}},
		},
		{
			ID: 51, Name: "配音钱包", Platform: PlatformComposite, Status: StatusActive,
			SubscriptionType: SubscriptionTypeStandard, RateMultiplier: 1.0,
			AudioTTSPricePerMillionChars: &ttsPrice,
			ModelAllowlist:               GroupModelAllowlist{Enabled: true, Models: []string{"qwen3-tts-flash"}},
		},
		{
			ID: 52, Name: "视频创作聚合", Platform: PlatformComposite, Status: StatusActive,
			SubscriptionType: SubscriptionTypeStandard, IsExclusive: true, RateMultiplier: 9.9,
		},
	}

	svcWithMedia := newPlazaService([]Channel{ch}, withMediaGroups, nil)
	actual, err := svcWithMedia.ListGroups(t.Context())
	require.NoError(t, err)
	actualJSON, err := json.Marshal(actual)
	require.NoError(t, err)

	require.JSONEq(t, string(baselineJSON), string(actualJSON))
	require.Equal(t, baselineJSON, actualJSON)
}

// Parity Test: Every video model's example.amount on Model Plaza MUST match
// VideoStudioModel.QuoteFor(size, seconds) at 8-decimal precision across default,
// user-override, and independent-video-rate multipliers.
func TestModelPlazaMedia_VideoExampleMatchesVideoStudioQuoteFor(t *testing.T) {
	flat720 := 0.25
	group50 := &Group{
		ID: 50, Name: "统一视频", Platform: PlatformOpenAI, Status: StatusActive,
		SubscriptionType: SubscriptionTypeStandard, AllowImageGeneration: true,
		RateMultiplier: 1.37, VideoRateMultiplier: 0.73,
		VideoPrice720P: &flat720,
		VideoModelPrices: map[string]map[string]float64{
			GoodPutWanVideoModel: {"480p": 0.22, "720p": 0.45, "1080p": 0.90},
			GoodPutH3Model:       {"720p": 0.35},
		},
		ModelAllowlist: GroupModelAllowlist{
			Enabled: true,
			Models: []string{
				CCVideoModel,
				CCVideo20Model,
				CCVideoKling45Model,
				CCVideoKling45RefModel,
				GoodPutWanVideoModel,
				GoodPutH3Model,
				MuseVideoModel,
				KlingVideoModel,
			},
		},
		ModelPricing: []ChannelModelPricing{
			{
				Platform: PlatformOpenAI, Models: []string{CCVideoModel}, BillingMode: BillingModeVideo, Currency: PricingCurrencyCNY,
				Intervals: []PricingInterval{
					{TierLabel: "480p", PerRequestPrice: ptrF64(0.36)},
					{TierLabel: "720p", PerRequestPrice: ptrF64(0.55)},
					{TierLabel: "1080p", PerRequestPrice: ptrF64(0.85)},
				},
			},
			{
				Platform: PlatformOpenAI, Models: []string{CCVideo20Model}, BillingMode: BillingModeVideo, Currency: PricingCurrencyCNY,
				Intervals: []PricingInterval{
					{TierLabel: "720p:base", PerRequestPrice: ptrF64(4.80)},
					{TierLabel: "720p:step", PerRequestPrice: ptrF64(0.80)},
				},
			},
			{
				Platform: PlatformOpenAI, Models: []string{CCVideoKling45Model}, BillingMode: BillingModeVideo, Currency: PricingCurrencyCNY,
				Intervals: []PricingInterval{
					{TierLabel: "480p", PerRequestPrice: ptrF64(0.29)},
					{TierLabel: "1080p", PerRequestPrice: ptrF64(0.81)},
				},
			},
			{
				Platform: PlatformOpenAI, Models: []string{CCVideoKling45RefModel}, BillingMode: BillingModeVideo, Currency: PricingCurrencyCNY,
				Intervals: []PricingInterval{
					{TierLabel: "480p:base", PerRequestPrice: ptrF64(5.00)},
					{TierLabel: "480p:step", PerRequestPrice: ptrF64(0.60)},
					{TierLabel: "1080p:base", PerRequestPrice: ptrF64(7.80)},
					{TierLabel: "1080p:step", PerRequestPrice: ptrF64(1.10)},
				},
			},
		},
		UpdatedAt: time.Now().UTC(),
	}

	ccAcct := &Account{
		ID: 262, GroupIDs: []int64{50}, Concurrency: 4, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Status: StatusActive, Schedulable: true,
		Credentials: map[string]any{"base_url": CCVideoOrigin, "api_key": "cc-secret"},
		Extra:       map[string]any{"openai_cc_video_supported": true},
	}
	goodPutAcct := &Account{
		ID: 263, GroupIDs: []int64{50}, Concurrency: 4, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Status: StatusActive, Schedulable: true,
		Credentials: map[string]any{
			"base_url":      "https://api.goodput.example",
			"api_key":       "gp-secret",
			"model_mapping": map[string]any{GoodPutWanVideoModel: GoodPutWanVideoModel, GoodPutH3Model: GoodPutH3Model},
		},
		Extra: map[string]any{"openai_goodput_video_supported": true},
	}
	museAcct := &Account{
		ID: 264, GroupIDs: []int64{50}, Concurrency: 4, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Status: StatusActive, Schedulable: true,
		Credentials: map[string]any{
			"base_url":      "https://api.muse.example",
			"api_key":       "muse-secret",
			"model_mapping": map[string]any{MuseVideoModel: MuseVideoModel},
		},
		Extra: map[string]any{"openai_muse_video_supported": true},
	}
	klingAcct := &Account{
		ID: 265, GroupIDs: []int64{50}, Concurrency: 4, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Status: StatusActive, Schedulable: true,
		Credentials: map[string]any{
			"base_url":      "https://api.workbuddy.example",
			"api_key":       "wb-secret",
			"model_mapping": map[string]any{KlingVideoModel: KlingVideoModel},
		},
		Extra: map[string]any{},
	}

	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			VideoStudioEnabled:         true,
			VideoStudioUnifiedGroupID:  50,
			CCVideoEnabled:             true,
			GoodPutVideoWanEnabled:     true,
			WorkBuddyVideoKlingEnabled: true,
			WorkBuddyVideoBaseURL:      "https://api.workbuddy.example",
		},
	}
	bill := NewBillingService(cfg, nil)
	bill.currencyPolicy.Store(PricingCurrencySettings{SettlementCurrency: PricingCurrencyCNY, USDToCNYRate: 7.25})
	accRepo := &mediaPlazaTestAccountRepo{accounts: map[int64]*Account{262: ccAcct, 263: goodPutAcct, 264: museAcct, 265: klingAcct}}
	groupRepo := &mediaPlazaTestGroupRepo{groups: map[int64]*Group{50: group50}}
	settingRepo := &mediaPlazaTestSettingRepo{values: map[string]string{
		modelPlazaMediaProjectionSetting: `{"enabled":true,"include_published_bundles":false}`,
	}}
	settingSvc := NewSettingService(settingRepo, cfg)
	gw := &OpenAIGatewayService{
		accountRepo:    accRepo,
		billingService: bill,
		resolver:       NewModelPricingResolver(nil, bill),
		cfg:            cfg,
	}
	mediaSvc := NewModelPlazaMediaService(groupRepo, settingSvc, gw, nil, nil, nil, bill, cfg)

	cases := []struct {
		name        string
		independent bool
		userRates   map[int64]float64
		wantEff     float64
	}{
		{name: "group_default", independent: false, userRates: nil, wantEff: 1.37},
		{name: "user_override", independent: false, userRates: map[int64]float64{50: 0.85}, wantEff: 0.85},
		{name: "independent_overrides_user", independent: true, userRates: map[int64]float64{50: 0.85}, wantEff: 0.73},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			group50.VideoRateIndependent = tc.independent
			group50.UpdatedAt = group50.UpdatedAt.Add(time.Second)
			mediaSvc.InvalidateCache()

			catalog, err := mediaSvc.Project(t.Context(), nil, false, tc.userRates)
			require.NoError(t, err)
			require.Len(t, catalog.Groups, 1)
			pg := catalog.Groups[0]
			require.Equal(t, tc.wantEff, pg.Rate.Effective)

			// Build live Video Studio models at the same effective multiplier for direct parity assertion.
			studioList, err := gw.videoStudioModels(t.Context(), []videoCatalogueWallet{{
				key:    &APIKey{Group: group50, GroupID: &group50.ID},
				factor: tc.wantEff,
			}})
			require.NoError(t, err)
			studioByID := make(map[string]VideoStudioModel, len(studioList))
			for _, sm := range studioList {
				studioByID[sm.ID] = sm
			}
			require.Len(t, pg.Models, len(studioList))

			for _, pm := range pg.Models {
				sm, ok := studioByID[pm.ID]
				require.Truef(t, ok, "missing studio model %s", pm.ID)
				require.NotNil(t, pm.Example)

				// Find canonical size matching example resolution.
				size := ""
				if IsCCVideoModel(pm.ID) {
					size = ccDefaultSize(pm.ID)
					if !slices.Contains(sm.Sizes, size) {
						size = sm.Sizes[0]
					}
				} else if spec, ok := goodPutWanSpec(pm.ID); ok {
					size = spec.defaultSize
				}
				studioAmt, quoted := sm.QuoteFor(size, pm.Example.Seconds)
				require.Truef(t, quoted, "studio QuoteFor failed for %s", pm.ID)
				require.Equal(t, sm.Currency, pm.Example.Currency)
				require.Equal(t, studioAmt, pm.Example.Amount, "model=%s res=%s sec=%d eff=%g", pm.ID, pm.Example.Resolution, pm.Example.Seconds, tc.wantEff)

				// Verify pricing mode discriminator.
				switch pm.ID {
				case CCVideo20Model, CCVideoKling45RefModel:
					require.Equal(t, MediaPlazaPricingModeBasePlusSecond, pm.Pricing.Mode)
				default:
					require.Equal(t, MediaPlazaPricingModePerSecond, pm.Pricing.Mode)
				}
			}
		})
	}
}

// Covers all 5 pricing modes (per_image, per_second, base_plus_second, per_video, per_million_chars),
// disabled policy filtering across image/video/tts, official reference prices, and bundle visibility/leaf billing.
func TestModelPlazaMedia_AllFiveModesBundlesVisibilityAndRevisionCache(t *testing.T) {
	now := time.Now().UTC()
	p1k := 0.20
	p2k := 0.40
	ttsRate := 150.0
	flatVideo := 0.30

	group45 := &Group{
		ID: 45, Name: "生图钱包", Description: "生图", Platform: PlatformOpenAI, Status: StatusActive,
		SubscriptionType: SubscriptionTypeStandard, AllowImageGeneration: true, AllowBatchImageGeneration: true,
		IsExclusive: true, RateMultiplier: 1.5, ImageRateIndependent: true, ImageRateMultiplier: 0.8,
		ImagePrice1K: &p1k, ImagePrice2K: &p2k,
		ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{"gpt-image-2", "gpt-image-2.5-flare"}},
		ModelPricing: []ChannelModelPricing{
			{
				Platform: PlatformOpenAI, Models: []string{"gpt-image-2"}, BillingMode: BillingModeImage, Currency: PricingCurrencyCNY,
				Intervals: []PricingInterval{
					{TierLabel: "1K", PerRequestPrice: ptrF64(0.25)},
					{TierLabel: "2K", PerRequestPrice: ptrF64(0.50)},
				},
			},
			{
				Platform: PlatformOpenAI, Models: []string{"gpt-image-2.5-flare"}, BillingMode: BillingModeImage, Currency: PricingCurrencyCNY,
				Intervals: []PricingInterval{{TierLabel: "1K", PerRequestPrice: ptrF64(0.35)}},
			},
		},
		UpdatedAt: now,
	}
	group50 := &Group{
		ID: 50, Name: "统一视频", Platform: PlatformOpenAI, Status: StatusActive,
		SubscriptionType: SubscriptionTypeStandard, AllowImageGeneration: true,
		RateMultiplier: 1.0, VideoPrice720P: &flatVideo,
		ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{CCVideoModel, CCVideo20Model, MuseVideoModel}},
		ModelPricing: []ChannelModelPricing{
			{
				Platform: PlatformOpenAI, Models: []string{CCVideoModel}, BillingMode: BillingModeVideo, Currency: PricingCurrencyCNY,
				Intervals: []PricingInterval{{TierLabel: "480p", PerRequestPrice: ptrF64(0.36)}},
			},
			{
				Platform: PlatformOpenAI, Models: []string{CCVideo20Model}, BillingMode: BillingModeVideo, Currency: PricingCurrencyCNY,
				Intervals: []PricingInterval{
					{TierLabel: "720p:base", PerRequestPrice: ptrF64(3.20)},
					{TierLabel: "720p:step", PerRequestPrice: ptrF64(0.80)},
				},
			},
			{
				Platform: PlatformOpenAI, Models: []string{MuseVideoModel}, BillingMode: BillingModePerRequest, Currency: PricingCurrencyCNY,
				PerRequestPrice: ptrF64(1.80),
			},
		},
		UpdatedAt: now,
	}
	group51 := &Group{
		ID: 51, Name: "配音钱包", Platform: PlatformComposite, Status: StatusActive,
		SubscriptionType: SubscriptionTypeStandard, RateMultiplier: 1.2,
		AudioTTSPricePerMillionChars: &ttsRate,
		ModelAllowlist:               GroupModelAllowlist{Enabled: true, Models: []string{"tts-1", "tts-1-hd"}},
		UpdatedAt:                    now,
	}
	group52 := &Group{
		ID: 52, Name: "视频创作聚合", Description: "聚合", Platform: PlatformComposite, Status: StatusActive,
		SubscriptionType: SubscriptionTypeStandard, IsExclusive: false, RateMultiplier: 9.99, // bundle rate MUST NOT be shown
		UpdatedAt: now,
	}
	group53Draft := &Group{
		ID: 53, Name: "草稿聚合", Platform: PlatformComposite, Status: StatusActive,
		SubscriptionType: SubscriptionTypeStandard, IsExclusive: false, RateMultiplier: 1.0,
		UpdatedAt: now,
	}

	r1, r2 := 1.0, 1.5
	imgAcct1 := &Account{
		ID: 3, GroupIDs: []int64{45}, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
		RateMultiplier: &r1,
		Credentials: map[string]any{
			"api_key":       "k1",
			"model_mapping": map[string]any{"gpt-image-2": "gpt-image-2", "gpt-image-2.5-flare": "gpt-image-2.5-flare"},
		},
	}
	imgAcct2 := &Account{
		ID: 4, GroupIDs: []int64{45}, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
		RateMultiplier: &r2,
		Credentials: map[string]any{
			"api_key":       "k2",
			"model_mapping": map[string]any{"gpt-image-2": "gpt-image-2"},
		},
	}
	ccAcct := &Account{
		ID: 262, GroupIDs: []int64{50}, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
		Credentials: map[string]any{"base_url": CCVideoOrigin, "api_key": "cc-k"},
		Extra:       map[string]any{"openai_cc_video_supported": true},
	}
	museAcct := &Account{
		ID: 264, GroupIDs: []int64{50}, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
		Credentials: map[string]any{"base_url": "https://api.muse.example", "api_key": "m-k", "model_mapping": map[string]any{MuseVideoModel: MuseVideoModel}},
		Extra:       map[string]any{"openai_muse_video_supported": true},
	}
	ttsAcct := &Account{
		ID: 300, GroupIDs: []int64{51}, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
		Credentials: map[string]any{"base_url": "https://api.openai.com/v1", "api_key": "tts-k", "model_mapping": map[string]any{"tts-1": "tts-1", "tts-1-hd": "tts-1-hd"}},
	}

	policyJSON, err := json.Marshal(MediaStudioPolicy{
		Image: map[string]MediaStudioModelPolicy{
			"gpt-image-2": {
				OfficialPrices: map[string]MediaStudioOfficialPrice{
					"1K": {Amount: 0.30, Currency: PricingCurrencyCNY, Unit: MediaStudioPerImage, SourceName: "OpenAI", SourceURL: "https://openai.com/pricing", VerifiedOn: "2026-12-01"},
				},
			},
			"gpt-image-2.5-flare": {Disabled: true},
		},
		Video: map[string]MediaStudioModelPolicy{
			CCVideoModel: {
				OfficialPrices: map[string]MediaStudioOfficialPrice{
					"480p": {Amount: 0.50, Currency: PricingCurrencyCNY, Unit: MediaStudioPerSecond, SourceName: "官方", SourceURL: "https://example.com/price", VerifiedOn: "2026-12-01"},
				},
			},
		},
		Audio: map[string]MediaStudioModelPolicy{
			"tts-1-hd": {Disabled: true},
		},
	})
	require.NoError(t, err)

	settingRepo := &mediaPlazaTestSettingRepo{values: map[string]string{
		modelPlazaMediaProjectionSetting: `{"enabled":true,"include_published_bundles":true}`,
		imageStudioWalletSetting:         `{"group_id":45,"account_ids":[3,4]}`,
		audioStudioWalletSetting:         `{"group_id":51,"account_ids":[]}`,
		mediaStudioPolicySetting:         string(policyJSON),
	}}
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			VideoStudioEnabled:        true,
			VideoStudioUnifiedGroupID: 50,
			CCVideoEnabled:            true,
		},
		BatchImage: config.BatchImageConfig{Enabled: true},
	}
	settingSvc := NewSettingService(settingRepo, cfg)
	bill := NewBillingService(cfg, nil)
	bill.currencyPolicy.Store(PricingCurrencySettings{SettlementCurrency: PricingCurrencyCNY, USDToCNYRate: 7.0})

	groupRepo := &mediaPlazaTestGroupRepo{groups: map[int64]*Group{
		45: group45, 50: group50, 51: group51, 52: group52, 53: group53Draft,
	}}
	accRepo := &mediaPlazaTestAccountRepo{accounts: map[int64]*Account{
		3: imgAcct1, 4: imgAcct2, 262: ccAcct, 264: museAcct, 300: ttsAcct,
	}}

	bundleGraph := BundleGraph{
		Enabled:  true,
		MaxDepth: 2,
		Groups: map[int64]*Group{
			45: group45, 50: group50, 51: group51, 52: group52, 53: group53Draft,
		},
		Bundles: map[int64]*VirtualBundle{
			52: {
				GroupID: 52, State: "published", Tier: "scenario_l2", Revision: 7,
				Published: []BundleRoute{
					{ID: 1, Capability: "image", Endpoint: "any", MatchType: "any", TargetID: 45, Priority: 10, Enabled: true},
					{ID: 2, Capability: "video", Endpoint: "videos", MatchType: "any", TargetID: 50, Priority: 20, Enabled: true},
					{ID: 3, Capability: "tts", Endpoint: "audio_speech", MatchType: "any", TargetID: 51, Priority: 30, Enabled: true},
				},
			},
			53: {
				GroupID: 53, State: "draft", Tier: "scenario_l2", Revision: 1,
				Draft: []BundleRoute{
					{ID: 4, Capability: "video", Endpoint: "videos", MatchType: "any", TargetID: 50, Priority: 10, Enabled: true},
				},
			},
		},
	}

	apiKeyRepo := &mediaPlazaTestAPIKeyRepo{graph: bundleGraph}
	apiKeySvc := &APIKeyService{apiKeyRepo: apiKeyRepo, groupRepo: groupRepo}
	gw := &OpenAIGatewayService{
		accountRepo:    accRepo,
		billingService: bill,
		resolver:       NewModelPricingResolver(nil, bill),
		cfg:            cfg,
	}

	registry := &BatchImageProviderRegistry{providers: map[string]BatchImageProvider{
		BatchImageProviderOpenAI: mediaPlazaTestBatchImageProvider{name: BatchImageProviderOpenAI, platform: PlatformOpenAI},
	}}
	batchImg := &BatchImagePublicService{
		Repo:             &mediaPlazaTestBatchImageRepo{},
		AccountRepo:      accRepo,
		GroupRepo:        groupRepo,
		ProviderRegistry: registry,
		Pricing:          &BatchImageModelPricingResolver{Resolver: NewModelPricingResolver(nil, bill)},
		Config:           cfg,
	}

	mediaSvc := NewModelPlazaMediaService(groupRepo, settingSvc, gw, batchImg, apiKeySvc, nil, bill, cfg)

	// 1. Anonymous view: group 45 is exclusive, but referenced by public bundle 52 => surfaced with via_bundle_only=true!
	cat, err := mediaSvc.Project(t.Context(), nil, false, nil)
	require.NoError(t, err)
	require.NotEmpty(t, cat.Revision)

	// Draft bundle 53 must be hidden; only published bundle 52 returned.
	require.Len(t, cat.Bundles, 1)
	b52 := cat.Bundles[0]
	require.Equal(t, int64(52), b52.ID)
	require.Equal(t, "leaf", b52.Billing)
	b52JSON, err := json.Marshal(b52)
	require.NoError(t, err)
	require.NotContains(t, string(b52JSON), "rate_multiplier", "bundle card must never expose bundle's own rate_multiplier")
	require.Len(t, b52.Slots, 3)

	// Disabled TTS model tts-1-hd must be excluded from bundle slot (P0 + P1 alignment).
	for _, slot := range b52.Slots {
		if slot.Capability == "tts" {
			require.Equal(t, 1, slot.ModelCount)
			require.Equal(t, []string{"tts-1"}, slot.ModelPreview)
		}
		if slot.Capability == "image" {
			require.Equal(t, 1, slot.ModelCount)
			require.Equal(t, []string{"gpt-image-2"}, slot.ModelPreview)
		}
	}

	// Verify all 3 media groups present and all 5 pricing modes represented.
	byID := map[int64]MediaPlazaGroup{}
	modesSeen := map[string]bool{}
	for _, g := range cat.Groups {
		byID[g.ID] = g
		for _, m := range g.Models {
			modesSeen[m.Pricing.Mode] = true
		}
	}
	require.True(t, modesSeen[MediaPlazaPricingModePerImage])
	require.True(t, modesSeen[MediaPlazaPricingModePerSecond])
	require.True(t, modesSeen[MediaPlazaPricingModeBasePlusSecond])
	require.True(t, modesSeen[MediaPlazaPricingModePerVideo])
	require.True(t, modesSeen[MediaPlazaPricingModePerMillionChars])

	// Group 50 Muse per_request card must emit per_video at exact 1.80 CNY (never multiplied by default seconds).
	var musePerReq *MediaPlazaModel
	for i := range byID[50].Models {
		if byID[50].Models[i].ID == MuseVideoModel {
			musePerReq = &byID[50].Models[i]
			break
		}
	}
	require.NotNil(t, musePerReq)
	require.Equal(t, MediaPlazaPricingModePerVideo, musePerReq.Pricing.Mode)
	require.Len(t, musePerReq.Pricing.Tiers, 1)
	require.NotNil(t, musePerReq.Pricing.Tiers[0].PricePerVideo)
	require.InDelta(t, 1.80, *musePerReq.Pricing.Tiers[0].PricePerVideo, 1e-9)
	require.NotNil(t, musePerReq.Example)
	require.InDelta(t, 1.80, musePerReq.Example.Amount, 1e-9)

	// Group 45 surfaced via bundle only, using leaf's independent image rate (0.8), NOT bundle's 9.99!
	g45 := byID[45]
	require.True(t, g45.ViaBundleOnly)
	require.Equal(t, 0.8, g45.Rate.Effective)
	require.NotNil(t, g45.Rate.MediaIndependent)
	require.Equal(t, 0.8, *g45.Rate.MediaIndependent)
	require.Len(t, g45.Models, 1, "disabled gpt-image-2.5-flare must be hidden")
	imgModel := g45.Models[0]
	require.Equal(t, "gpt-image-2", imgModel.ID)
	require.Len(t, imgModel.Official, 1)
	// Pre-rate tiers reflect account BillingRateMultiplier range [1.0, 1.5] on 0.25 => [0.25, 0.375].
	require.InDelta(t, 0.25, *imgModel.Pricing.Tiers[0].Min, 1e-9)
	require.InDelta(t, 0.375, *imgModel.Pricing.Tiers[0].Max, 1e-9)
	// Example reflects effective leaf rate 0.8 => [0.20, 0.30].
	require.InDelta(t, 0.20, imgModel.Example.Amount, 1e-9)
	require.NotNil(t, imgModel.Example.AmountMax)
	require.InDelta(t, 0.30, *imgModel.Example.AmountMax, 1e-9)

	// Group 51 TTS: disabled tts-1-hd filtered out, rate 1.2 applied on example.
	g51 := byID[51]
	require.False(t, g51.ViaBundleOnly)
	require.Len(t, g51.Models, 1)
	require.Equal(t, "tts-1", g51.Models[0].ID)
	require.NotNil(t, g51.Models[0].Pricing.PricePerMillionChars)
	require.NotNil(t, g51.Models[0].Pricing.DisplayPer10KChars)
	require.InDelta(t, *g51.Models[0].Pricing.DisplayPer10KChars*1.2, g51.Models[0].Example.Amount, 1e-6)

	// 2. Restricted authenticated user without grant to 45/50/51/52 sees nothing.
	restrictedCat, err := mediaSvc.Project(t.Context(), map[int64]struct{}{}, true, nil)
	require.NoError(t, err)
	require.Empty(t, restrictedCat.Groups)
	require.Empty(t, restrictedCat.Bundles)

	// 3. Authenticated user granted group 45 directly sees group 45 with via_bundle_only=false.
	grantedCat, err := mediaSvc.Project(t.Context(), map[int64]struct{}{45: {}}, true, map[int64]float64{45: 0.5})
	require.NoError(t, err)
	require.Len(t, grantedCat.Groups, 1)
	require.Equal(t, int64(45), grantedCat.Groups[0].ID)
	require.False(t, grantedCat.Groups[0].ViaBundleOnly)
	// ImageRateIndependent=true keeps 0.8 even when user rate is 0.5.
	require.Equal(t, 0.8, grantedCat.Groups[0].Rate.Effective)

	// 4. Disabling virtual bundles hides bundles AND exclusive leaf 45 for anonymous callers.
	apiKeyRepo.graph.Enabled = false
	mediaSvc.InvalidateCache()
	noBundleCat, err := mediaSvc.Project(t.Context(), nil, false, nil)
	require.NoError(t, err)
	require.Empty(t, noBundleCat.Bundles)
	require.NotEqual(t, cat.Revision, noBundleCat.Revision, "revision must change immediately on bundle flag toggle")
	for _, g := range noBundleCat.Groups {
		require.NotEqual(t, int64(45), g.ID, "exclusive group 45 must be hidden when bundles are disabled")
	}
}

type blockingAccountRepo struct {
	*mediaPlazaTestAccountRepo
	entered chan struct{}
	release chan struct{}
	calls   atomic.Int32
}

func (r *blockingAccountRepo) ListSchedulableByGroupID(ctx context.Context, groupID int64) ([]Account, error) {
	if r.calls.Add(1) == 1 {
		close(r.entered)
		select {
		case <-r.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return r.mediaPlazaTestAccountRepo.ListSchedulableByGroupID(ctx, groupID)
}

func (r *blockingAccountRepo) ListSchedulableByGroupIDAndPlatform(ctx context.Context, groupID int64, platform string) ([]Account, error) {
	if r.calls.Add(1) == 1 {
		close(r.entered)
		select {
		case <-r.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return r.mediaPlazaTestAccountRepo.ListSchedulableByGroupIDAndPlatform(ctx, groupID, platform)
}

// Regression (M8 + Concurrency): Multiple concurrent users with distinct rates must not cross-talk
// or race on shared cache structures, and canceling the first singleflight caller must not break
// a second waiter sharing the same in-flight rebuild.
func TestModelPlazaMedia_ConcurrentUsersAndSingleflightCancelIsolation(t *testing.T) {
	group50 := &Group{
		ID: 50, Name: "统一视频", Platform: PlatformOpenAI, Status: StatusActive,
		SubscriptionType: SubscriptionTypeStandard, AllowImageGeneration: true,
		RateMultiplier: 1.0,
		ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{CCVideoModel}},
		ModelPricing: []ChannelModelPricing{{
			Platform: PlatformOpenAI, Models: []string{CCVideoModel}, BillingMode: BillingModeVideo, Currency: PricingCurrencyCNY,
			Intervals: []PricingInterval{{TierLabel: "480p", PerRequestPrice: ptrF64(0.40)}},
		}},
		UpdatedAt: time.Now().UTC(),
	}
	ccAcct := &Account{
		ID: 262, GroupIDs: []int64{50}, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Status: StatusActive, Schedulable: true,
		Credentials: map[string]any{"base_url": CCVideoOrigin, "api_key": "cc-secret"},
		Extra:       map[string]any{"openai_cc_video_supported": true},
	}
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			VideoStudioEnabled:        true,
			VideoStudioUnifiedGroupID: 50,
			CCVideoEnabled:            true,
		},
	}
	bill := NewBillingService(cfg, nil)
	bill.currencyPolicy.Store(PricingCurrencySettings{SettlementCurrency: PricingCurrencyCNY, USDToCNYRate: 7.2})
	baseAccRepo := &mediaPlazaTestAccountRepo{accounts: map[int64]*Account{262: ccAcct}}
	blockRepo := &blockingAccountRepo{
		mediaPlazaTestAccountRepo: baseAccRepo,
		entered:                   make(chan struct{}),
		release:                   make(chan struct{}),
	}
	groupRepo := &mediaPlazaTestGroupRepo{groups: map[int64]*Group{50: group50}}
	settingRepo := &mediaPlazaTestSettingRepo{values: map[string]string{
		modelPlazaMediaProjectionSetting: `{"enabled":true,"include_published_bundles":false}`,
	}}
	settingSvc := NewSettingService(settingRepo, cfg)
	gw := &OpenAIGatewayService{
		accountRepo:    blockRepo,
		billingService: bill,
		resolver:       NewModelPricingResolver(nil, bill),
		cfg:            cfg,
	}
	mediaSvc := NewModelPlazaMediaService(groupRepo, settingSvc, gw, nil, nil, nil, bill, cfg)

	// Part 1 (M8): First caller enters singleflight and cancels; second caller MUST still succeed.
	ctx1, cancel1 := context.WithCancel(t.Context())
	defer cancel1()

	err1Ch := make(chan error, 1)
	go func() {
		_, err := mediaSvc.Project(ctx1, nil, false, map[int64]float64{50: 1.0})
		err1Ch <- err
	}()
	<-blockRepo.entered

	type res2 struct {
		cat *MediaPlazaCatalog
		err error
	}
	res2Ch := make(chan res2, 1)
	go func() {
		cat, err := mediaSvc.Project(t.Context(), nil, false, map[int64]float64{50: 1.5})
		res2Ch <- res2{cat: cat, err: err}
	}()

	// Give goroutine 2 a moment to join singleflight, then cancel caller 1 and release the repo.
	time.Sleep(25 * time.Millisecond)
	cancel1()
	close(blockRepo.release)

	r2 := <-res2Ch
	require.NoError(t, r2.err, "second waiter must not fail when first caller cancels")
	require.Len(t, r2.cat.Groups, 1)
	require.Equal(t, 1.5, r2.cat.Groups[0].Rate.Effective)
	<-err1Ch
	concurrentCalls := blockRepo.calls.Load()

	// Compare against a single uncontended rebuild to confirm singleflight coalesced the 2 concurrent callers into 1 rebuild.
	mediaSvc.InvalidateCache()
	_, err := mediaSvc.Project(t.Context(), nil, false, map[int64]float64{50: 1.0})
	require.NoError(t, err)
	singleRebuildCalls := blockRepo.calls.Load() - concurrentCalls
	require.Equal(t, singleRebuildCalls, concurrentCalls, "singleflight must coalesce 2 concurrent callers into 1 rebuild")

	// Part 2: Concurrent multi-user projections with distinct rates must never cross-talk.
	rates := []float64{0.5, 0.8, 1.0, 1.25, 1.75, 2.0}
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		rate := rates[i%len(rates)]
		wg.Add(1)
		go func(r float64) {
			defer wg.Done()
			cat, err := mediaSvc.Project(t.Context(), nil, false, map[int64]float64{50: r})
			require.NoError(t, err)
			require.Len(t, cat.Groups, 1)
			require.Equal(t, r, cat.Groups[0].Rate.Effective)
			require.Len(t, cat.Groups[0].Models, 1)
			require.NotNil(t, cat.Groups[0].Models[0].Example)
			want := QuantizeUsageBillingAmount(0.40 * float64(cat.Groups[0].Models[0].Example.Seconds) * r)
			require.InDelta(t, want, cat.Groups[0].Models[0].Example.Amount, 1e-8)
		}(rate)
	}
	wg.Wait()
}

// Regression (L3 + L7):
// 1. An exclusive chat leaf referenced by a public bundle must redact LeafGroupName for callers without grant.
// 2. A video group whose effective rate is <= 0 must hide its models rather than advertising $0 quotes.
func TestModelPlazaMedia_RedactsInvisibleChatLeafAndHidesZeroRateVideo(t *testing.T) {
	now := time.Now().UTC()
	secretChat := &Group{
		ID: 99, Name: "vip-secret-chat", Platform: PlatformAnthropic, Status: StatusActive,
		SubscriptionType: SubscriptionTypeStandard, IsExclusive: true, RateMultiplier: 1.0,
		ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{"claude-sonnet-4-5"}},
		UpdatedAt:      now,
	}
	videoGroup := &Group{
		ID: 50, Name: "统一视频", Platform: PlatformOpenAI, Status: StatusActive,
		SubscriptionType: SubscriptionTypeStandard, AllowImageGeneration: true,
		RateMultiplier: 1.0, VideoRateIndependent: true, VideoRateMultiplier: 0,
		ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{CCVideoModel}},
		ModelPricing: []ChannelModelPricing{{
			Platform: PlatformOpenAI, Models: []string{CCVideoModel}, BillingMode: BillingModeVideo, Currency: PricingCurrencyCNY,
			Intervals: []PricingInterval{{TierLabel: "480p", PerRequestPrice: ptrF64(0.36)}},
		}},
		UpdatedAt: now,
	}
	pubBundle := &Group{
		ID: 52, Name: "公开聚合", Platform: PlatformComposite, Status: StatusActive,
		SubscriptionType: SubscriptionTypeStandard, IsExclusive: false, RateMultiplier: 1.0,
		UpdatedAt: now,
	}
	ccAcct := &Account{
		ID: 262, GroupIDs: []int64{50}, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Status: StatusActive, Schedulable: true,
		Credentials: map[string]any{"base_url": CCVideoOrigin, "api_key": "cc-secret"},
		Extra:       map[string]any{"openai_cc_video_supported": true},
	}

	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			VideoStudioEnabled:        true,
			VideoStudioUnifiedGroupID: 50,
			CCVideoEnabled:            true,
		},
	}
	bill := NewBillingService(cfg, nil)
	bill.currencyPolicy.Store(PricingCurrencySettings{SettlementCurrency: PricingCurrencyCNY, USDToCNYRate: 7.0})
	accRepo := &mediaPlazaTestAccountRepo{accounts: map[int64]*Account{262: ccAcct}}
	groupRepo := &mediaPlazaTestGroupRepo{groups: map[int64]*Group{50: videoGroup, 52: pubBundle, 99: secretChat}}
	settingRepo := &mediaPlazaTestSettingRepo{values: map[string]string{
		modelPlazaMediaProjectionSetting: `{"enabled":true,"include_published_bundles":true}`,
	}}
	settingSvc := NewSettingService(settingRepo, cfg)
	bundleGraph := BundleGraph{
		Enabled:  true,
		MaxDepth: 2,
		Groups:   map[int64]*Group{50: videoGroup, 52: pubBundle, 99: secretChat},
		Bundles: map[int64]*VirtualBundle{
			52: {
				GroupID: 52, State: "published", Tier: "scenario_l2", Revision: 3,
				Published: []BundleRoute{
					{ID: 1, Capability: "chat", Endpoint: "messages", MatchType: "any", TargetID: 99, Priority: 10, Enabled: true},
				},
			},
		},
	}
	apiKeyRepo := &mediaPlazaTestAPIKeyRepo{graph: bundleGraph}
	apiKeySvc := &APIKeyService{apiKeyRepo: apiKeyRepo, groupRepo: groupRepo}
	gw := &OpenAIGatewayService{
		accountRepo:    accRepo,
		billingService: bill,
		resolver:       NewModelPricingResolver(nil, bill),
		cfg:            cfg,
	}
	mediaSvc := NewModelPlazaMediaService(groupRepo, settingSvc, gw, nil, apiKeySvc, nil, bill, cfg)

	// Anonymous caller: video group with 0 effective rate is hidden (L7), and exclusive chat leaf name is redacted (L3).
	anonCat, err := mediaSvc.Project(t.Context(), nil, false, nil)
	require.NoError(t, err)
	require.Empty(t, anonCat.Groups, "video group with effective rate <= 0 must not expose zero-cost models")
	require.Len(t, anonCat.Bundles, 1)
	require.Len(t, anonCat.Bundles[0].Slots, 1)
	require.Equal(t, int64(99), anonCat.Bundles[0].Slots[0].LeafGroupID)
	require.Empty(t, anonCat.Bundles[0].Slots[0].LeafGroupName, "exclusive chat leaf name must be redacted for callers without grant")

	// Granted caller with access to exclusive chat group 99 sees LeafGroupName.
	grantedCat, err := mediaSvc.Project(t.Context(), map[int64]struct{}{52: {}, 99: {}}, false, nil)
	require.NoError(t, err)
	require.Len(t, grantedCat.Bundles, 1)
	require.Equal(t, "vip-secret-chat", grantedCat.Bundles[0].Slots[0].LeafGroupName)
}

// Regression (Low #5): Calling InvalidateCache() while a singleflight rebuild is in flight
// must prevent the stale rebuild from populating s.cached/revMemoUntil.
func TestModelPlazaMedia_InvalidateDuringInFlightRebuildPreventsStaleCachePublish(t *testing.T) {
	group50 := &Group{
		ID: 50, Name: "统一视频", Platform: PlatformOpenAI, Status: StatusActive,
		SubscriptionType: SubscriptionTypeStandard, AllowImageGeneration: true,
		RateMultiplier: 1.0,
		ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{CCVideoModel}},
		ModelPricing: []ChannelModelPricing{{
			Platform: PlatformOpenAI, Models: []string{CCVideoModel}, BillingMode: BillingModeVideo, Currency: PricingCurrencyCNY,
			Intervals: []PricingInterval{{TierLabel: "480p", PerRequestPrice: ptrF64(0.40)}},
		}},
		UpdatedAt: time.Now().UTC(),
	}
	ccAcct := &Account{
		ID: 262, GroupIDs: []int64{50}, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Status: StatusActive, Schedulable: true,
		Credentials: map[string]any{"base_url": CCVideoOrigin, "api_key": "cc-secret"},
		Extra:       map[string]any{"openai_cc_video_supported": true},
	}
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			VideoStudioEnabled:        true,
			VideoStudioUnifiedGroupID: 50,
			CCVideoEnabled:            true,
		},
	}
	bill := NewBillingService(cfg, nil)
	bill.currencyPolicy.Store(PricingCurrencySettings{SettlementCurrency: PricingCurrencyCNY, USDToCNYRate: 7.2})
	blockRepo := &blockingAccountRepo{
		mediaPlazaTestAccountRepo: &mediaPlazaTestAccountRepo{accounts: map[int64]*Account{262: ccAcct}},
		entered:                   make(chan struct{}),
		release:                   make(chan struct{}),
	}
	groupRepo := &mediaPlazaTestGroupRepo{groups: map[int64]*Group{50: group50}}
	settingRepo := &mediaPlazaTestSettingRepo{values: map[string]string{
		modelPlazaMediaProjectionSetting: `{"enabled":true,"include_published_bundles":false}`,
	}}
	settingSvc := NewSettingService(settingRepo, cfg)
	gw := &OpenAIGatewayService{
		accountRepo:    blockRepo,
		billingService: bill,
		resolver:       NewModelPricingResolver(nil, bill),
		cfg:            cfg,
	}
	mediaSvc := NewModelPlazaMediaService(groupRepo, settingSvc, gw, nil, nil, nil, bill, cfg)

	done := make(chan *MediaPlazaCatalog, 1)
	go func() {
		cat, err := mediaSvc.Project(t.Context(), nil, false, nil)
		require.NoError(t, err)
		done <- cat
	}()
	<-blockRepo.entered

	// Update underlying price and invalidate while first rebuild is mid-flight.
	group50.ModelPricing[0].Intervals[0].PerRequestPrice = ptrF64(0.88)
	group50.UpdatedAt = group50.UpdatedAt.Add(time.Second)
	mediaSvc.InvalidateCache()

	close(blockRepo.release)
	<-done

	// Next call MUST observe updated 0.88 price immediately (stale rebuild did not poison cache/revMemo).
	fresh, err := mediaSvc.Project(t.Context(), nil, false, nil)
	require.NoError(t, err)
	require.Len(t, fresh.Groups, 1)
	require.Len(t, fresh.Groups[0].Models, 1)
	require.InDelta(t, 0.88, *fresh.Groups[0].Models[0].Pricing.Tiers[0].PricePerSecond, 1e-9)
}
