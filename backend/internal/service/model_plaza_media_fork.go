package service

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"golang.org/x/sync/singleflight"
)

const (
	modelPlazaMediaProjectionSetting = "model_plaza_media_projection"
	mediaPlazaCacheTTL               = 60 * time.Second
	mediaPlazaRevisionMemoTTL        = 3 * time.Second
	mediaPlazaSingleflightTimeout    = 15 * time.Second
)

const (
	MediaPlazaKindImage        = "image"
	MediaPlazaKindVideo        = "video"
	MediaPlazaKindDigitalHuman = "digital_human"
	MediaPlazaKindTTS          = "tts"

	MediaPlazaAvailabilityAvailable              = "available"
	MediaPlazaAvailabilityTemporarilyUnavailable = "temporarily_unavailable"
	MediaPlazaAvailabilityDelisted               = "delisted"

	MediaPlazaPricingModePerImage        = "per_image"
	MediaPlazaPricingModePerSecond       = "per_second"
	MediaPlazaPricingModeBasePlusSecond  = "base_plus_second"
	MediaPlazaPricingModePerVideo        = "per_video"
	MediaPlazaPricingModePerMillionChars = "per_million_chars"
)

// ModelPlazaMediaProjectionConfig controls read-only media/bundle projection on Model Plaza.
// Stored under settings.model_plaza_media_projection; disabled by default (fail-closed).
type ModelPlazaMediaProjectionConfig struct {
	Enabled                 bool    `json:"enabled"`
	GroupIDs                []int64 `json:"group_ids"`
	IncludePublishedBundles bool    `json:"include_published_bundles"`
}

func defaultModelPlazaMediaProjectionConfig() ModelPlazaMediaProjectionConfig {
	return ModelPlazaMediaProjectionConfig{
		Enabled:                 false,
		GroupIDs:                []int64{},
		IncludePublishedBundles: true,
	}
}

func (c *ModelPlazaMediaProjectionConfig) UnmarshalJSON(data []byte) error {
	type alias ModelPlazaMediaProjectionConfig
	out := alias(defaultModelPlazaMediaProjectionConfig())
	if err := json.Unmarshal(data, &out); err != nil {
		return err
	}
	*c = ModelPlazaMediaProjectionConfig(out)
	if c.GroupIDs == nil {
		c.GroupIDs = []int64{}
	}
	return nil
}

// ModelPlazaMediaProjectionConfig reads the Model Plaza media projection feature flag.
// Errors or malformed JSON fail closed with Enabled=false.
func (s *SettingService) ModelPlazaMediaProjectionConfig(ctx context.Context) ModelPlazaMediaProjectionConfig {
	cfg := defaultModelPlazaMediaProjectionConfig()
	if s == nil || s.settingRepo == nil {
		return cfg
	}
	raw, err := s.settingRepo.GetValue(ctx, modelPlazaMediaProjectionSetting)
	if err != nil || strings.TrimSpace(raw) == "" {
		return cfg
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return defaultModelPlazaMediaProjectionConfig()
	}
	return cfg
}

type MediaPlazaCatalog struct {
	Revision string             `json:"revision"`
	Groups   []MediaPlazaGroup  `json:"groups"`
	Bundles  []MediaPlazaBundle `json:"bundles"`
}

type MediaPlazaRate struct {
	Group            float64  `json:"group"`
	User             *float64 `json:"user"`
	MediaIndependent *float64 `json:"media_independent"`
	Effective        float64  `json:"effective"`
}

type MediaPlazaGroup struct {
	ID            int64             `json:"id"`
	Name          string            `json:"name"`
	Description   string            `json:"description"`
	I18n          GroupI18n         `json:"-"`
	Kind          string            `json:"kind"` // image | video | tts
	IsExclusive   bool              `json:"is_exclusive"`
	ViaBundleOnly bool              `json:"via_bundle_only"`
	Rate          MediaPlazaRate    `json:"rate"`
	Models        []MediaPlazaModel `json:"models"`
}

type MediaPlazaPricingTier struct {
	Label          string   `json:"label"`
	Min            *float64 `json:"min,omitempty"`
	Max            *float64 `json:"max,omitempty"`
	PricePerSecond *float64 `json:"price_per_second,omitempty"`
	BaseSeconds    *int     `json:"base_seconds,omitempty"`
	BasePrice      *float64 `json:"base_price,omitempty"`
	StepPrice      *float64 `json:"step_price,omitempty"`
	PricePerVideo  *float64 `json:"price_per_video,omitempty"`
}

type MediaPlazaPricing struct {
	LongClipThresholdSeconds    int                     `json:"long_clip_threshold_seconds,omitempty"`
	LongClipSurchargeMultiplier float64                 `json:"long_clip_surcharge_multiplier,omitempty"`
	Mode                        string                  `json:"mode"`
	Currency                    string                  `json:"currency"`
	Tiers                       []MediaPlazaPricingTier `json:"tiers,omitempty"`
	PricePerMillionChars        *float64                `json:"price_per_million_chars,omitempty"`
	DisplayPer10KChars          *float64                `json:"display_per_10k_chars,omitempty"`
}

type MediaPlazaExample struct {
	Resolution string   `json:"resolution,omitempty"`
	Seconds    int      `json:"seconds,omitempty"`
	Size       string   `json:"size,omitempty"`
	Count      int      `json:"count,omitempty"`
	Chars      int      `json:"chars,omitempty"`
	Amount     float64  `json:"amount"`
	AmountMax  *float64 `json:"amount_max,omitempty"`
	Currency   string   `json:"currency"`
}

type MediaPlazaLimits struct {
	MinSeconds            int      `json:"min_seconds,omitempty"`
	MaxSeconds            int      `json:"max_seconds,omitempty"`
	DefaultSeconds        int      `json:"default_seconds,omitempty"`
	Resolutions           []string `json:"resolutions,omitempty"`
	Sizes                 []string `json:"sizes,omitempty"`
	DefaultSize           string   `json:"default_size,omitempty"`
	CropModes             []string `json:"crop_modes,omitempty"`
	SupportsPlateVideo    bool     `json:"supports_plate_video,omitempty"`
	SupportsPortraitImage bool     `json:"supports_portrait_image,omitempty"`
	ImageSizes            []string `json:"image_sizes,omitempty"`
	MaxReferenceImages    int      `json:"max_reference_images,omitempty"`
	MaxReferenceAudios    int      `json:"max_reference_audios,omitempty"`
	MaxReferenceVideos    int      `json:"max_reference_videos,omitempty"`
	CharCountingRule      string   `json:"char_counting_rule,omitempty"`
}

type MediaPlazaOfficialPrice struct {
	Tier       string  `json:"tier"`
	Amount     float64 `json:"amount"`
	Currency   string  `json:"currency"`
	Unit       string  `json:"unit"`
	SourceName string  `json:"source_name"`
	SourceURL  string  `json:"source_url"`
	VerifiedOn string  `json:"verified_on"`
}

type MediaPlazaModel struct {
	Availability     string                    `json:"availability,omitempty"`
	ReplacementModel string                    `json:"replacement_model,omitempty"`
	DelistedAt       string                    `json:"delisted_at,omitempty"`
	PlazaNoticeUntil string                    `json:"plaza_notice_until,omitempty"`
	ID               string                    `json:"id"`
	Label            string                    `json:"label"`
	Provider         string                    `json:"provider"`
	Recommended      bool                      `json:"recommended,omitempty"`
	Tags             []string                  `json:"tags,omitempty"`
	BestFor          string                    `json:"best_for,omitempty"`
	Pricing          MediaPlazaPricing         `json:"pricing"`
	Example          *MediaPlazaExample        `json:"example,omitempty"`
	Limits           *MediaPlazaLimits         `json:"limits,omitempty"`
	Official         []MediaPlazaOfficialPrice `json:"official,omitempty"`
}

type MediaPlazaBundleSlot struct {
	Capability    string   `json:"capability"`
	Endpoint      string   `json:"endpoint"`
	Match         string   `json:"match"`
	Pattern       string   `json:"pattern,omitempty"`
	LeafGroupID   int64    `json:"leaf_group_id"`
	LeafGroupName string   `json:"leaf_group_name,omitempty"`
	LeafKind      string   `json:"leaf_kind"`
	ModelCount    int      `json:"model_count"`
	ModelPreview  []string `json:"model_preview"`
}

