package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/canvasrender"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"golang.org/x/sync/singleflight"
)

const (
	forkCatalogCacheTTL          = 30 * time.Second
	forkCatalogSingleflightLimit = 15 * time.Second
)

// PublicModelCatalog is the fork-isolated, public-only standard model catalog
// backing GET /api/v1/catalog. It never includes exclusive user channels,
// per-user custom rates, composite aggregation groups, or virtual bundles.
type PublicModelCatalog struct {
	Revision     string             `json:"revision"`
	Description  string             `json:"description,omitempty"`
	Currency     string             `json:"currency"`
	USDToCNYRate float64            `json:"usd_to_cny_rate"`
	Chat         PublicCatalogChat  `json:"chat"`
	Image        PublicCatalogImage `json:"image"`
	Video        PublicCatalogVideo `json:"video"`
	TTS          PublicCatalogTTS   `json:"tts"`
	BGM          PublicCatalogBGM   `json:"bgm"`
}

type PublicCatalogChat struct {
	Models []PublicChatModel `json:"models"`
}

type PublicChatModel struct {
	ID                   string                `json:"id"`
	Label                string                `json:"label"`
	Vendor               string                `json:"vendor"`
	OfficialPricing      *PlazaOfficialPricing `json:"official_pricing,omitempty"`
	OfficialCurrency     string                `json:"official_currency,omitempty"`
	BestInputPerMillion  *float64              `json:"best_input_per_million,omitempty"`
	BestOutputPerMillion *float64              `json:"best_output_per_million,omitempty"`
	BestCurrency         string                `json:"best_currency,omitempty"`
	MinRateMultiplier    float64               `json:"min_rate_multiplier"`
	HasPayg              bool                  `json:"has_payg"`
	HasSubscription      bool                  `json:"has_subscription"`
	Channels             []PublicChatChannel   `json:"channels"`
}

type PublicChatChannel struct {
	GroupID                   int64                `json:"group_id"`
	GroupName                 string               `json:"group_name"`
	GroupDescription          string               `json:"group_description,omitempty"`
	GroupI18n                 GroupI18n            `json:"-"`
	Platform                  string               `json:"platform"`
	SubscriptionType          string               `json:"subscription_type"`
	RateMultiplier            float64              `json:"rate_multiplier"`
	DisplayCurrency           string               `json:"display_currency"`
	DisplayUSDRate            float64              `json:"display_usd_rate"`
	PeakRateEnabled           bool                 `json:"peak_rate_enabled,omitempty"`
	PeakStart                 string               `json:"peak_start,omitempty"`
	PeakEnd                   string               `json:"peak_end,omitempty"`
	PeakRateMultiplier        float64              `json:"peak_rate_multiplier,omitempty"`
	LongContextPricingEnabled bool                 `json:"long_context_pricing_enabled"`
	LongContextBasis          string               `json:"long_context_basis,omitempty"`
	EffectiveInputPerMillion  *float64             `json:"effective_input_per_million,omitempty"`
	EffectiveOutputPerMillion *float64             `json:"effective_output_per_million,omitempty"`
	Pricing                   *ChannelModelPricing `json:"pricing,omitempty"`
	TimePricing               *TimePricingSchedule `json:"time_pricing,omitempty"`
}

type PublicCatalogImage struct {
	Models []PublicImageModel `json:"models"`
}

type PublicImageModel struct {
	ID                 string                    `json:"id"`
	Label              string                    `json:"label"`
	Vendor             string                    `json:"vendor"`
	Recommended        bool                      `json:"recommended,omitempty"`
	Tags               []string                  `json:"tags,omitempty"`
	BestFor            string                    `json:"best_for,omitempty"`
	Currency           string                    `json:"currency"`
	Tiers              []PublicImagePriceTier    `json:"tiers"`
	MinPrice           *float64                  `json:"min_price,omitempty"`
	Example            *MediaPlazaExample        `json:"example,omitempty"`
	Sizes              []string                  `json:"sizes,omitempty"`
	AspectRatios       []string                  `json:"aspect_ratios,omitempty"`
	MaxReferenceImages int                       `json:"max_reference_images,omitempty"`
	Official           []MediaPlazaOfficialPrice `json:"official,omitempty"`
}

type PublicImagePriceTier struct {
	Label string  `json:"label"`
	Min   float64 `json:"min"`
	Max   float64 `json:"max"`
}

type PublicCatalogVideo struct {
	Models []PublicVideoModel `json:"models"`
}

type PublicVideoModel struct {
	ID                          string                    `json:"id"`
	Label                       string                    `json:"label"`
	Vendor                      string                    `json:"vendor"`
	Category                    string                    `json:"category,omitempty"` // digital_human for lip-sync / talking-head tiers
	Recommended                 bool                      `json:"recommended,omitempty"`
	Tags                        []string                  `json:"tags,omitempty"`
	BestFor                     string                    `json:"best_for,omitempty"`
	PricingMode                 string                    `json:"pricing_mode"` // per_second | base_plus_second | per_video
	Currency                    string                    `json:"currency"`
	Tiers                       []PublicVideoPriceTier    `json:"tiers"`
	Example                     *MediaPlazaExample        `json:"example,omitempty"`
	MinSeconds                  int                       `json:"min_seconds,omitempty"`
	MaxSeconds                  int                       `json:"max_seconds,omitempty"`
	DefaultSeconds              int                       `json:"default_seconds,omitempty"`
	Resolutions                 []string                  `json:"resolutions,omitempty"`
	SupportsAudio               bool                      `json:"supports_audio,omitempty"`
	SupportsFrames              bool                      `json:"supports_frames,omitempty"`
	SupportsSeed                bool                      `json:"supports_seed,omitempty"`
	SupportsPlateVideo          bool                      `json:"supports_plate_video,omitempty"`
	SupportsPortraitImage       bool                      `json:"supports_portrait_image,omitempty"`
	LongClipThresholdSeconds    int                       `json:"long_clip_threshold_seconds,omitempty"`
	LongClipSurchargeMultiplier float64                   `json:"long_clip_surcharge_multiplier,omitempty"`
	MaxReferenceImages          int                       `json:"max_reference_images,omitempty"`
	MaxReferenceAudios          int                       `json:"max_reference_audios,omitempty"`
	MaxReferenceVideos          int                       `json:"max_reference_videos,omitempty"`
	Official                    []MediaPlazaOfficialPrice `json:"official,omitempty"`
}

type PublicVideoPriceTier struct {
	Label          string   `json:"label"`
	PricePerSecond *float64 `json:"price_per_second,omitempty"`
	BaseSeconds    *int     `json:"base_seconds,omitempty"`
	BasePrice      *float64 `json:"base_price,omitempty"`
	StepPrice      *float64 `json:"step_price,omitempty"`
	PricePerVideo  *float64 `json:"price_per_video,omitempty"`
}

type PublicCatalogTTS struct {
	Models     []PublicTTSModel         `json:"models"`
	VoiceClone *PublicCatalogVoiceClone `json:"voice_clone,omitempty"`
}

type PublicTTSModel struct {
	ID                   string                    `json:"id"`
	Label                string                    `json:"label"`
	Vendor               string                    `json:"vendor"`
	Recommended          bool                      `json:"recommended,omitempty"`
	Tags                 []string                  `json:"tags,omitempty"`
	BestFor              string                    `json:"best_for,omitempty"`
	Currency             string                    `json:"currency"`
	PricePer10KChars     float64                   `json:"price_per_10k_chars"`
	PricePerMillionChars float64                   `json:"price_per_million_chars"`
	CharCountingRule     string                    `json:"char_counting_rule,omitempty"`
	Example              *MediaPlazaExample        `json:"example,omitempty"`
	Official             []MediaPlazaOfficialPrice `json:"official,omitempty"`
}

type PublicCatalogVoiceClone struct {
	Enabled          bool     `json:"enabled"`
	PricePerVoice    float64  `json:"price_per_voice"`
	Currency         string   `json:"currency"`
	MaxVoicesPerUser int      `json:"max_voices_per_user,omitempty"`
	SupportedModels  []string `json:"supported_models,omitempty"`
}

type PublicCatalogBGM struct {
	Models      []PublicBGMModel `json:"models"`
	PresetCount int              `json:"preset_count"`
}

type PublicBGMModel struct {
	ID                     string   `json:"id"`
	Label                  string   `json:"label"`
	Vendor                 string   `json:"vendor"`
	Recommended            bool     `json:"recommended,omitempty"`
	Tags                   []string `json:"tags,omitempty"`
	BestFor                string   `json:"best_for,omitempty"`
	Currency               string   `json:"currency"`
	PricePerTrack          float64  `json:"price_per_track"`
	SparePoolPrice         *float64 `json:"spare_pool_price,omitempty"`
	SparePoolDiscountRatio float64  `json:"spare_pool_discount_ratio,omitempty"`
}

// ForkModelCatalogService aggregates the standalone, public-only model catalog
// across Chat (LLM), Image, Video, TTS/VoiceClone, and BGM using authoritative
// Core pricing pipelines without touching upstream ModelPlazaService logic.
type ForkModelCatalogService struct {
	groupRepo      GroupRepository
	settingService *SettingService
	plazaService   *ModelPlazaService
	mediaService   *ModelPlazaMediaService
	openAIGateway  *OpenAIGatewayService
	batchImage     *BatchImagePublicService
	apiKeyService  *APIKeyService
	audioStudio    *AudioStudioService
	billingService *BillingService
	cfg            *config.Config

	cacheMu           sync.RWMutex
	cached            *PublicModelCatalog
	cachedAt          time.Time
	cachedRegistryID  string
	cachedRegistryVer int64
	cacheEpoch        uint64
	sf                singleflight.Group
}

func NewForkModelCatalogService(
	groupRepo GroupRepository,
	settingService *SettingService,
	plazaService *ModelPlazaService,
	mediaService *ModelPlazaMediaService,
	openAIGateway *OpenAIGatewayService,
	batchImage *BatchImagePublicService,
	apiKeyService *APIKeyService,
	audioStudio *AudioStudioService,
	billingService *BillingService,
	cfg *config.Config,
) *ForkModelCatalogService {
	return &ForkModelCatalogService{
		groupRepo:      groupRepo,
		settingService: settingService,
		plazaService:   plazaService,
		mediaService:   mediaService,
		openAIGateway:  openAIGateway,
		batchImage:     batchImage,
		apiKeyService:  apiKeyService,
		audioStudio:    audioStudio,
		billingService: billingService,
		cfg:            cfg,
	}
}

func (s *ForkModelCatalogService) InvalidateCache() {
	if s == nil {
		return
	}
	s.cacheMu.Lock()
	s.cacheEpoch++
	s.cached = nil
	s.cachedAt = time.Time{}
	s.cachedRegistryID, s.cachedRegistryVer = "", 0
	s.cacheMu.Unlock()
}

// Caller holds cacheMu. A rollback can reuse a revision ID with a newer pointer.
func (s *ForkModelCatalogService) catalogHitLocked(r *registrySnapshot) bool {
	return s.cached != nil && s.cachedRegistryID == r.id && s.cachedRegistryVer == r.version &&
		time.Since(s.cachedAt) < forkCatalogCacheTTL
}

// GetCatalog returns the cached public standard catalog (never user-specific).
func (s *ForkModelCatalogService) GetCatalog(ctx context.Context) (*PublicModelCatalog, error) {
	if s == nil {
		return emptyPublicCatalog(), nil
	}
	s.cacheMu.RLock()
	registry, epoch := currentRegistry(), s.cacheEpoch
	if s.catalogHitLocked(registry) {
		hit := s.cached
		s.cacheMu.RUnlock()
		return hit, nil
	}
	s.cacheMu.RUnlock()

	// A reader arriving after publication must never join the previous build.
	key := fmt.Sprintf("%s:%d:%d", registry.id, registry.version, epoch)
	v, err, _ := s.sf.Do(key, func() (any, error) {
		sfCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), forkCatalogSingleflightLimit)
		defer cancel()

		s.cacheMu.RLock()
		if s.cacheEpoch == epoch && s.catalogHitLocked(registry) {
			hit := s.cached
			s.cacheMu.RUnlock()
			return hit, nil
		}
		s.cacheMu.RUnlock()

		built, buildErr := s.buildCatalog(sfCtx)
		if buildErr != nil {
			return nil, buildErr
		}
		s.cacheMu.Lock()
		if s.cacheEpoch == epoch && currentRegistry() == registry {
			s.cached = built
			s.cachedRegistryID, s.cachedRegistryVer = registry.id, registry.version
			s.cachedAt = time.Now()
		}
		s.cacheMu.Unlock()
		return built, nil
	})
	if err != nil {
		return nil, err
	}
	res, ok := v.(*PublicModelCatalog)
	if !ok {
		return nil, fmt.Errorf("unexpected catalog payload: %T", v)
	}
	return res, nil
}

func emptyPublicCatalog() *PublicModelCatalog {
	return &PublicModelCatalog{
		Currency:     PricingCurrencyCNY,
		USDToCNYRate: 7.2,
		Chat:         PublicCatalogChat{Models: []PublicChatModel{}},
		Image:        PublicCatalogImage{Models: []PublicImageModel{}},
		Video:        PublicCatalogVideo{Models: []PublicVideoModel{}},
		TTS:          PublicCatalogTTS{Models: []PublicTTSModel{}},
		BGM:          PublicCatalogBGM{Models: []PublicBGMModel{}, PresetCount: len(canvasrender.BuiltinPresetBGMs)},
	}
}