type MediaPlazaBundle struct {
	ID          int64                  `json:"id"`
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	I18n        GroupI18n              `json:"-"`
	Tier        string                 `json:"tier"`
	IsExclusive bool                   `json:"is_exclusive"`
	Revision    int64                  `json:"revision"`
	Billing     string                 `json:"billing"` // always "leaf"
	Slots       []MediaPlazaBundleSlot `json:"slots"`
}

// cachedMediaPlazaModel preserves pre-rate pricing inputs so per-user effective
// multipliers can compute exact 8-decimal example quotes without re-querying DB.
type cachedMediaPlazaModel struct {
	model MediaPlazaModel

	// Video parity metadata (only set for video models).
	videoIsCC              bool
	videoBasePlusStep      bool
	videoPerRequest        bool
	videoPerRequestPreRate float64
	videoBaseSeconds       int
	videoBasePrice         float64
	videoStepPrice         float64
	videoPerSecond         float64
	videoRawRate           float64
	videoConsumption       float64
	videoPolicy            PricingCurrencySettings
	videoExampleRes        string
	videoExampleSecs       int

	// Image example metadata.
	imageExampleSize string
	imageMinPreRate  float64
	imageMaxPreRate  float64

	// TTS example metadata (exact quote for 10,000 chars at rate=1).
	ttsPer10KPreRate float64
}

type cachedMediaPlazaGroup struct {
	group  *Group
	kind   string
	models []cachedMediaPlazaModel
}

type cachedMediaPlazaBase struct {
	revision   string
	expiresAt  time.Time
	policy     MediaStudioPolicySnapshot
	groupsByID map[int64]*cachedMediaPlazaGroup
	groupOrder []int64
	graph      BundleGraph
	hasGraph   bool
	chatModels map[int64][]string
}

// ModelPlazaMediaService projects read-only media groups and published bundles for Model Plaza.
// It deliberately does not touch ModelPlazaService.ListGroups() to keep Playground, Audio Studio,
// and Canvas Director isolated from media and bundle groups.
type ModelPlazaMediaService struct {
	groupRepo      GroupRepository
	settingService *SettingService
	openAIGateway  *OpenAIGatewayService
	batchImage     *BatchImagePublicService
	apiKeyService  *APIKeyService
	plazaService   *ModelPlazaService
	billingService *BillingService
	cfg            *config.Config

	cacheMu      sync.RWMutex
	cached       *cachedMediaPlazaBase
	cacheEpoch   uint64
	revMemoUntil time.Time
	revMemoKey   string
	sf           singleflight.Group
}

// InvalidateCache clears the short-lived revision memo and cached base projection
// (invoked by MediaPublishService after a database commit so updates appear immediately).
func (s *ModelPlazaMediaService) InvalidateCache() {
	if s == nil {
		return
	}
	s.cacheMu.Lock()
	s.cacheEpoch++
	s.cached = nil
	s.revMemoUntil = time.Time{}
	s.revMemoKey = ""
	s.cacheMu.Unlock()
}

func NewModelPlazaMediaService(
	groupRepo GroupRepository,
	settingService *SettingService,
	openAIGateway *OpenAIGatewayService,
	batchImage *BatchImagePublicService,
	apiKeyService *APIKeyService,
	plazaService *ModelPlazaService,
	billingService *BillingService,
	cfg *config.Config,
) *ModelPlazaMediaService {
	return &ModelPlazaMediaService{
		groupRepo:      groupRepo,
		settingService: settingService,
		openAIGateway:  openAIGateway,
		batchImage:     batchImage,
		apiKeyService:  apiKeyService,
		plazaService:   plazaService,
		billingService: billingService,
		cfg:            cfg,
	}
}

// Project computes the user-scoped Model Plaza media & bundle projection.
// allowedGroups == nil represents an anonymous caller.
func (s *ModelPlazaMediaService) Project(
	ctx context.Context,
	allowedGroups map[int64]struct{},
	restrictPublicGroups bool,
	userRates map[int64]float64,
) (*MediaPlazaCatalog, error) {
	if s == nil || s.settingService == nil || s.groupRepo == nil {
		return &MediaPlazaCatalog{Groups: []MediaPlazaGroup{}, Bundles: []MediaPlazaBundle{}}, nil
	}
	projCfg := s.settingService.ModelPlazaMediaProjectionConfig(ctx)
	base, err := s.loadBaseCatalog(ctx, projCfg)
	if err != nil {
		return nil, err
	}

	directVisible := make(map[int64]bool, len(base.groupOrder))
	for _, gid := range base.groupOrder {
		cg := base.groupsByID[gid]
		if cg == nil || cg.group == nil {
			continue
		}
		if plazaGroupVisible(cg.group.ID, cg.group.IsExclusive, allowedGroups, restrictPublicGroups) {
			directVisible[gid] = true
		}
	}

	bundles, bundleLeafMediaIDs := s.projectVisibleBundles(base, projCfg, allowedGroups, restrictPublicGroups)

	outGroups := make([]MediaPlazaGroup, 0, len(base.groupOrder))
	seen := make(map[int64]struct{}, len(base.groupOrder))
	appendGroup := func(gid int64, viaBundleOnly bool) {
		if _, dup := seen[gid]; dup {
			return
		}
		cg := base.groupsByID[gid]
		if cg == nil || cg.group == nil || len(cg.models) == 0 {
			return
		}
		if cg.kind == MediaPlazaKindVideo {
			var regular, dh []cachedMediaPlazaModel
			for _, cm := range cg.models {
				if IsDigitalHumanVideoModel(cm.model.ID) {
					dh = append(dh, cm)
				} else {
					regular = append(regular, cm)
				}
			}
			if len(dh) > 0 {
				seen[gid] = struct{}{}
				if len(regular) > 0 {
					regMat := materializeMediaPlazaGroup(&cachedMediaPlazaGroup{group: cg.group, kind: MediaPlazaKindVideo, models: regular}, viaBundleOnly, userRates)
					if len(regMat.Models) > 0 {
						outGroups = append(outGroups, regMat)
					}
				}
				dhGroupCopy := *cg.group
				if len(regular) > 0 {
					dhGroupCopy.Name = "数字人 / 口播对口型"
					dhGroupCopy.Description = "支持视频底片或单张人像，按驱动音频向上取整秒数计费（5–180 秒）"
				}
				dhMat := materializeMediaPlazaGroup(&cachedMediaPlazaGroup{group: &dhGroupCopy, kind: MediaPlazaKindDigitalHuman, models: dh}, viaBundleOnly, userRates)
				if len(dhMat.Models) > 0 {
					outGroups = append(outGroups, dhMat)
				}
				return
			}
		}
		mat := materializeMediaPlazaGroup(cg, viaBundleOnly, userRates)
		if len(mat.Models) == 0 {
			return
		}
		seen[gid] = struct{}{}
		outGroups = append(outGroups, mat)
	}

	for _, gid := range base.groupOrder {
		if directVisible[gid] {
			appendGroup(gid, false)
		}
	}
	// Append any exclusive/restricted media leaf groups surfaced exclusively via visible bundles.
	extraLeafIDs := make([]int64, 0, len(bundleLeafMediaIDs))
	for gid := range bundleLeafMediaIDs {
		if !directVisible[gid] {
			extraLeafIDs = append(extraLeafIDs, gid)
		}
	}
	slices.Sort(extraLeafIDs)
	for _, gid := range extraLeafIDs {
		appendGroup(gid, true)
	}

	return &MediaPlazaCatalog{
		Revision: base.revision,
		Groups:   outGroups,
		Bundles:  bundles,
	}, nil
}

func plazaGroupVisible(groupID int64, isExclusive bool, allowedGroups map[int64]struct{}, restrictPublicGroups bool) bool {
	if isExclusive || (restrictPublicGroups && allowedGroups != nil) {
		if allowedGroups == nil {
			return false
		}
		_, ok := allowedGroups[groupID]
		return ok
	}
	return true
}