func (s *ForkModelCatalogService) buildCatalog(ctx context.Context) (*PublicModelCatalog, error) {
	out := emptyPublicCatalog()

	currencyPolicy := PricingCurrencySettings{SettlementCurrency: PricingCurrencyCNY, USDToCNYRate: 7.2}
	if s.billingService != nil {
		currencyPolicy = s.billingService.currentCurrencyPolicy()
	}
	if currencyPolicy.SettlementCurrency != "" {
		out.Currency = currencyPolicy.SettlementCurrency
	}
	if currencyPolicy.USDToCNYRate > 0 {
		out.USDToCNYRate = currencyPolicy.USDToCNYRate
	}

	var policy MediaStudioPolicySnapshot
	var imageWallet ImageStudioWalletConfig
	var audioWallet AudioStudioWalletConfig
	var projCfg ModelPlazaMediaProjectionConfig
	if s.settingService != nil {
		rt := s.settingService.GetModelPlazaRuntime(ctx)
		out.Description = strings.TrimSpace(rt.Description)
		if p, err := s.settingService.CurrentMediaCatalogueDisplay(ctx); err == nil {
			policy = p
		} else {
			slog.Warn("fork_catalog_media_policy_failed", "error", err)
		}
		if iw, err := s.settingService.ImageStudioWalletConfig(ctx); err == nil {
			imageWallet = iw
		}
		if aw, err := s.settingService.AudioStudioWalletConfig(ctx); err == nil {
			audioWallet = aw
		} else {
			audioWallet = DefaultAudioWallet()
		}
		projCfg = s.settingService.ModelPlazaMediaProjectionConfig(ctx)
	} else {
		audioWallet = DefaultAudioWallet()
	}

	// Collect virtual bundle group IDs so bundles are strictly excluded from Chat & public groups.
	bundleGroupIDs := s.loadBundleGroupIDs(ctx)

	// Load all active groups once to discover public media groups without requiring legacy flags.
	var activeGroups []Group
	if s.groupRepo != nil {
		if list, err := s.groupRepo.ListActive(ctx); err == nil {
			activeGroups = list
		} else {
			slog.Warn("fork_catalog_list_active_groups_failed", "error", err)
		}
	}

	// Determine system Studio wallet / unified media group IDs and public pure-media group IDs.
	systemMediaGroupIDs := map[int64]string{}
	if imageWallet.GroupID > 0 {
		systemMediaGroupIDs[imageWallet.GroupID] = MediaPlazaKindImage
	}
	if s.cfg != nil && s.cfg.Gateway.VideoStudioUnifiedGroupID > 0 {
		systemMediaGroupIDs[s.cfg.Gateway.VideoStudioUnifiedGroupID] = MediaPlazaKindVideo
	}
	if audioWallet.GroupID > 0 {
		systemMediaGroupIDs[audioWallet.GroupID] = MediaPlazaKindTTS
	}

	imageGroups, videoGroups, ttsGroups := s.resolveMediaGroups(
		ctx, activeGroups, bundleGroupIDs, systemMediaGroupIDs, imageWallet, audioWallet, projCfg,
	)

	// 1. Chat (LLM): model-level split across all public non-exclusive, non-composite, non-bundle groups.
	var plazaGroups []PlazaGroup
	if s.plazaService != nil {
		if pgs, err := s.plazaService.ListGroups(ctx); err == nil {
			plazaGroups = pgs
		} else {
			slog.Warn("fork_catalog_list_plaza_groups_failed", "error", err)
		}
	}
	out.Chat.Models = buildPublicChatModels(plazaGroups, bundleGroupIDs, currencyPolicy)

	// 2. Image: Studio wallet groups + public image groups + fallback public GPT/Muse image models.
	out.Image.Models = s.buildPublicImageModels(ctx, imageGroups, plazaGroups, bundleGroupIDs, imageWallet, policy.Models, currencyPolicy)

	// 3. Video: Video Studio unified group + public video groups.
	out.Video.Models = s.buildPublicVideoModels(ctx, videoGroups, policy.Models, currencyPolicy)

	// 4. TTS & Voice Clone: Audio Studio wallet group + public TTS groups.
	out.TTS.Models, out.TTS.VoiceClone = s.buildPublicTTSAndVoiceClone(ctx, ttsGroups, audioWallet, policy.Models)

	// 5. BGM: AudioStudioService BGM providers + preset count.
	out.BGM.Models = s.buildPublicBGMModels(ctx, currencyPolicy)
	out.BGM.PresetCount = len(canvasrender.BuiltinPresetBGMs)

	out.Revision = computeMediaPlazaRevision([]any{
		out.Currency,
		out.USDToCNYRate,
		out.Description,
		len(out.Chat.Models),
		len(out.Image.Models),
		len(out.Video.Models),
		len(out.TTS.Models),
		len(out.BGM.Models),
		policy.Revision,
	})
	return out, nil
}

func (s *ForkModelCatalogService) loadBundleGroupIDs(ctx context.Context) map[int64]bool {
	out := map[int64]bool{}
	if s.apiKeyService == nil {
		return out
	}
	store := s.apiKeyService.VirtualBundles()
	if store == nil {
		return out
	}
	graph, err := store.ReadBundleGraph(ctx, 0, false)
	if err != nil {
		slog.Warn("fork_catalog_read_bundle_graph_failed", "error", err)
		return out
	}
	for gid := range graph.Bundles {
		out[gid] = true
	}
	return out
}

func (s *ForkModelCatalogService) resolveMediaGroups(
	ctx context.Context,
	activeGroups []Group,
	bundleGroupIDs map[int64]bool,
	systemMediaGroupIDs map[int64]string,
	imageWallet ImageStudioWalletConfig,
	audioWallet AudioStudioWalletConfig,
	projCfg ModelPlazaMediaProjectionConfig,
) (imageGroups []*Group, videoGroups []*Group, ttsGroups []*Group) {
	byID := make(map[int64]*Group, len(activeGroups))
	for i := range activeGroups {
		g := activeGroups[i]
		byID[g.ID] = &g
	}

	loadGroup := func(gid int64) *Group {
		if gid <= 0 {
			return nil
		}
		if g, ok := byID[gid]; ok {
			return g
		}
		if s.groupRepo == nil {
			return nil
		}
		g, err := s.groupRepo.GetByIDLite(ctx, gid)
		if err != nil || g == nil || !g.IsActive() {
			return nil
		}
		byID[gid] = g
		return g
	}

	seen := map[string]map[int64]bool{
		MediaPlazaKindImage: {},
		MediaPlazaKindVideo: {},
		MediaPlazaKindTTS:   {},
	}
	addGroup := func(kind string, g *Group) {
		if kind == MediaPlazaKindDigitalHuman {
			kind = MediaPlazaKindVideo
		}
		if g == nil || !g.IsActive() || g.IsSubscriptionType() || bundleGroupIDs[g.ID] || g.IsBundle {
			return
		}
		if seen[kind][g.ID] {
			return
		}
		seen[kind][g.ID] = true
		switch kind {
		case MediaPlazaKindImage:
			imageGroups = append(imageGroups, g)
		case MediaPlazaKindVideo:
			videoGroups = append(videoGroups, g)
		case MediaPlazaKindTTS:
			ttsGroups = append(ttsGroups, g)
		}
	}

	// Priority 1: System global Studio wallet / unified groups (authoritative for all Studio users).
	if imageWallet.GroupID > 0 {
		addGroup(MediaPlazaKindImage, loadGroup(imageWallet.GroupID))
	}
	if s.cfg != nil && s.cfg.Gateway.VideoStudioUnifiedGroupID > 0 {
		addGroup(MediaPlazaKindVideo, loadGroup(s.cfg.Gateway.VideoStudioUnifiedGroupID))
	}
	if audioWallet.GroupID > 0 {
		addGroup(MediaPlazaKindTTS, loadGroup(audioWallet.GroupID))
	}

	// Priority 2: Explicitly configured public media projection groups (excluding exclusive/composite/bundles).
	for _, gid := range projCfg.GroupIDs {
		g := loadGroup(gid)
		if g == nil || g.IsExclusive || g.Platform == PlatformComposite {
			continue
		}
		if kind := inferMediaPlazaGroupKind(s.cfg, g, imageWallet, audioWallet); kind != "" {
			addGroup(kind, g)
		}
	}

	// Priority 3: Any active, non-exclusive, non-composite pure-media groups.
	for i := range activeGroups {
		g := &activeGroups[i]
		if g.IsExclusive || g.Platform == PlatformComposite || bundleGroupIDs[g.ID] || g.IsBundle {
			continue
		}
		if _, isSystem := systemMediaGroupIDs[g.ID]; isSystem {
			continue
		}
		if kind := inferMediaPlazaGroupKind(s.cfg, g, imageWallet, audioWallet); kind != "" {
			addGroup(kind, g)
		}
	}
	return imageGroups, videoGroups, ttsGroups
}