func (s *ModelPlazaMediaService) loadBaseCatalog(ctx context.Context, projCfg ModelPlazaMediaProjectionConfig) (*cachedMediaPlazaBase, error) {
	// Fence even the short revision memo: a remote pause, registry switch or
	// notice/cooldown boundary must not wait for the group/graph memo TTL.
	policy, err := s.settingService.CurrentMediaCatalogueDisplay(ctx)
	if err != nil {
		return nil, fmt.Errorf("read media studio policy: %w", err)
	}
	now := time.Now().UTC()
	registry := currentRegistry()
	videoRevision := plazaVideoRevision(registry, policy.Models, now)
	cfgKey := computeMediaPlazaRevision([]any{projCfg, policy.Revision, videoRevision})
	s.cacheMu.RLock()
	if s.cached != nil && s.revMemoKey == cfgKey && now.Before(s.revMemoUntil) && now.Before(s.cached.expiresAt) {
		hit := s.cached
		s.cacheMu.RUnlock()
		return hit, nil
	}
	s.cacheMu.RUnlock()

	imageWallet, err := s.settingService.ImageStudioWalletConfig(ctx)
	if err != nil {
		imageWallet = ImageStudioWalletConfig{}
	}
	audioWallet, err := s.settingService.AudioStudioWalletConfig(ctx)
	if err != nil {
		audioWallet = DefaultAudioWallet()
	}

	var graph BundleGraph
	var hasGraph bool
	if projCfg.IncludePublishedBundles && s.apiKeyService != nil {
		if store := s.apiKeyService.VirtualBundles(); store != nil {
			g, gErr := store.ReadBundleGraph(ctx, 0, false)
			if gErr != nil {
				return nil, fmt.Errorf("read bundle graph: %w", gErr)
			}
			graph = g
			hasGraph = true
		}
	}

	// Build explicit target group set: image wallet + unified video + audio wallet + extra settings + published bundle leaves.
	targetKinds := make(map[int64]string)
	targetOrder := make([]int64, 0, 8)
	addTarget := func(gid int64, kind string) {
		if gid <= 0 {
			return
		}
		if _, exists := targetKinds[gid]; !exists {
			targetKinds[gid] = kind
			targetOrder = append(targetOrder, gid)
		} else if targetKinds[gid] == "" && kind != "" {
			targetKinds[gid] = kind
		}
	}

	if imageWallet.GroupID > 0 {
		addTarget(imageWallet.GroupID, MediaPlazaKindImage)
	}
	if s.cfg != nil && s.cfg.Gateway.VideoStudioUnifiedGroupID > 0 {
		addTarget(s.cfg.Gateway.VideoStudioUnifiedGroupID, MediaPlazaKindVideo)
	}
	if s.cfg != nil && s.cfg.DigitalHuman.Enabled && s.cfg.Gateway.DigitalHumanGroupID > 0 {
		addTarget(s.cfg.Gateway.DigitalHumanGroupID, MediaPlazaKindDigitalHuman)
	}
	if audioWallet.GroupID > 0 {
		addTarget(audioWallet.GroupID, MediaPlazaKindTTS)
	}
	for _, gid := range projCfg.GroupIDs {
		addTarget(gid, "")
	}
	if hasGraph && graph.Enabled {
		for _, b := range graph.Bundles {
			if b == nil || b.State != "published" {
				continue
			}
			for _, r := range b.Published {
				if !r.Enabled || graph.Bundles[r.TargetID] != nil {
					continue
				}
				switch r.Capability {
				case "image":
					addTarget(r.TargetID, MediaPlazaKindImage)
				case "video":
					addTarget(r.TargetID, MediaPlazaKindVideo)
				case "tts":
					addTarget(r.TargetID, MediaPlazaKindTTS)
				}
			}
		}
	}

	// Fetch target groups once to compute the revision key before checking cache.
	loadedGroups := make(map[int64]*Group, len(targetOrder))
	revInputs := make([]any, 0, 8)
	revInputs = append(revInputs, policy.Revision, imageWallet, audioWallet, projCfg, videoRevision)
	if s.cfg != nil {
		revInputs = append(revInputs, s.cfg.DigitalHuman.Enabled, s.cfg.Gateway.DigitalHumanGroupID, s.cfg.DigitalHuman.ViduEnabled, heygenReady(s.cfg.DigitalHuman))
	}
	if hasGraph {
		revInputs = append(revInputs, graph.RevisionDigest())
	}
	if s.billingService != nil {
		revInputs = append(revInputs, s.billingService.currentCurrencyPolicy())
	}

	groupRevSlice := make([]any, 0, len(targetOrder))
	for _, gid := range targetOrder {
		// M7: Use GetByIDLite to skip loadAccountCounts aggregate queries on every probe.
		g, err := s.groupRepo.GetByIDLite(ctx, gid)
		if err != nil {
			if errors.Is(err, ErrGroupNotFound) {
				continue
			}
			return nil, fmt.Errorf("load group %d: %w", gid, err)
		}
		if g == nil || !g.IsActive() || g.IsSubscriptionType() {
			continue
		}
		loadedGroups[gid] = g
		groupRevSlice = append(groupRevSlice, []any{gid, g.UpdatedAt.UTC().UnixNano(), g.IsExclusive, g.RateMultiplier, g.ImageRateIndependent, g.ImageRateMultiplier, g.VideoRateIndependent, g.VideoRateMultiplier, g.ModelAllowlist, g.ModelPricing, g.VideoModelPrices, g.ImagePrice1K, g.ImagePrice2K, g.ImagePrice4K, g.AudioTTSPricePerMillionChars})
	}
	revInputs = append(revInputs, groupRevSlice)
	revision := computeMediaPlazaRevision(revInputs)

	now = time.Now()
	s.cacheMu.RLock()
	if s.cached != nil && s.cached.revision == revision && now.Before(s.cached.expiresAt) {
		hit := s.cached
		s.cacheMu.RUnlock()
		s.cacheMu.Lock()
		if s.cached == hit {
			s.revMemoKey = cfgKey
			s.revMemoUntil = time.Now().Add(mediaPlazaRevisionMemoTTL)
		}
		s.cacheMu.Unlock()
		return hit, nil
	}
	s.cacheMu.RUnlock()

	v, err, _ := s.sf.Do(revision, func() (any, error) {
		// M8: Detach singleflight work from the first caller's cancel signal so one disconnect
		// does not fail all coalesced waiters; bound execution with an explicit timeout.
		sfCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mediaPlazaSingleflightTimeout)
		defer cancel()

		s.cacheMu.RLock()
		epoch := s.cacheEpoch
		if s.cached != nil && s.cached.revision == revision && time.Now().Before(s.cached.expiresAt) {
			hit := s.cached
			s.cacheMu.RUnlock()
			return hit, nil
		}
		s.cacheMu.RUnlock()

		base := &cachedMediaPlazaBase{
			revision:   revision,
			expiresAt:  time.Now().Add(mediaPlazaCacheTTL),
			policy:     policy,
			groupsByID: make(map[int64]*cachedMediaPlazaGroup, len(loadedGroups)),
			groupOrder: make([]int64, 0, len(targetOrder)),
			graph:      graph,
			hasGraph:   hasGraph,
			chatModels: make(map[int64][]string),
		}

		for _, gid := range targetOrder {
			g := loadedGroups[gid]
			if g == nil {
				continue
			}
			kind := targetKinds[gid]
			if kind == "" {
				kind = inferMediaPlazaGroupKind(s.cfg, g, imageWallet, audioWallet)
			}
			if kind == "" {
				continue
			}
			var models []cachedMediaPlazaModel
			var projErr error
			switch kind {
			case MediaPlazaKindVideo, MediaPlazaKindDigitalHuman:
				models, projErr = s.projectVideoGroupAt(sfCtx, g, policy.Models, registry, now)
			case MediaPlazaKindImage:
				models, projErr = s.projectImageGroup(sfCtx, g, imageWallet, policy.Models)
			case MediaPlazaKindTTS:
				models, projErr = s.projectTTSGroup(sfCtx, g, audioWallet, policy.Models)
			}
			if projErr != nil {
				return nil, fmt.Errorf("project %s group %d: %w", kind, gid, projErr)
			}
			if len(models) == 0 {
				continue
			}
			base.groupsByID[gid] = &cachedMediaPlazaGroup{
				group:  g,
				kind:   kind,
				models: models,
			}
			base.groupOrder = append(base.groupOrder, gid)
		}

		// Populate chat/general leaf group models for bundle slot previews if bundles are enabled.
		if hasGraph && graph.Enabled && s.plazaService != nil {
			if plazaGroups, lgErr := s.plazaService.ListGroups(sfCtx); lgErr == nil {
				for _, pg := range plazaGroups {
					names := make([]string, 0, len(pg.Models))
					for _, m := range pg.Models {
						names = append(names, m.Name)
					}
					slices.Sort(names)
					base.chatModels[pg.ID] = slices.Compact(names)
				}
			}
		}

		s.cacheMu.Lock()
		// Only publish into cache if InvalidateCache() was not invoked while this rebuild was in flight.
		if s.cacheEpoch == epoch {
			s.cached = base
			s.revMemoKey = cfgKey
			s.revMemoUntil = time.Now().Add(mediaPlazaRevisionMemoTTL)
		}
		s.cacheMu.Unlock()
		return base, nil
	})
	if err != nil {
		return nil, err
	}
	base, ok := v.(*cachedMediaPlazaBase)
	if !ok {
		return nil, fmt.Errorf("unexpected media plaza cache payload: %T", v)
	}
	return base, nil
}