func buildPublicChatModels(
	groups []PlazaGroup,
	bundleGroupIDs map[int64]bool,
	sitePolicy PricingCurrencySettings,
) []PublicChatModel {
	if len(groups) == 0 {
		return []PublicChatModel{}
	}

	type acc struct {
		model     PublicChatModel
		seenGroup map[int64]bool
	}
	byKey := make(map[string]*acc)
	order := make([]string, 0, 32)

	for i := range groups {
		g := &groups[i]
		// Exclude only exclusive groups, composite aggregation groups, and virtual bundles.
		// All remaining public groups split strictly by each model's own capability in isChatCatalogModel.
		if g.IsExclusive || g.Platform == PlatformComposite || bundleGroupIDs[g.ID] {
			continue
		}
		if g.SourceGroup != nil && g.SourceGroup.IsBundle {
			continue
		}
		if g.CatalogProvider == "muse" {
			continue
		}

		dispCurrency := g.DisplayCurrency
		dispRate := g.DisplayUSDRate
		if dispCurrency == "" {
			dispCurrency = sitePolicy.SettlementCurrency
			if dispCurrency == "" {
				dispCurrency = PricingCurrencyCNY
			}
			dispRate = sitePolicy.USDToCNYRate
		}
		if dispRate <= 0 {
			dispRate = 1
		}

		for j := range g.Models {
			m := &g.Models[j]
			if !isChatCatalogModel(m) {
				continue
			}

			key := strings.ToLower(strings.TrimSpace(m.Name))
			if key == "" {
				continue
			}
			entry := byKey[key]
			if entry == nil {
				vendor := inferCatalogVendor(m.Name, m.Platform)
				officialCurrency := "USD"
				if isChineseOfficialVendor(vendor) {
					officialCurrency = PricingCurrencyCNY
				}
				entry = &acc{
					model: PublicChatModel{
						ID:               m.Name,
						Label:            formatChatModelLabel(m.Name),
						Vendor:           vendor,
						OfficialPricing:  m.OfficialPricing,
						OfficialCurrency: officialCurrency,
						Channels:         []PublicChatChannel{},
					},
					seenGroup: map[int64]bool{},
				}
				byKey[key] = entry
				order = append(order, key)
			} else if entry.model.OfficialPricing == nil && m.OfficialPricing != nil {
				entry.model.OfficialPricing = m.OfficialPricing
			}

			if entry.seenGroup[g.ID] {
				continue
			}
			entry.seenGroup[g.ID] = true

			var effIn, effOut *float64
			if m.Pricing != nil {
				if m.Pricing.InputPrice != nil {
					v := computeDisplayPerMillion(*m.Pricing.InputPrice, g.RateMultiplier, dispCurrency, dispRate)
					effIn = &v
				}
				if m.Pricing.OutputPrice != nil {
					v := computeDisplayPerMillion(*m.Pricing.OutputPrice, g.RateMultiplier, dispCurrency, dispRate)
					effOut = &v
				}
			}

			ch := PublicChatChannel{
				GroupID:                   g.ID,
				GroupName:                 g.Name,
				GroupDescription:          g.Description,
				GroupI18n:                 g.I18n,
				Platform:                  g.Platform,
				SubscriptionType:          g.SubscriptionType,
				RateMultiplier:            g.RateMultiplier,
				DisplayCurrency:           dispCurrency,
				DisplayUSDRate:            dispRate,
				PeakRateEnabled:           g.PeakRateEnabled,
				PeakStart:                 g.PeakStart,
				PeakEnd:                   g.PeakEnd,
				PeakRateMultiplier:        g.PeakRateMultiplier,
				LongContextPricingEnabled: g.LongContextPricingEnabled,
				LongContextBasis:          string(m.LongContextBasis),
				EffectiveInputPerMillion:  effIn,
				EffectiveOutputPerMillion: effOut,
				Pricing:                   m.Pricing,
				TimePricing:               m.TimePricing,
			}
			entry.model.Channels = append(entry.model.Channels, ch)
		}
	}

	models := make([]PublicChatModel, 0, len(order))
	for _, key := range order {
		m := byKey[key].model
		if len(m.Channels) == 0 {
			continue
		}
		sort.SliceStable(m.Channels, func(i, j int) bool {
			// Prefer standard pay-as-you-go ahead of subscription when same rate, otherwise lowest rate first.
			a, b := m.Channels[i], m.Channels[j]
			if a.RateMultiplier != b.RateMultiplier {
				return a.RateMultiplier < b.RateMultiplier
			}
			aSub := a.SubscriptionType == SubscriptionTypeSubscription
			bSub := b.SubscriptionType == SubscriptionTypeSubscription
			if aSub != bSub {
				return !aSub
			}
			return a.GroupName < b.GroupName
		})
		m.MinRateMultiplier = m.Channels[0].RateMultiplier
		for _, ch := range m.Channels {
			if ch.SubscriptionType == SubscriptionTypeSubscription {
				m.HasSubscription = true
			} else {
				m.HasPayg = true
			}
			if ch.RateMultiplier < m.MinRateMultiplier {
				m.MinRateMultiplier = ch.RateMultiplier
			}
		}
		bestCh := m.Channels[0]
		m.BestInputPerMillion = bestCh.EffectiveInputPerMillion
		m.BestOutputPerMillion = bestCh.EffectiveOutputPerMillion
		m.BestCurrency = bestCh.DisplayCurrency
		models = append(models, m)
	}

	sort.SliceStable(models, func(i, j int) bool {
		// Sort by vendor priority, then official output price descending (flagships first), then newest name descending.
		vi, vj := chatVendorRank(models[i].Vendor), chatVendorRank(models[j].Vendor)
		if vi != vj {
			return vi < vj
		}
		pi := officialOutputPrice(models[i].OfficialPricing)
		pj := officialOutputPrice(models[j].OfficialPricing)
		if pi != pj {
			return pi > pj
		}
		return models[i].ID > models[j].ID
	})
	return models
}

func isChatCatalogModel(m *PlazaModel) bool {
	if m == nil || strings.TrimSpace(m.Name) == "" {
		return false
	}
	if m.GPTImage || m.UnitPricing != nil {
		return false
	}
	if IsGPTImageGenerationModel(m.Name) ||
		isImageGenerationModel(m.Name) ||
		isVideoCatalogModel(m.Name) ||
		IsMuseMediaModel(m.Name) ||
		IsAudioWalletTTSModel(m.Name) {
		return false
	}
	if m.Pricing != nil {
		switch m.Pricing.BillingMode {
		case BillingModeImage, BillingModeVideo:
			return false
		}
		if m.Pricing.ImageOutputPrice != nil && m.Pricing.InputPrice == nil && m.Pricing.OutputPrice == nil {
			return false
		}
	}
	return true
}

func isVideoCatalogModel(model string) bool {
	lower := strings.ToLower(strings.TrimSpace(model))
	if lower == "" {
		return false
	}
	if IsDigitalHumanVideoModel(lower) || IsCCVideoServable(lower) || strings.Contains(lower, "seedance") ||
		strings.Contains(lower, "kling") ||
		strings.Contains(lower, "minimax/h3") ||
		strings.Contains(lower, "minimax-h3") ||
		strings.HasPrefix(lower, "sora") ||
		strings.HasPrefix(lower, "veo") ||
		strings.HasSuffix(lower, "-video") ||
		strings.Contains(lower, "-video-") {
		return true
	}
	if strings.Contains(lower, "wan") && (strings.Contains(lower, "t2v") || strings.Contains(lower, "i2v") || strings.Contains(lower, "r2v") || strings.Contains(lower, "video")) {
		return true
	}
	return false
}

func computeDisplayPerMillion(usdPerToken, rate float64, currency string, usdRate float64) float64 {
	val := usdPerToken * 1_000_000 * rate
	if strings.EqualFold(currency, PricingCurrencyCNY) && usdRate > 0 {
		val *= usdRate
	}
	return math.Round(val*10000) / 10000
}

func officialOutputPrice(o *PlazaOfficialPricing) float64 {
	if o == nil || o.OutputPrice == nil {
		return -1
	}
	return *o.OutputPrice
}

func (s *ForkModelCatalogService) buildPublicImageModels(
	ctx context.Context,
	imageGroups []*Group,
	plazaGroups []PlazaGroup,
	bundleGroupIDs map[int64]bool,
	imageWallet ImageStudioWalletConfig,
	policy MediaStudioPolicy,
	sitePolicy PricingCurrencySettings,
) []PublicImageModel {
	byID := map[string]PublicImageModel{}
	order := []string{}

	addImageModel := func(m PublicImageModel) {
		key := strings.ToLower(strings.TrimSpace(m.ID))
		if key == "" || len(m.Tiers) == 0 {
			return
		}
		if _, exists := byID[key]; exists {
			return
		}
		byID[key] = m
		order = append(order, key)
	}

	// Source 1: Authoritative Image Studio / batch image groups via ModelPlazaMediaService logic.
	if s.mediaService != nil {
		for _, g := range imageGroups {
			cached, err := s.mediaService.projectImageGroup(ctx, g, imageWallet, policy)
			if err != nil {
				slog.Warn("fork_catalog_project_image_failed", "group_id", g.ID, "error", err)
				continue
			}
			rate := resolveMediaPlazaRate(g, MediaPlazaKindImage, nil).Effective
			for i := range cached {
				cm := &cached[i]
				mat := materializeMediaPlazaModel(g, MediaPlazaKindImage, cm, rate)
				tiers := make([]PublicImagePriceTier, 0, len(cm.model.Pricing.Tiers))
				var minPrice *float64
				for _, t := range cm.model.Pricing.Tiers {
					if t.Min == nil {
						continue
					}
					lo := QuantizeUsageBillingAmount(*t.Min * rate)
					hi := lo
					if t.Max != nil && *t.Max > *t.Min {
						hi = QuantizeUsageBillingAmount(*t.Max * rate)
					}
					tiers = append(tiers, PublicImagePriceTier{Label: t.Label, Min: lo, Max: hi})
					if minPrice == nil || lo < *minPrice {
						v := lo
						minPrice = &v
					}
				}
				if len(tiers) == 0 {
					continue
				}
				guide := CreativeCapabilityModel{ID: mat.ID, Provider: mat.Provider}
				enrichCapabilityModelGuide(MediaStudioImage, &guide)
				label := guide.Label
				if label == "" {
					label = formatChatModelLabel(mat.ID)
				}
				var sizes, aspectRatios []string
				var maxRef int
				if mat.Limits != nil {
					sizes = slices.Clone(mat.Limits.ImageSizes)
					maxRef = mat.Limits.MaxReferenceImages
				}
				if s.batchImage != nil {
					if caps := s.batchImage.ModelCapabilities(mat.ID); caps != nil {
						if len(caps.AspectRatios) > 0 {
							aspectRatios = slices.Clone(caps.AspectRatios)
						}
						if len(sizes) == 0 && len(caps.ImageSizes) > 0 {
							sizes = slices.Clone(caps.ImageSizes)
						}
						if maxRef == 0 {
							maxRef = caps.MaxReferenceImages
						}
					}
				}
				addImageModel(PublicImageModel{
					ID:                 mat.ID,
					Label:              label,
					Vendor:             inferCatalogVendor(mat.ID, mat.Provider),
					Recommended:        guide.Recommended,
					Tags:               guide.Tags,
					BestFor:            guide.BestFor,
					Currency:           mat.Pricing.Currency,
					Tiers:              tiers,
					MinPrice:           minPrice,
					Example:            mat.Example,
					Sizes:              sizes,
					AspectRatios:       aspectRatios,
					MaxReferenceImages: maxRef,
					Official:           mat.Official,
				})
			}
		}
	}

	// Source 2: Fallback for public non-exclusive GPT-Image / Muse image models in standard groups not already covered.
	for i := range plazaGroups {
		g := &plazaGroups[i]
		if g.IsExclusive || g.Platform == PlatformComposite || bundleGroupIDs[g.ID] {
			continue
		}
		if g.SourceGroup != nil && g.SourceGroup.IsBundle {
			continue
		}
		rate := g.RateMultiplier
		if g.ImageRateIndependent {
			rate = math.Max(0, g.ImageRateMultiplier)
		}
		dispCurrency := g.DisplayCurrency
		dispUSDRate := g.DisplayUSDRate
		if dispCurrency == "" {
			dispCurrency = sitePolicy.SettlementCurrency
			dispUSDRate = sitePolicy.USDToCNYRate
		}
		for j := range g.Models {
			m := &g.Models[j]
			isImg := m.GPTImage || (m.UnitPricing != nil && m.UnitPricing.Unit == "image") ||
				(m.Pricing != nil && m.Pricing.BillingMode == BillingModeImage)
			if !isImg {
				continue
			}
			var tiers []PublicImagePriceTier
			var minPrice *float64
			if m.UnitPricing != nil && m.UnitPricing.Unit == "image" {
				for _, q := range m.UnitPricing.Quotes {
					p := QuantizeUsageBillingAmount(q.Price * rate)
					tiers = append(tiers, PublicImagePriceTier{Label: q.Label, Min: p, Max: p})
					if minPrice == nil || p < *minPrice {
						v := p
						minPrice = &v
					}
				}
			} else if m.Pricing != nil {
				scale := rate
				if strings.EqualFold(dispCurrency, PricingCurrencyCNY) && dispUSDRate > 0 {
					scale *= dispUSDRate
				}
				for _, iv := range m.Pricing.Intervals {
					if iv.PerRequestPrice == nil {
						continue
					}
					p := QuantizeUsageBillingAmount(*iv.PerRequestPrice * scale)
					lbl := iv.TierLabel
					if lbl == "" {
						lbl = "default"
					}
					tiers = append(tiers, PublicImagePriceTier{Label: lbl, Min: p, Max: p})
					if minPrice == nil || p < *minPrice {
						v := p
						minPrice = &v
					}
				}
				if len(tiers) == 0 && m.Pricing.PerRequestPrice != nil {
					p := QuantizeUsageBillingAmount(*m.Pricing.PerRequestPrice * scale)
					tiers = append(tiers, PublicImagePriceTier{Label: "1K", Min: p, Max: p})
					minPrice = &p
				}
			}
			if len(tiers) == 0 {
				continue
			}
			guide := CreativeCapabilityModel{ID: m.Name, Provider: m.Platform}
			enrichCapabilityModelGuide(MediaStudioImage, &guide)
			label := guide.Label
			if label == "" {
				label = formatChatModelLabel(m.Name)
			}
			var ex *MediaPlazaExample
			if len(tiers) > 0 {
				ex = &MediaPlazaExample{Size: tiers[0].Label, Count: 1, Amount: tiers[0].Min, Currency: dispCurrency}
			}
			addImageModel(PublicImageModel{
				ID:          m.Name,
				Label:       label,
				Vendor:      inferCatalogVendor(m.Name, m.Platform),
				Recommended: guide.Recommended,
				Tags:        guide.Tags,
				BestFor:     guide.BestFor,
				Currency:    dispCurrency,
				Tiers:       tiers,
				MinPrice:    minPrice,
				Example:     ex,
			})
		}
	}

	out := make([]PublicImageModel, 0, len(order))
	for _, k := range order {
		out = append(out, byID[k])
	}
	sortByPriority(out, imageDefaultPriority, func(m PublicImageModel) string { return m.ID }, func(m PublicImageModel) bool { return m.Recommended })
	return out
}