func computeMediaPlazaRevision(inputs []any) string {
	b, _ := json.Marshal(inputs)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func inferMediaPlazaGroupKind(cfg *config.Config, g *Group, imageWallet ImageStudioWalletConfig, audioWallet AudioStudioWalletConfig) string {
	if g == nil {
		return ""
	}
	if imageWallet.GroupID > 0 && g.ID == imageWallet.GroupID {
		return MediaPlazaKindImage
	}
	if cfg != nil && g.ID > 0 && cfg.Gateway.DigitalHumanGroupID > 0 && g.ID == cfg.Gateway.DigitalHumanGroupID {
		return MediaPlazaKindDigitalHuman
	}
	if cfg != nil && g.ID > 0 && (g.ID == cfg.Gateway.VideoStudioUnifiedGroupID || g.ID == cfg.Gateway.CCVideoGroupID) {
		return MediaPlazaKindVideo
	}
	if audioWallet.GroupID > 0 && g.ID == audioWallet.GroupID {
		return MediaPlazaKindTTS
	}
	if IsDigitalHumanVideoGroup(g) {
		return MediaPlazaKindDigitalHuman
	}
	if isVideoStudioModelOnly(g) || IsUnifiedVideoGroup(g) || IsGoodPutVideoGroup(g) || IsGoodPutWanVideoGroup(g) || IsKlingVideoGroup(g) {
		return MediaPlazaKindVideo
	}
	if len(g.ModelAllowlist.Models) > 0 {
		allTTS := true
		allImage := true
		for _, m := range g.ModelAllowlist.Models {
			if !IsAudioWalletTTSModel(m) {
				allTTS = false
			}
			if _, ok := batchImageModelPlatform(m); !ok {
				allImage = false
			}
		}
		if allTTS {
			return MediaPlazaKindTTS
		}
		if allImage && (g.AllowImageGeneration || g.AllowBatchImageGeneration) {
			return MediaPlazaKindImage
		}
	}
	if g.AllowBatchImageGeneration {
		return MediaPlazaKindImage
	}
	return ""
}

// projectVideoGroupAt invokes OpenAIGatewayService.videoStudioModels at factor=1 so
// admission, limits, and tariffs stay single-sourced with Video Studio.
func (s *ModelPlazaMediaService) projectVideoGroupAt(ctx context.Context, g *Group, policy MediaStudioPolicy, registry *registrySnapshot, now time.Time) ([]cachedMediaPlazaModel, error) {
	if s.openAIGateway == nil || g == nil || !g.IsActive() || g.IsSubscriptionType() || !GroupAllowsImageGeneration(g) || IsHiAPIVideoGroup(g) {
		return nil, nil
	}
	key := &APIKey{Group: g, GroupID: &g.ID}
	wallets := []videoCatalogueWallet{{key: key, factor: 1}}
	var unavailable []CreativeUnavailableModel
	studioModels, err := s.openAIGateway.videoStudioModelsWithAvailability(ctx, wallets, &unavailable)
	if err != nil {
		return nil, err
	}
	visible := policy.VideoCatalogue(studioModels)
	accountsByGroup, err := s.openAIGateway.videoCatalogueAccounts(ctx, wallets)
	if err != nil {
		return nil, err
	}
	var currencyPolicy PricingCurrencySettings
	if s.openAIGateway.billingService != nil {
		currencyPolicy = s.openAIGateway.billingService.currentCurrencyPolicy()
	} else if s.billingService != nil {
		currencyPolicy = s.billingService.currentCurrencyPolicy()
	} else {
		currencyPolicy = PricingCurrencySettings{SettlementCurrency: PricingCurrencyCNY, USDToCNYRate: 1}
	}

	out := make([]cachedMediaPlazaModel, 0, len(visible))
	seen := map[string]bool{}
	for _, m := range visible {
		if policy.Model(MediaStudioVideo, m.ID).PlazaStatus == "hidden" || registry.models[m.ID].Status == "delisted" {
			continue
		}
		item, ok := s.buildCachedVideoModel(ctx, g, key, m, accountsByGroup[g.ID], policy, currencyPolicy)
		if ok {
			item.model.Availability = MediaPlazaAvailabilityAvailable
			seen[m.ID] = true
			out = append(out, item)
		}
	}
	ccGroup := IsCCVideoGroup(g) || IsUnifiedVideoGroup(g) || s.cfg != nil && g.ID > 0 && (g.ID == s.cfg.Gateway.CCVideoGroupID || g.ID == s.cfg.Gateway.VideoStudioUnifiedGroupID)
	// Only consume IDs from internal diagnostics, never their reason strings.
	baseline := map[string]bool{}
	for _, u := range unavailable {
		baseline[u.ID] = true
	}
	for _, id := range g.ModelAllowlist.Models {
		if IsDigitalHumanVideoModel(id) {
			id = CanonicalDigitalHumanModel(id)
		}
		p := policy.Model(MediaStudioVideo, id)
		spec, cc := registry.models[id]
		if seen[id] || spec.HybridTargetModel != "" || p.PlazaStatus == "hidden" || cc && !ccGroup || !cc && !slices.Contains(legacyVideoCatalogue[:], id) {
			continue
		}
		seen[id] = true
		if p.PlazaStatus == MediaPlazaAvailabilityDelisted || spec.Status == "delisted" {
			if item, ok := plazaDelistedVideo(registry.studioModel(id), spec, p, now); ok {
				out = append(out, item)
			}
			continue
		}
		if !cc || !spec.orderable() || p.IsPaused() || !g.ModelAllowlist.Enabled {
			continue
		}
		accounts := accountsByGroup[g.ID]
		m := registry.studioModel(id)
		item, ok := s.buildCachedVideoModel(ctx, g, key, m, accounts, policy, currencyPolicy)
		if !ok {
			// A validated, exact tariff above is historical sale evidence. An
			// unpriced model must instead have an eligible account mapping.
			if !baseline[id] && !slices.ContainsFunc(accounts, func(a VideoStudioCatalogueAccount) bool {
				return a.ID > 0 && a.HasAPIKey && a.IsSchedulable() && slices.ContainsFunc(registry.skus[id], func(sku ccSKU) bool { return registry.allowsSKU(&a.Account, id, sku.ID) })
			}) {
				continue
			}
			item.model = MediaPlazaModel{ID: id, Label: m.Label, Provider: m.Provider, Limits: plazaVideoLimits(m, m.Resolutions)}
		}
		item.model.Availability = MediaPlazaAvailabilityTemporarilyUnavailable
		out = append(out, item)
	}
	if ccGroup {
		// Approved removals are no longer in the allowlist. Append notices in
		// registry order, without granting the group any new admission rights.
		for _, spec := range registry.payload.Models {
			if seen[spec.ID] || spec.HybridTargetModel != "" || spec.Status != "delisted" {
				continue
			}
			if item, ok := plazaDelistedVideo(registry.studioModel(spec.ID), spec, policy.Model(MediaStudioVideo, spec.ID), now); ok {
				out = append(out, item)
			}
		}
	}
	sortVideoModels(out, registry, func(m *cachedMediaPlazaModel) string { return m.model.ID })
	applyLatestSeedanceRecommendation(out, func(m *cachedMediaPlazaModel) (string, *bool, bool) {
		return m.model.ID, &m.model.Recommended, m.model.Availability == MediaPlazaAvailabilityAvailable
	})
	return out, nil
}

func plazaNotice(spec ccModelSpec, p MediaStudioModelPolicy, now time.Time) (bool, *time.Time) {
	switch p.PlazaStatus {
	case "hidden":
		return false, nil
	case MediaPlazaAvailabilityDelisted:
		if p.PlazaNoticeUntil == "" {
			return true, nil
		}
		day, err := time.Parse(time.DateOnly, p.PlazaNoticeUntil)
		end := day.AddDate(0, 0, 1)
		until := end.Add(-time.Second)
		return err == nil && now.Before(end), &until
	default:
		return spec.Status == "delisted" && spec.PlazaNoticeUntil != nil && now.Before(*spec.PlazaNoticeUntil), spec.PlazaNoticeUntil
	}
}

func plazaVideoRevision(r *registrySnapshot, policy MediaStudioPolicy, now time.Time) string {
	notices := map[string]bool{}
	for id, m := range r.models {
		if m.Status == "delisted" {
			notices[id], _ = plazaNotice(m, policy.Model(MediaStudioVideo, id), now)
		}
	}
	for id, p := range policy.Video {
		if p.PlazaStatus == MediaPlazaAvailabilityDelisted {
			notices[id], _ = plazaNotice(r.models[id], p, now)
		}
	}
	snap, cooldown := currentCCVideoCatalog()
	for sku, until := range cooldown {
		if !now.Before(until) {
			delete(cooldown, sku)
		}
	}
	var synced int64
	if snap != nil {
		synced = snap.SyncedAt.UnixNano()
	}
	return computeMediaPlazaRevision([]any{r.id, r.version, notices, synced, cooldown})
}

func plazaDelistedVideo(m VideoStudioModel, spec ccModelSpec, p MediaStudioModelPolicy, now time.Time) (cachedMediaPlazaModel, bool) {
	show, until := plazaNotice(spec, p, now)
	if !show {
		return cachedMediaPlazaModel{}, false
	}
	replacement := cmp.Or(p.ReplacementModel, spec.ReplacementModel)
	if IsDigitalHumanVideoModel(replacement) {
		replacement = CanonicalDigitalHumanModel(replacement)
	}
	model := MediaPlazaModel{ID: m.ID, Label: m.Label, Provider: m.Provider, Availability: MediaPlazaAvailabilityDelisted,
		ReplacementModel: replacement, Limits: plazaVideoLimits(m, m.Resolutions)}
	if spec.DelistedAt != nil {
		model.DelistedAt = spec.DelistedAt.UTC().Format(time.RFC3339Nano)
	}
	if until != nil {
		model.PlazaNoticeUntil = until.UTC().Format(time.RFC3339Nano)
	}
	return cachedMediaPlazaModel{model: model}, true
}

func plazaVideoLimits(m VideoStudioModel, resolutions []string) *MediaPlazaLimits {
	l := &MediaPlazaLimits{
		MinSeconds:            m.MinSeconds,
		MaxSeconds:            m.MaxSeconds,
		DefaultSeconds:        m.DefaultSeconds,
		Resolutions:           resolutions,
		MaxReferenceImages:    m.MaxReferenceImages,
		MaxReferenceAudios:    m.MaxReferenceAudios,
		MaxReferenceVideos:    m.MaxReferenceVideos,
		SupportsPlateVideo:    m.SupportsPlateVideo,
		SupportsPortraitImage: m.SupportsPortraitImage,
	}
	if IsDigitalHumanVideoModel(m.ID) {
		l.Sizes = slices.Clone(m.Sizes)
		l.DefaultSize = m.DefaultSize
		l.CropModes = slices.Clone(m.CropModes)
	}
	return l
}

func (s *ModelPlazaMediaService) buildCachedVideoModel(
	ctx context.Context,
	g *Group,
	key *APIKey,
	m VideoStudioModel,
	accounts []VideoStudioCatalogueAccount,
	policy MediaStudioPolicy,
	currencyPolicy PricingCurrencySettings,
) (cachedMediaPlazaModel, bool) {
	currency := m.Currency
	if currency == "" {
		currency = PricingCurrencyCNY
	}
	official := collectMediaOfficialPrices(policy.Model(MediaStudioVideo, m.ID).OfficialPrices, mediaStudioVideoOfficialTiers(m.ID))
	resolutions := videoModelResolutions(m)
	limits := plazaVideoLimits(m, resolutions)

	if IsCCVideoModel(m.ID) {
		tariff := ccPriceTable(g, m.ID, 1, accounts)
		spec, _ := ccModelSpecFor(m.ID)
		tiers := make([]MediaPlazaPricingTier, 0, len(resolutions))
		sawPerSec, sawBasePlus := false, false
		for _, res := range resolutions {
			tier := MediaPlazaPricingTier{Label: res}
			bp := tariff.userPrices[res+":base"]
			sp := tariff.userPrices[res+":step"]
			perSec := tariff.userSecondPrice(res, false)
			hasBase := finitePositiveVideoCost(bp) && finitePositiveVideoCost(sp)
			hasSec := finitePositiveVideoCost(perSec)
			if !hasBase && !hasSec {
				continue
			}
			if hasSec {
				psVal := perSec
				tier.PricePerSecond = &psVal
				sawPerSec = true
			}
			if hasBase {
				minSec := spec.MinSeconds
				bpVal, spVal := bp, sp
				tier.BaseSeconds = &minSec
				tier.BasePrice = &bpVal
				tier.StepPrice = &spVal
				sawBasePlus = true
			}
			tiers = append(tiers, tier)
		}
		if len(tiers) == 0 {
			return cachedMediaPlazaModel{}, false
		}
		basePlus := sawBasePlus && !sawPerSec
		mode := MediaPlazaPricingModePerSecond
		if basePlus {
			mode = MediaPlazaPricingModeBasePlusSecond
		}
		exSize := ccDefaultSize(m.ID)
		if !slices.Contains(m.Sizes, exSize) && len(m.Sizes) > 0 {
			exSize = m.Sizes[0]
		}
		exRes, _ := ccCanvas(m.ID, exSize)
		if exRes == "" {
			exRes = tiers[0].Label
		}
		exSecs := m.DefaultSeconds
		if _, quoted := m.QuoteFor(exSize, exSecs); !quoted {
			exSecs = m.MinSeconds
		}
		cm := cachedMediaPlazaModel{
			model: MediaPlazaModel{
				ID:       m.ID,
				Label:    m.Label,
				Provider: m.Provider,
				Pricing: MediaPlazaPricing{
					Mode:     mode,
					Currency: currency,
					Tiers:    tiers,
				},
				Limits:   limits,
				Official: official,
			},
			videoIsCC:         true,
			videoBasePlusStep: basePlus,
			videoBaseSeconds:  spec.MinSeconds,
			videoExampleRes:   exRes,
			videoExampleSecs:  exSecs,
			videoBasePrice:    tariff.userPrices[exRes+":base"],
			videoStepPrice:    tariff.userPrices[exRes+":step"],
			videoPerSecond:    tariff.userSecondPrice(exRes, false),
		}
		return cm, true
	}

	// Non-CC video models (Muse, H3, Kling v3, Wan): derive exact pre-rate parameters matching priceVideoStudioModel.
	var card *ResolvedPricing
	consumption := 1.0
	if !IsGoodPutWanVideoModel(m.ID) && s.openAIGateway.resolver != nil {
		if id := videoGroupPricingModel(g, m.ID); id != "" {
			r := s.openAIGateway.resolveOpenAIChannelPricing(ctx, id, key)
			if r != nil && r.Source == PricingSourceGroup && r.Mode == BillingModeVideo {
				card = r
				consumption = s.openAIGateway.billingService.modelConsumptionMultiplier(m.ID)
			}
		}
	}
	resolveRawTierRate := func(tier string) float64 {
		if card != nil {
			return resolvedRequestUnitPrice(card, CostInput{SizeTier: tier, Resolver: s.openAIGateway.resolver})
		}
		if v := g.GetVideoPriceForModel(m.ID, tier); v != nil {
			return *v
		}
		return 0
	}
	preRateAmount := func(rawRate float64, secs int) float64 {
		amt, _ := quoteVideoTierAmount(rawRate, secs, 1, consumption, currencyPolicy, key)
		return amt
	}

	if m.ID == MuseVideoModel {
		strategy, _, unitPrice, ok := museVideoGroupPricing(g)
		if !ok {
			return cachedMediaPlazaModel{}, false
		}
		if strategy == MuseVideoBillingPerRequest {
			cost := s.openAIGateway.calculateOpenAIVideoCost(ctx, MuseVideoModel, key, &OpenAIForwardResult{
				VideoCount: 1, VideoDurationSeconds: m.DefaultSeconds, VideoResolution: VideoBillingResolution720P,
			}, 1.0)
			finalizeUsageCurrency(cost, key, false)
			perVideo := QuantizeUsageBillingAmount(cost.ActualCost)
			if !finitePositiveVideoCost(perVideo) {
				return cachedMediaPlazaModel{}, false
			}
			pv := perVideo
			return cachedMediaPlazaModel{
				model: MediaPlazaModel{
					ID:       m.ID,
					Label:    m.Label,
					Provider: m.Provider,
					Pricing: MediaPlazaPricing{
						Mode:     MediaPlazaPricingModePerVideo,
						Currency: costCurrency(cost),
						Tiers:    []MediaPlazaPricingTier{{Label: "default", PricePerVideo: &pv}},
					},
					Limits:   limits,
					Official: official,
				},
				videoPerRequest:        true,
				videoPerRequestPreRate: perVideo,
				videoExampleRes:        "default",
				videoExampleSecs:       m.DefaultSeconds,
			}, true
		}
		rawRate := resolveRawTierRate(VideoBillingResolution720P)
		if !finitePositiveVideoCost(rawRate) {
			rawRate = unitPrice
		}
		if !finitePositiveVideoCost(rawRate) {
			return cachedMediaPlazaModel{}, false
		}
		perSec := preRateAmount(rawRate, 1)
		if !finitePositiveVideoCost(perSec) {
			return cachedMediaPlazaModel{}, false
		}
		ps := perSec
		return cachedMediaPlazaModel{
			model: MediaPlazaModel{
				ID:       m.ID,
				Label:    m.Label,
				Provider: m.Provider,
				Pricing: MediaPlazaPricing{
					Mode:     MediaPlazaPricingModePerSecond,
					Currency: currency,
					Tiers:    []MediaPlazaPricingTier{{Label: VideoBillingResolution720P, PricePerSecond: &ps}},
				},
				Limits:   limits,
				Official: official,
			},
			videoRawRate:     rawRate,
			videoConsumption: consumption,
			videoPolicy:      currencyPolicy,
			videoExampleRes:  VideoBillingResolution720P,
			videoExampleSecs: m.DefaultSeconds,
		}, true
	}

	if spec, ok := DigitalHumanModelSpecFor(m.ID); ok {
		if !isDigitalHumanModelAvailable(s.openAIGateway.cfg, m.ID) {
			return cachedMediaPlazaModel{}, false
		}
		threshold, mult := digitalHumanPricingParams(s.openAIGateway.cfg, m.ID)
		tiers := make([]MediaPlazaPricingTier, 0, len(spec.PriceTiers))
		var exRawRate float64
		exRes := spec.DefaultSize
		dhTierLabel := func(tierKey string) string {
			if digitalHumanNativeLongClipModel(m.ID) {
				for _, size := range spec.Sizes {
					if spec.SizePriceTier[size] == tierKey {
						return size
					}
				}
			}
			if len(spec.Sizes) == 1 && spec.Sizes[0] == DigitalHumanSizeOriginal {
				return "原片无损画幅"
			}
			switch tierKey {
			case VideoBillingResolution480P:
				return "标清方形 (480×480)"
			case VideoBillingResolution720P:
				return "标清全画幅 / 高清方形"
			case VideoBillingResolution1080P:
				return "720p 高清全画幅"
			default:
				return tierKey
			}
		}
		for _, tierKey := range spec.PriceTiers {
			rawRate := s.openAIGateway.resolveDigitalHumanRawRate(ctx, key, m.ID, tierKey)
			if !finitePositiveVideoCost(rawRate) {
				continue
			}
			perSec := preRateAmount(rawRate, 1)
			ps := perSec
			tiers = append(tiers, MediaPlazaPricingTier{Label: dhTierLabel(tierKey), PricePerSecond: &ps})
			if tierKey == DigitalHumanTierForSize(m.ID, spec.DefaultSize) || exRawRate == 0 {
				exRawRate = rawRate
				exRes = spec.DefaultSize
			}
		}
		if len(tiers) == 0 || !finitePositiveVideoCost(exRawRate) {
			return cachedMediaPlazaModel{}, false
		}
		return cachedMediaPlazaModel{
			model: MediaPlazaModel{
				ID:          spec.ID,
				Label:       spec.Label,
				Provider:    VideoLaneDigitalHuman,
				Recommended: spec.Recommended,
				Tags:        slices.Clone(spec.Tags),
				BestFor:     spec.BestFor,
				Pricing: MediaPlazaPricing{LongClipThresholdSeconds: threshold, LongClipSurchargeMultiplier: mult,
					Mode:     MediaPlazaPricingModePerSecond,
					Currency: currency,
					Tiers:    tiers,
				},
				Limits:   limits,
				Official: official,
			},
			videoRawRate:     exRawRate,
			videoConsumption: consumption,
			videoPolicy:      currencyPolicy,
			videoExampleRes:  exRes,
			videoExampleSecs: DigitalHumanDefaultSeconds,
		}, true
	}

	if spec, ok := goodPutWanSpec(m.ID); ok {
		tiers := make([]MediaPlazaPricingTier, 0, len(spec.tiers))
		var exRawRate float64
		exRes := goodPutWanVideoResolutionForModel(m.ID, spec.defaultSize)
		for _, tier := range spec.tiers {
			rawRate := resolveRawTierRate(tier.resolution)
			if !finitePositiveVideoCost(rawRate) {
				continue
			}
			perSec := preRateAmount(rawRate, 1)
			ps := perSec
			tiers = append(tiers, MediaPlazaPricingTier{Label: tier.resolution, PricePerSecond: &ps})
			if tier.resolution == exRes || exRawRate == 0 {
				exRawRate = rawRate
				if exRes == "" {
					exRes = tier.resolution
				}
			}
		}
		if len(tiers) == 0 || !finitePositiveVideoCost(exRawRate) {
			return cachedMediaPlazaModel{}, false
		}
		return cachedMediaPlazaModel{
			model: MediaPlazaModel{
				ID:       m.ID,
				Label:    m.Label,
				Provider: m.Provider,
				Pricing: MediaPlazaPricing{
					Mode:     MediaPlazaPricingModePerSecond,
					Currency: currency,
					Tiers:    tiers,
				},
				Limits:   limits,
				Official: official,
			},
			videoRawRate:     exRawRate,
			videoConsumption: consumption,
			videoPolicy:      currencyPolicy,
			videoExampleRes:  exRes,
			videoExampleSecs: m.DefaultSeconds,
		}, true
	}

	// H3 / Kling v3: single tier (768p display for H3, 720p for Kling).
	rawRate := resolveRawTierRate(VideoBillingResolution720P)
	if !finitePositiveVideoCost(rawRate) {
		return cachedMediaPlazaModel{}, false
	}
	perSec := preRateAmount(rawRate, 1)
	tierLabel := VideoBillingResolution720P
	if m.ID == GoodPutH3Model {
		tierLabel = mediaStudioH3OfficialTier
	}
	ps := perSec
	return cachedMediaPlazaModel{
		model: MediaPlazaModel{
			ID:       m.ID,
			Label:    m.Label,
			Provider: m.Provider,
			Pricing: MediaPlazaPricing{
				Mode:     MediaPlazaPricingModePerSecond,
				Currency: currency,
				Tiers:    []MediaPlazaPricingTier{{Label: tierLabel, PricePerSecond: &ps}},
			},
			Limits:   limits,
			Official: official,
		},
		videoRawRate:     rawRate,
		videoConsumption: consumption,
		videoPolicy:      currencyPolicy,
		videoExampleRes:  tierLabel,
		videoExampleSecs: m.DefaultSeconds,
	}, true
}

func videoModelResolutions(m VideoStudioModel) []string {
	if IsCCVideoModel(m.ID) {
		seen := map[string]bool{}
		out := []string{}
		for _, size := range m.Sizes {
			res, _ := ccCanvas(m.ID, size)
			if res != "" && !seen[res] {
				seen[res] = true
				out = append(out, res)
			}
		}
		return out
	}
	if spec, ok := DigitalHumanModelSpecFor(m.ID); ok {
		return slices.Clone(spec.Sizes)
	}
	if spec, ok := goodPutWanSpec(m.ID); ok {
		out := make([]string, 0, len(spec.tiers))
		for _, t := range spec.tiers {
			out = append(out, t.resolution)
		}
		return out
	}
	switch m.ID {
	case GoodPutH3Model:
		return []string{mediaStudioH3OfficialTier}
	case KlingVideoModel:
		return []string{VideoBillingResolution720P}
	case MuseVideoModel:
		if m.BillingStrategy == MuseVideoBillingPerRequest {
			return []string{"default"}
		}
		return []string{VideoBillingResolution720P}
	}
	return nil
}

// factorOneImageGroupRepo wraps BatchImageGroupPricingRepository to return a clone
// of the target group with RateMultiplier=1 and ImageRateIndependent=false so
// BatchImagePublicService.ListModels computes exact pre-rate prices (including account rates).
type factorOneImageGroupRepo struct {
	base BatchImageGroupPricingRepository
}

func (r factorOneImageGroupRepo) GetByIDLite(ctx context.Context, id int64) (*Group, error) {
	g, err := r.base.GetByIDLite(ctx, id)
	if err != nil || g == nil {
		return g, err
	}
	clone := *g
	clone.RateMultiplier = 1
	clone.ImageRateIndependent = false
	clone.ImageRateMultiplier = 1
	return &clone, nil
}

func (s *ModelPlazaMediaService) projectImageGroup(
	ctx context.Context,
	g *Group,
	walletCfg ImageStudioWalletConfig,
	policy MediaStudioPolicy,
) ([]cachedMediaPlazaModel, error) {
	if s.batchImage == nil || g == nil || !g.IsActive() || g.IsSubscriptionType() {
		return nil, nil
	}
	svc := *s.batchImage
	if svc.GroupRepo != nil {
		svc.GroupRepo = factorOneImageGroupRepo{base: svc.GroupRepo}
	}
	svc.UserGroupRateRepo = nil

	gid := g.ID
	owner := BatchImageOwner{
		APIKeyID: ImageStudioWalletOwnerSlot,
		GroupID:  &gid,
	}
	if walletCfg.GroupID == g.ID && len(walletCfg.AccountIDs) > 0 {
		owner.StudioWallet = true
		owner.StudioAccountIDs = slices.Clone(walletCfg.AccountIDs)
	} else if !g.AllowBatchImageGeneration {
		return nil, nil
	}

	resp, err := svc.ListModels(ctx, owner)
	if err != nil {
		if errors.Is(err, ErrImageStudioWalletUnavailable) || errors.Is(err, ErrBatchImageGroupDisabled) || errors.Is(err, ErrBatchImageDisabled) {
			return nil, nil
		}
		return nil, err
	}
	if resp == nil || len(resp.Data) == 0 {
		return nil, nil
	}
	visible := policy.ImageCatalogue(resp.Data)
	if len(visible) == 0 {
		return nil, nil
	}

	currency := PricingCurrencyCNY
	if s.billingService != nil {
		if c := s.billingService.SettlementCurrency(); c != "" {
			currency = c
		}
	}

	// Deduplicate by model ID (merging price ranges across providers if any).
	type agg struct {
		model  BatchImagePublicModel
		prices map[string]BatchImageModelPriceRange
	}
	order := make([]string, 0, len(visible))
	byID := make(map[string]*agg, len(visible))
	for _, m := range visible {
		entry := byID[m.ID]
		if entry == nil {
			copied := make(map[string]BatchImageModelPriceRange, len(m.Prices))
			for k, v := range m.Prices {
				copied[k] = v
			}
			byID[m.ID] = &agg{model: m, prices: copied}
			order = append(order, m.ID)
		} else {
			mergeBatchImagePrices(entry.prices, m.Prices)
		}
	}
	slices.Sort(order)

	out := make([]cachedMediaPlazaModel, 0, len(order))
	for _, id := range order {
		entry := byID[id]
		sizeOrder := sortedImageSizeTiers(entry.prices)
		if len(sizeOrder) == 0 {
			continue
		}
		tiers := make([]MediaPlazaPricingTier, 0, len(sizeOrder))
		for _, sz := range sizeOrder {
			pr := entry.prices[sz]
			minVal := QuantizeUsageBillingAmount(pr.Min)
			maxVal := QuantizeUsageBillingAmount(pr.Max)
			tiers = append(tiers, MediaPlazaPricingTier{
				Label: sz,
				Min:   &minVal,
				Max:   &maxVal,
			})
		}
		exSize := sizeOrder[0]
		if _, ok := entry.prices["1K"]; ok {
			exSize = "1K"
		}
		exRange := entry.prices[exSize]
		official := collectMediaOfficialPrices(entry.model.OfficialPrices, []string{"1K", "2K", "4K"})
		var capsSizes []string
		if entry.model.Capabilities != nil && len(entry.model.Capabilities.ImageSizes) > 0 {
			capsSizes = slices.Clone(entry.model.Capabilities.ImageSizes)
		} else {
			capsSizes = sizeOrder
		}
		var maxRef int
		if entry.model.Capabilities != nil {
			maxRef = entry.model.Capabilities.MaxReferenceImages
		}
		out = append(out, cachedMediaPlazaModel{
			model: MediaPlazaModel{
				ID:       id,
				Label:    id,
				Provider: entry.model.Provider,
				Pricing: MediaPlazaPricing{
					Mode:     MediaPlazaPricingModePerImage,
					Currency: currency,
					Tiers:    tiers,
				},
				Limits: &MediaPlazaLimits{
					ImageSizes:         capsSizes,
					MaxReferenceImages: maxRef,
				},
				Official: official,
			},
			imageExampleSize: exSize,
			imageMinPreRate:  exRange.Min,
			imageMaxPreRate:  exRange.Max,
		})
	}
	return out, nil
}

func sortedImageSizeTiers(prices map[string]BatchImageModelPriceRange) []string {
	canonical := []string{"1K", "2K", "4K"}
	seen := map[string]bool{}
	out := make([]string, 0, len(prices))
	for _, sz := range canonical {
		if _, ok := prices[sz]; ok {
			out = append(out, sz)
			seen[sz] = true
		}
	}
	var rest []string
	for sz := range prices {
		if !seen[sz] {
			rest = append(rest, sz)
		}
	}
	sort.Strings(rest)
	return append(out, rest...)
}

func (s *ModelPlazaMediaService) projectTTSGroup(
	ctx context.Context,
	g *Group,
	walletCfg AudioStudioWalletConfig,
	policy MediaStudioPolicy,
) ([]cachedMediaPlazaModel, error) {
	if s.openAIGateway == nil || s.apiKeyService == nil || g == nil || !g.IsActive() || g.IsSubscriptionType() {
		return nil, nil
	}
	effectiveCfg := AudioStudioWalletConfig{GroupID: g.ID}
	if walletCfg.GroupID == g.ID {
		effectiveCfg = walletCfg
	}
	loadedGroup, pool, err := s.openAIGateway.AudioWalletPool(ctx, s.apiKeyService, effectiveCfg)
	if err != nil {
		if errors.Is(err, ErrAudioWalletConfig) || errors.Is(err, ErrAudioWalletUnavailable) || errors.Is(err, ErrGroupNotFound) {
			return nil, nil
		}
		return nil, err
	}
	if loadedGroup == nil || len(pool) == 0 {
		return nil, nil
	}
	ids := make([]string, 0, 8)
	for _, a := range pool {
		ids = append(ids, audioWalletModelIDs(loadedGroup, a)...)
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)

	out := make([]cachedMediaPlazaModel, 0, len(ids))
	for _, id := range ids {
		p := policy.Model(MediaStudioAudio, id)
		if p.Disabled {
			continue
		}
		matched := s.openAIGateway.AudioModelPool(ctx, loadedGroup, pool, id, MediaStudioAudio)
		if len(matched) == 0 {
			continue
		}
		upstream := strings.TrimSpace(matched[0].GetMappedModel(id))
		if upstream == "" {
			upstream = id
		}
		mapping, _ := s.openAIGateway.ResolveChannelMappingAndRestrict(ctx, &loadedGroup.ID, id)
		perMillionRaw, currency, qErr := s.openAIGateway.audioCharQuoteAtRate(ctx, nil, loadedGroup, matched[0], id, upstream, mapping, 1_000_000, 1.0)
		if qErr != nil || !finitePositiveVideoCost(perMillionRaw) {
			continue
		}
		per10KRaw, _, _ := s.openAIGateway.audioCharQuoteAtRate(ctx, nil, loadedGroup, matched[0], id, upstream, mapping, 10_000, 1.0)
		if !finitePositiveVideoCost(per10KRaw) {
			per10KRaw = perMillionRaw / 100.0
		}
		charRule := "unicode_rune"
		if IsDashScopeTTSAccount(matched[0], upstream) {
			charRule = "qwen_han2_no_ssml"
		}
		pm := QuantizeUsageBillingAmount(perMillionRaw)
		p10k := QuantizeUsageBillingAmount(per10KRaw)
		official := collectMediaOfficialPrices(p.OfficialPrices, []string{"default"})
		out = append(out, cachedMediaPlazaModel{
			model: MediaPlazaModel{
				ID:       id,
				Label:    id,
				Provider: matched[0].Platform,
				Pricing: MediaPlazaPricing{
					Mode:                 MediaPlazaPricingModePerMillionChars,
					Currency:             currency,
					PricePerMillionChars: &pm,
					DisplayPer10KChars:   &p10k,
				},
				Limits: &MediaPlazaLimits{
					CharCountingRule: charRule,
				},
				Official: official,
			},
			// L2: Store unquantized pre-rate cost so per-user example quantizes only once.
			ttsPer10KPreRate: per10KRaw,
		})
	}
	return out, nil
}

func collectMediaOfficialPrices(prices map[string]MediaStudioOfficialPrice, tierOrder []string) []MediaPlazaOfficialPrice {
	if len(prices) == 0 {
		return nil
	}
	seen := map[string]bool{}
	keys := make([]string, 0, len(prices))
	for _, t := range tierOrder {
		if _, ok := prices[t]; ok {
			keys = append(keys, t)
			seen[t] = true
		}
	}
	var extra []string
	for t := range prices {
		if !seen[t] {
			extra = append(extra, t)
		}
	}
	sort.Strings(extra)
	keys = append(keys, extra...)

	out := make([]MediaPlazaOfficialPrice, 0, len(keys))
	for _, t := range keys {
		ref := prices[t]
		if !finitePositiveVideoCost(ref.Amount) {
			continue
		}
		out = append(out, MediaPlazaOfficialPrice{
			Tier:       t,
			Amount:     ref.Amount,
			Currency:   ref.Currency,
			Unit:       string(ref.Unit),
			SourceName: ref.SourceName,
			SourceURL:  ref.SourceURL,
			VerifiedOn: ref.VerifiedOn,
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func materializeMediaPlazaGroup(cg *cachedMediaPlazaGroup, viaBundleOnly bool, userRates map[int64]float64) MediaPlazaGroup {
	g := cg.group
	rate := resolveMediaPlazaRate(g, cg.kind, userRates)
	models := make([]MediaPlazaModel, 0, len(cg.models))
	// L7: Video Studio hides models when effective video rate is non-positive; match Studio parity.
	if (cg.kind == MediaPlazaKindVideo || cg.kind == MediaPlazaKindDigitalHuman) && !finitePositiveVideoCost(rate.Effective) {
		return MediaPlazaGroup{
			ID:            g.ID,
			Name:          g.Name,
			Description:   g.Description,
			I18n:          g.I18n,
			Kind:          cg.kind,
			IsExclusive:   g.IsExclusive,
			ViaBundleOnly: viaBundleOnly,
			Rate:          rate,
			Models:        models,
		}
	}
	for i := range cg.models {
		models = append(models, materializeMediaPlazaModel(g, cg.kind, &cg.models[i], rate.Effective))
	}
	return MediaPlazaGroup{
		ID:            g.ID,
		Name:          g.Name,
		Description:   g.Description,
		I18n:          g.I18n,
		Kind:          cg.kind,
		IsExclusive:   g.IsExclusive,
		ViaBundleOnly: viaBundleOnly,
		Rate:          rate,
		Models:        models,
	}
}

func resolveMediaPlazaRate(g *Group, kind string, userRates map[int64]float64) MediaPlazaRate {
	groupRate := math.Max(0, g.RateMultiplier)
	base := groupRate
	var userPtr *float64
	if userRates != nil {
		if ur, ok := userRates[g.ID]; ok {
			u := math.Max(0, ur)
			userPtr = &u
			base = u
		}
	}
	var mediaInd *float64
	effective := base
	key := &APIKey{Group: g}
	switch kind {
	case MediaPlazaKindImage:
		if g.ImageRateIndependent {
			v := math.Max(0, g.ImageRateMultiplier)
			mediaInd = &v
		}
		effective = resolveImageRateMultiplier(key, base)
	case MediaPlazaKindVideo, MediaPlazaKindDigitalHuman:
		if g.VideoRateIndependent {
			v := math.Max(0, g.VideoRateMultiplier)
			mediaInd = &v
		}
		effective = resolveVideoRateMultiplier(key, base)
	}
	return MediaPlazaRate{
		Group:            groupRate,
		User:             userPtr,
		MediaIndependent: mediaInd,
		Effective:        effective,
	}
}

func materializeMediaPlazaModel(g *Group, kind string, cm *cachedMediaPlazaModel, effective float64) MediaPlazaModel {
	out := cm.model
	if len(cm.model.Pricing.Tiers) > 0 {
		out.Pricing.Tiers = slices.Clone(cm.model.Pricing.Tiers)
	}
	if len(cm.model.Official) > 0 {
		out.Official = slices.Clone(cm.model.Official)
	}

	switch kind {
	case MediaPlazaKindVideo, MediaPlazaKindDigitalHuman:
		if out.Availability == MediaPlazaAvailabilityDelisted || out.Availability == MediaPlazaAvailabilityTemporarilyUnavailable {
			out.Example = nil
			return out
		}
		var amount float64
		if cm.videoPerRequest {
			amount = QuantizeUsageBillingAmount(cm.videoPerRequestPreRate * effective)
		} else if cm.videoIsCC {
			prices := map[string]float64{}
			if finitePositiveVideoCost(cm.videoPerSecond) {
				prices[cm.videoExampleRes] = cm.videoPerSecond
			}
			if finitePositiveVideoCost(cm.videoBasePrice) && finitePositiveVideoCost(cm.videoStepPrice) {
				prices[cm.videoExampleRes+":base"] = cm.videoBasePrice
				prices[cm.videoExampleRes+":step"] = cm.videoStepPrice
			}
			t := ccTariff{factor: effective, userPrices: prices}
			_, _, _, amount, _, _ = t.resolveUserCharge(cm.videoExampleRes, cm.videoExampleSecs, cm.videoBaseSeconds, false)
		} else {
			key := &APIKey{Group: g, GroupID: &g.ID}
			seconds := float64(cm.videoExampleSecs)
			if IsDigitalHumanVideoModel(out.ID) {
				seconds = DigitalHumanEffectiveBilledSeconds(cm.videoExampleSecs, out.Pricing.LongClipThresholdSeconds, out.Pricing.LongClipSurchargeMultiplier)
			}
			amount, _ = quoteVideoTierAmountFloat(cm.videoRawRate, seconds, effective, cm.videoConsumption, cm.videoPolicy, key)
		}
		out.Example = &MediaPlazaExample{
			Resolution: cm.videoExampleRes,
			Seconds:    cm.videoExampleSecs,
			Amount:     amount,
			Currency:   out.Pricing.Currency,
		}
	case MediaPlazaKindImage:
		amtMin := QuantizeUsageBillingAmount(cm.imageMinPreRate * effective)
		amtMax := QuantizeUsageBillingAmount(cm.imageMaxPreRate * effective)
		ex := &MediaPlazaExample{
			Size:     cm.imageExampleSize,
			Count:    1,
			Amount:   amtMin,
			Currency: out.Pricing.Currency,
		}
		if amtMax > amtMin {
			ex.AmountMax = &amtMax
		}
		out.Example = ex
	case MediaPlazaKindTTS:
		out.Example = &MediaPlazaExample{
			Chars:    10_000,
			Amount:   QuantizeUsageBillingAmount(cm.ttsPer10KPreRate * effective),
			Currency: out.Pricing.Currency,
		}
	}
	return out
}

func sortMediaPlazaBundles(bundles []MediaPlazaBundle) {
	slices.SortFunc(bundles, func(a, b MediaPlazaBundle) int {
		if c := cmp.Compare(a.ID, b.ID); c != 0 {
			return c
		}
		return cmp.Compare(a.Name, b.Name)
	})
}