func (s *ForkModelCatalogService) buildPublicVideoModels(
	ctx context.Context,
	videoGroups []*Group,
	policy MediaStudioPolicy,
	sitePolicy PricingCurrencySettings,
) []PublicVideoModel {
	if s.openAIGateway == nil || s.mediaService == nil || len(videoGroups) == 0 {
		return []PublicVideoModel{}
	}

	byID := map[string]PublicVideoModel{}
	order := []string{}

	for _, g := range videoGroups {
		if g == nil || !g.IsActive() || g.IsSubscriptionType() || !GroupAllowsImageGeneration(g) {
			continue
		}
		rate := resolveMediaPlazaRate(g, MediaPlazaKindVideo, nil).Effective
		if !finitePositiveVideoCost(rate) {
			continue
		}

		key := &APIKey{Group: g, GroupID: &g.ID}
		wallets := []videoCatalogueWallet{{key: key, factor: 1}}
		studioModels, err := s.openAIGateway.videoStudioModels(ctx, wallets)
		if err != nil {
			slog.Warn("fork_catalog_video_studio_models_failed", "group_id", g.ID, "error", err)
			continue
		}
		visible := policy.VideoCatalogue(studioModels)
		if len(visible) == 0 {
			continue
		}
		accountsByGroup, err := s.openAIGateway.videoCatalogueAccounts(ctx, wallets)
		if err != nil {
			slog.Warn("fork_catalog_video_accounts_failed", "group_id", g.ID, "error", err)
			continue
		}
		currencyPolicy := sitePolicy
		if s.openAIGateway.billingService != nil {
			currencyPolicy = s.openAIGateway.billingService.currentCurrencyPolicy()
		}

		for _, sm := range visible {
			modelKey := CanonicalDigitalHumanModel(sm.ID)
			if modelKey == "" {
				continue
			}
			if _, exists := byID[modelKey]; exists {
				continue
			}
			cm, ok := s.mediaService.buildCachedVideoModel(ctx, g, key, sm, accountsByGroup[g.ID], policy, currencyPolicy)
			if !ok {
				continue
			}
			mat := materializeMediaPlazaModel(g, MediaPlazaKindVideo, &cm, rate)

			// Compute final effective tier prices (already multiplied by public video rate!).
			effTiers := effectiveVideoTiers(g, &cm, rate, currencyPolicy)
			if len(effTiers) == 0 {
				continue
			}

			guide := CreativeCapabilityModel{ID: sm.ID, Provider: sm.Provider}
			enrichCapabilityModelGuide(MediaStudioVideo, &guide)
			label := formatCatalogVideoLabel(sm.ID, guide.Label, sm.Label)

			var minSec, maxSec, defSec, maxRefImg, maxRefAud, maxRefVid int
			var resolutions []string
			if mat.Limits != nil {
				minSec = mat.Limits.MinSeconds
				maxSec = mat.Limits.MaxSeconds
				defSec = mat.Limits.DefaultSeconds
				resolutions = slices.Clone(mat.Limits.Resolutions)
				maxRefImg = mat.Limits.MaxReferenceImages
				maxRefAud = mat.Limits.MaxReferenceAudios
				maxRefVid = mat.Limits.MaxReferenceVideos
			}
			if minSec == 0 {
				minSec = sm.MinSeconds
			}
			if maxSec == 0 {
				maxSec = sm.MaxSeconds
			}
			if defSec == 0 {
				defSec = sm.DefaultSeconds
			}

			item := PublicVideoModel{
				ID:                 sm.ID,
				Label:              label,
				Vendor:             inferCatalogVendor(sm.ID, sm.Provider),
				Recommended:        guide.Recommended,
				Tags:               guide.Tags,
				BestFor:            guide.BestFor,
				PricingMode:        mat.Pricing.Mode,
				Currency:           mat.Pricing.Currency,
				Tiers:              effTiers,
				Example:            mat.Example,
				MinSeconds:         minSec,
				MaxSeconds:         maxSec,
				DefaultSeconds:     defSec,
				Resolutions:        resolutions,
				SupportsAudio:      sm.SupportsAudio,
				SupportsFrames:     sm.SupportsFrames,
				SupportsSeed:       sm.SupportsSeed,
				MaxReferenceImages: maxRefImg,
				MaxReferenceAudios: maxRefAud,
				MaxReferenceVideos: maxRefVid,
				Official:           mat.Official,
			}
			applyDigitalHumanCatalogMetadata(&item, s.openAIGateway.cfg)
			byID[modelKey] = item
			order = append(order, modelKey)
		}
	}

	out := make([]PublicVideoModel, 0, len(order))
	for _, k := range order {
		out = append(out, byID[k])
	}
	sortVideoModels(out, currentRegistry(), func(m *PublicVideoModel) string { return m.ID })
	applyLatestSeedanceRecommendation(out, func(m *PublicVideoModel) (string, *bool, bool) {
		return m.ID, &m.Recommended, true
	})
	return out
}

func applyDigitalHumanCatalogMetadata(item *PublicVideoModel, cfg *config.Config) {
	if item == nil {
		return
	}
	spec, isDH := DigitalHumanModelSpecFor(item.ID)
	if !isDH {
		return
	}
	item.ID, item.Vendor, item.Category = spec.ID, VideoLaneDigitalHuman, VideoLaneDigitalHuman
	item.SupportsPlateVideo = spec.SupportsPlateVideo
	item.SupportsPortraitImage = spec.SupportsPortraitImage
	item.LongClipThresholdSeconds, item.LongClipSurchargeMultiplier = digitalHumanPricingParams(cfg, item.ID)
	if item.BestFor == "" {
		item.BestFor = spec.BestFor
	}
	if len(item.Tags) == 0 {
		item.Tags = slices.Clone(spec.Tags)
	}
	if !item.Recommended && spec.Recommended {
		item.Recommended = true
	}
}

func effectiveVideoTiers(g *Group, cm *cachedMediaPlazaModel, effectiveRate float64, currencyPolicy PricingCurrencySettings) []PublicVideoPriceTier {
	rawTiers := cm.model.Pricing.Tiers
	out := make([]PublicVideoPriceTier, 0, len(rawTiers))
	for _, t := range rawTiers {
		tier := PublicVideoPriceTier{Label: t.Label}
		if cm.videoIsCC {
			populated := false
			if t.PricePerSecond != nil {
				_, ps := ccAmount(*t.PricePerSecond, 1, effectiveRate)
				tier.PricePerSecond = &ps
				populated = true
			}
			if t.BasePrice != nil && t.StepPrice != nil {
				_, bp := ccAmount(*t.BasePrice, 1, effectiveRate)
				_, sp := ccAmount(*t.StepPrice, 1, effectiveRate)
				if t.BaseSeconds != nil {
					bs := *t.BaseSeconds
					tier.BaseSeconds = &bs
				}
				tier.BasePrice = &bp
				tier.StepPrice = &sp
				populated = true
			}
			if !populated {
				continue
			}
			out = append(out, tier)
			continue
		}
		switch cm.model.Pricing.Mode {
		case MediaPlazaPricingModePerSecond:
			if t.PricePerSecond == nil {
				continue
			}
			ps := QuantizeUsageBillingAmount(*t.PricePerSecond * effectiveRate)
			tier.PricePerSecond = &ps
		case MediaPlazaPricingModeBasePlusSecond:
			if t.BasePrice == nil || t.StepPrice == nil {
				continue
			}
			bp := QuantizeUsageBillingAmount(*t.BasePrice * effectiveRate)
			sp := QuantizeUsageBillingAmount(*t.StepPrice * effectiveRate)
			if t.BaseSeconds != nil {
				bs := *t.BaseSeconds
				tier.BaseSeconds = &bs
			}
			tier.BasePrice = &bp
			tier.StepPrice = &sp
		case MediaPlazaPricingModePerVideo:
			if t.PricePerVideo == nil {
				continue
			}
			var pv float64
			if cm.videoPerRequest {
				pv = QuantizeUsageBillingAmount(cm.videoPerRequestPreRate * effectiveRate)
			} else if cm.videoRawRate > 0 && cm.videoExampleSecs > 0 {
				key := &APIKey{Group: g, GroupID: &g.ID}
				pv, _ = quoteVideoTierAmount(cm.videoRawRate, cm.videoExampleSecs, effectiveRate, cm.videoConsumption, currencyPolicy, key)
			} else {
				pv = QuantizeUsageBillingAmount(*t.PricePerVideo * effectiveRate)
			}
			tier.PricePerVideo = &pv
		default:
			continue
		}
		out = append(out, tier)
	}
	return out
}

func (s *ForkModelCatalogService) buildPublicTTSAndVoiceClone(
	ctx context.Context,
	ttsGroups []*Group,
	audioWallet AudioStudioWalletConfig,
	policy MediaStudioPolicy,
) ([]PublicTTSModel, *PublicCatalogVoiceClone) {
	byID := map[string]PublicTTSModel{}
	order := []string{}

	if s.mediaService != nil {
		for _, g := range ttsGroups {
			cached, err := s.mediaService.projectTTSGroup(ctx, g, audioWallet, policy)
			if err != nil {
				slog.Warn("fork_catalog_project_tts_failed", "group_id", g.ID, "error", err)
				continue
			}
			rate := resolveMediaPlazaRate(g, MediaPlazaKindTTS, nil).Effective
			for i := range cached {
				cm := &cached[i]
				key := strings.ToLower(strings.TrimSpace(cm.model.ID))
				if key == "" {
					continue
				}
				if _, exists := byID[key]; exists {
					continue
				}
				mat := materializeMediaPlazaModel(g, MediaPlazaKindTTS, cm, rate)
				per10k := QuantizeUsageBillingAmount(cm.ttsPer10KPreRate * rate)
				var perMillion float64
				if cm.model.Pricing.PricePerMillionChars != nil {
					perMillion = QuantizeUsageBillingAmount(*cm.model.Pricing.PricePerMillionChars * rate)
				} else {
					perMillion = QuantizeUsageBillingAmount(per10k * 100)
				}
				guide := CreativeCapabilityModel{ID: mat.ID, Provider: mat.Provider}
				enrichCapabilityModelGuide(MediaStudioAudio, &guide)
				label := guide.Label
				if label == "" {
					label = formatChatModelLabel(mat.ID)
				}
				var charRule string
				if mat.Limits != nil {
					charRule = mat.Limits.CharCountingRule
				}
				byID[key] = PublicTTSModel{
					ID:                   mat.ID,
					Label:                label,
					Vendor:               inferCatalogVendor(mat.ID, mat.Provider),
					Recommended:          guide.Recommended,
					Tags:                 guide.Tags,
					BestFor:              guide.BestFor,
					Currency:             mat.Pricing.Currency,
					PricePer10KChars:     per10k,
					PricePerMillionChars: perMillion,
					CharCountingRule:     charRule,
					Example:              mat.Example,
					Official:             mat.Official,
				}
				order = append(order, key)
			}
		}
	}

	ttsModels := make([]PublicTTSModel, 0, len(order))
	for _, k := range order {
		ttsModels = append(ttsModels, byID[k])
	}
	sortByPriority(ttsModels, ttsDefaultPriority, func(m PublicTTSModel) string { return m.ID }, func(m PublicTTSModel) bool { return m.Recommended })

	// Voice clone pricing from Audio Studio wallet configuration.
	var voiceClone *PublicCatalogVoiceClone
	if audioWallet.GroupID > 0 && s.openAIGateway != nil && s.apiKeyService != nil {
		loadedGroup, pool, err := s.openAIGateway.AudioWalletPool(ctx, s.apiKeyService, audioWallet)
		if err == nil && loadedGroup != nil && len(pool) > 0 {
			ids := make([]string, 0, 4)
			for _, a := range pool {
				ids = append(ids, audioWalletModelIDs(loadedGroup, a)...)
			}
			slices.Sort(ids)
			ids = slices.Compact(ids)
			supported := []string{}
			for _, id := range ids {
				p := policy.Model(MediaStudioVoiceClone, id)
				if p.Disabled {
					continue
				}
				if matched := s.openAIGateway.AudioModelPool(ctx, loadedGroup, pool, id, MediaStudioVoiceClone); len(matched) > 0 {
					guide := CreativeCapabilityModel{ID: id, Provider: matched[0].Platform}
					enrichCapabilityModelGuide(MediaStudioVoiceClone, &guide)
					if guide.Label != "" {
						supported = append(supported, guide.Label)
					} else {
						supported = append(supported, id)
					}
				}
			}
			if len(supported) > 0 {
				cur := strings.TrimSpace(audioWallet.VoiceEnrollmentCurrency)
				if cur == "" {
					cur = PricingCurrencyCNY
				}
				voiceClone = &PublicCatalogVoiceClone{
					Enabled:          true,
					PricePerVoice:    audioWallet.VoiceEnrollmentPrice,
					Currency:         cur,
					MaxVoicesPerUser: audioWallet.MaxVoicesPerUser,
					SupportedModels:  supported,
				}
			}
		}
	}

	return ttsModels, voiceClone
}

func (s *ForkModelCatalogService) buildPublicBGMModels(ctx context.Context, sitePolicy PricingCurrencySettings) []PublicBGMModel {
	if s.audioStudio == nil || s.audioStudio.bgmRegistry == nil {
		return []PublicBGMModel{}
	}
	catalogModels := s.audioStudio.bgmCatalogModels(ctx)
	if len(catalogModels) == 0 {
		return []PublicBGMModel{}
	}
	out := make([]PublicBGMModel, 0, len(catalogModels))
	for i := range catalogModels {
		m := catalogModels[i]
		if m.Provider == kieBGMProviderID && s.audioStudio.bgmPricing != nil {
			price, cur, err := s.publicKieBGMPrice(ctx, m.ID, sitePolicy)
			if err != nil {
				continue
			}
			m.PricePerRequest = price
			m.Currency = cur
		}
		if m.PricePerRequest <= 0 {
			continue
		}
		enrichBGMModelGuide(&m)
		cur := m.Currency
		if cur == "" {
			cur = sitePolicy.SettlementCurrency
			if cur == "" {
				cur = PricingCurrencyCNY
			}
		}
		var sparePrice *float64
		if m.SparePoolDiscountRatio > 0 && m.SparePoolDiscountRatio < 1 {
			v := roundBGM(m.PricePerRequest * m.SparePoolDiscountRatio)
			sparePrice = &v
		}
		label := m.Label
		if label == "" {
			label = m.Name
		}
		if label == "" {
			label = m.ID
		}
		out = append(out, PublicBGMModel{
			ID:                     m.ID,
			Label:                  label,
			Vendor:                 inferCatalogVendor(m.ID, m.Provider),
			Recommended:            m.Recommended,
			Tags:                   m.Tags,
			BestFor:                m.BestFor,
			Currency:               cur,
			PricePerTrack:          m.PricePerRequest,
			SparePoolPrice:         sparePrice,
			SparePoolDiscountRatio: m.SparePoolDiscountRatio,
		})
	}
	sortByPriority(out, bgmDefaultPriority, func(m PublicBGMModel) string { return m.ID }, func(m PublicBGMModel) bool { return m.Recommended })
	return out
}

func (s *ForkModelCatalogService) publicKieBGMPrice(ctx context.Context, model string, sitePolicy PricingCurrencySettings) (float64, string, error) {
	p := s.audioStudio.bgmPricing
	if p == nil || p.kie == nil || p.groups == nil {
		return 0, "", ErrBGMProviderNotConfigured
	}
	accounts, err := p.kie.eligible(ctx)
	if err != nil {
		return 0, "", err
	}
	var publicGroup, fallbackGroup *Group
	for i := range accounts {
		a := &accounts[i]
		if kieUpstreamModel(a, model) == "" {
			continue
		}
		gids := append([]int64(nil), a.GroupIDs...)
		if len(gids) == 0 {
			for _, ag := range a.AccountGroups {
				gids = append(gids, ag.GroupID)
			}
		}
		for _, gid := range gids {
			g, e := p.groups.GetByID(ctx, gid)
			if errors.Is(e, ErrGroupNotFound) || g == nil || !g.IsActive() || !g.ModelAllowlist.Allows(model) {
				continue
			}
			if e != nil {
				return 0, "", e
			}
			if !g.IsExclusive {
				publicGroup = g
				break
			}
			if fallbackGroup == nil {
				fallbackGroup = g
			}
		}
		if publicGroup != nil {
			break
		}
	}
	group := publicGroup
	if group == nil {
		group = fallbackGroup
	}
	if group == nil {
		return 0, "", ErrBGMProviderNotConfigured
	}
	rate := group.RateMultiplier
	amount, currency := kieDefaultFallbackPriceUSD, "USD"
	if p.channels != nil {
		if card := p.channels.GetChannelModelPricing(ctx, group.ID, model); card != nil && card.PerRequestPrice != nil {
			amount = *card.PerRequestPrice
			currency = string(card.Currency)
		}
	}
	policy := sitePolicy
	if p.billing != nil {
		policy = p.billing.currentCurrencyPolicy()
	}
	if currency == PricingCurrencyCNY && policy.SettlementCurrency == "USD" && policy.USDToCNYRate > 0 {
		amount /= policy.USDToCNYRate
	}
	if currency != PricingCurrencyCNY && policy.SettlementCurrency == PricingCurrencyCNY && policy.USDToCNYRate > 0 {
		amount *= policy.USDToCNYRate
	}
	actual := roundBGM(amount * rate)
	if math.IsNaN(actual) || math.IsInf(actual, 0) || actual < 0 || actual > 1e6 {
		return 0, "", ErrAudioStorageUnavailable
	}
	return actual, policy.SettlementCurrency, nil
}

func sortByPriority[T any](items []T, priority []string, idFn func(T) string, recFn func(T) bool) {
	rank := make(map[string]int, len(priority))
	for idx, id := range priority {
		rank[strings.ToLower(strings.TrimSpace(id))] = idx
	}
	slices.SortStableFunc(items, func(a, b T) int {
		ida, idb := strings.ToLower(strings.TrimSpace(idFn(a))), strings.ToLower(strings.TrimSpace(idFn(b)))
		ra, oka := rank[ida]
		rb, okb := rank[idb]
		if oka && okb && ra != rb {
			return cmp.Compare(ra, rb)
		}
		if oka != okb {
			if oka {
				return -1
			}
			return 1
		}
		if recFn(a) != recFn(b) {
			if recFn(a) {
				return -1
			}
			return 1
		}
		return cmp.Compare(ida, idb)
	})
}

// inferCatalogVendor normalizes model IDs and upstream providers into clean,
// user-facing brand identifiers (never leaking internal routing platforms like
// "antigravity" or "composite").
func inferCatalogVendor(modelID, platform string) string {
	id := strings.ToLower(strings.TrimSpace(modelID))
	p := strings.ToLower(strings.TrimSpace(platform))

	switch {
	case IsDigitalHumanVideoModel(id):
		return VideoLaneDigitalHuman
	case strings.Contains(id, "claude"):
		return "anthropic"
	case strings.HasPrefix(id, "gpt-") || strings.HasPrefix(id, "o1") || strings.HasPrefix(id, "o3") || strings.HasPrefix(id, "o4") || strings.Contains(id, "chatgpt") || strings.Contains(id, "codex") || strings.Contains(id, "sora"):
		return "openai"
	case strings.Contains(id, "gemini") || strings.Contains(id, "imagen") || strings.Contains(id, "veo") || strings.Contains(id, "lyria") || strings.Contains(id, "nano-banana"):
		return "google"
	case IsCCVideoServable(id) && currentRegistry().models[id].Family != "seedance":
		if currentRegistry().models[id].Family == "happywan" {
			return "qwen"
		}
		return currentRegistry().models[id].Family
	case strings.Contains(id, "seedance") || strings.Contains(id, "seedream") || strings.Contains(id, "doubao"):
		return "bytedance"
	case strings.Contains(id, "kling"):
		return "kling"
	case strings.Contains(id, "deepseek"):
		return "deepseek"
	case strings.Contains(id, "qwen") || strings.Contains(id, "wan"):
		return "qwen"
	case strings.Contains(id, "grok"):
		return "xai"
	case strings.Contains(id, "minimax") || strings.Contains(id, "hailuo") || id == GoodPutH3Model || strings.HasPrefix(id, "minimax-"):
		return "minimax"
	case strings.Contains(id, "glm") || strings.Contains(id, "zhipu"):
		return "zhipu"
	case strings.Contains(id, "kimi") || strings.Contains(id, "moonshot"):
		return "moonshot"
	case strings.Contains(id, "hunyuan"):
		return "tencent"
	case strings.Contains(id, "suno"):
		return "suno"
	case strings.Contains(id, "muse"):
		return "muse"
	case strings.Contains(id, "mistral") || strings.Contains(id, "pixtral"):
		return "mistral"
	case strings.Contains(id, "llama"):
		return "meta"
	}

	switch p {
	case PlatformAnthropic:
		return "anthropic"
	case PlatformOpenAI:
		return "openai"
	case PlatformGemini:
		return "google"
	case PlatformGrok:
		return "xai"
	case "muse":
		return "muse"
	case "kie", "suno":
		return "suno"
	default:
		if p != "" && p != PlatformComposite && p != PlatformAntigravity && p != "opencode_go" {
			return p
		}
		return "other"
	}
}

func isChineseOfficialVendor(vendor string) bool {
	switch vendor {
	case "deepseek", "qwen", "bytedance", "kling", "minimax", "zhipu", "moonshot", "tencent":
		return true
	default:
		return false
	}
}

func chatVendorRank(vendor string) int {
	switch vendor {
	case "openai":
		return 1
	case "anthropic":
		return 2
	case "google":
		return 3
	case "deepseek":
		return 4
	case "qwen":
		return 5
	case "xai":
		return 6
	case "minimax":
		return 7
	case "zhipu":
		return 8
	case "moonshot":
		return 9
	default:
		return 99
	}
}

func formatChatModelLabel(id string) string {
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return ""
	}
	parts := strings.FieldsFunc(trimmed, func(r rune) bool {
		return r == '-' || r == '_' || r == '/'
	})
	formatted := make([]string, 0, len(parts))
	for _, part := range parts {
		lower := strings.ToLower(part)
		var out string
		switch lower {
		case "gpt":
			out = "GPT"
		case "ai", "hd", "tts", "bgm", "t2v", "i2v", "r1":
			out = strings.ToUpper(lower)
		case "pro", "max", "mini", "nano", "fast", "lite", "plus", "flash", "turbo", "opus", "sonnet", "haiku", "codex", "astra", "sol", "v3", "v4":
			out = strings.ToUpper(lower[:1]) + lower[1:]
		default:
			if len(part) > 0 && part[0] >= 'a' && part[0] <= 'z' {
				out = strings.ToUpper(part[:1]) + part[1:]
			} else {
				out = part
			}
		}
		// Join adjacent short numeric version tokens (e.g. "claude-opus-4-6" -> "Claude Opus 4.6").
		if len(formatted) > 0 && isShortVersionDigits(out) && isShortVersionDigits(formatted[len(formatted)-1]) {
			formatted[len(formatted)-1] = formatted[len(formatted)-1] + "." + out
			continue
		}
		formatted = append(formatted, out)
	}
	return strings.Join(formatted, " ")
}

func isShortVersionDigits(s string) bool {
	if len(s) == 0 || len(s) > 2 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func formatCatalogVideoLabel(id, guideLabel, studioLabel string) string {
	switch strings.ToLower(strings.TrimSpace(id)) {
	case "wan/wan2.7-t2v":
		return "通义万相 2.7 文生视频"
	case "wan/wan2.7-i2v":
		return "通义万相 2.7 图生视频"
	case "wan/wan2.7-r2v":
		return "通义万相 2.7 参考生视频"
	case "wan/wan3.0-video":
		return "通义万相 3.0"
	case "wan/wan3.0-video-prime":
		return "通义万相 3.0 Prime"
	}
	if strings.TrimSpace(guideLabel) != "" {
		return normalizeCCVideoDisplayLabel(id, guideLabel)
	}
	if strings.TrimSpace(studioLabel) != "" {
		return normalizeCCVideoDisplayLabel(id, studioLabel)
	}
	return normalizeCCVideoDisplayLabel(id, formatChatModelLabel(id))
}
