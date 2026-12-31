package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// VideoStudioParameters contains submitted options and an optional short display title.
// Raw prompts and media payloads are never stored in parameters.
type VideoStudioParameters struct {
	Title          string                  `json:"title,omitempty"`
	DurationMode   VideoStudioDurationMode `json:"duration_mode,omitempty"`
	ReferenceKinds []string                `json:"reference_kinds,omitempty"`
	Resolution     string                  `json:"resolution,omitempty"`
	NativeSize     string                  `json:"native_size,omitempty"`
	Timeout        *int                    `json:"timeout,omitempty"`
	HasExtra       bool                    `json:"has_extra,omitempty"`
	VideoMode      string                  `json:"video_mode,omitempty"`
	MaterialMode   string                  `json:"material_mode"`
	ReferenceCount int                     `json:"reference_count"`
	Seed           *int64                  `json:"seed,omitempty"`
	Audio          *bool                   `json:"audio,omitempty"`
	Watermark      *bool                   `json:"watermark,omitempty"`
	PromptExtend   *bool                   `json:"prompt_extend,omitempty"`
	CropMode       string                  `json:"crop_mode,omitempty"`
	CropYRatio     *float64                `json:"crop_y_ratio,omitempty"`
	InputKind      string                  `json:"input_kind,omitempty"`
}

// VideoStudioJob is a private history index, not a provider job or a second billing ledger.
type VideoStudioJob struct {
	Lane              string                 `json:"-"`
	GenerationStatus  string                 `json:"generation_status,omitempty"`
	BillingStatus     string                 `json:"billing_status,omitempty"`
	Charged           *bool                  `json:"charged,omitempty"`
	RetryPolicy       string                 `json:"retry_policy,omitempty"`
	ResubmitAllowed   *bool                  `json:"resubmit_allowed,omitempty"`
	Message           string                 `json:"message,omitempty"`
	ChargedAmount     *float64               `json:"charged_amount,omitempty"`
	ChargedCurrency   *string                `json:"charged_currency,omitempty"`
	ID                string                 `json:"id"`
	Model             string                 `json:"model"`
	Seconds           int                    `json:"seconds"` // Submission/quote basis, never playback duration.
	ActualDurationMS  int64                  `json:"actual_duration_ms,omitempty"`
	Size              string                 `json:"size"`
	Status            string                 `json:"status"`
	CreatedAt         time.Time              `json:"created_at"`
	ExpiresAt         *time.Time             `json:"expires_at,omitempty"`
	BillingReview     bool                   `json:"billing_review,omitempty"`
	Error             *VideoStudioJobError   `json:"error,omitempty"`
	Phase             string                 `json:"phase,omitempty"`
	UserID            int64                  `json:"-"`
	KeyID             int64                  `json:"-"`
	GroupID           int64                  `json:"-"`
	Fingerprint       string                 `json:"-"`
	PromptSummary     string                 `json:"-"`
	Parameters        *VideoStudioParameters `json:"parameters,omitempty"`
	HasPoster         bool                   `json:"has_poster,omitempty"`
	PosterExpiresAt   *time.Time             `json:"poster_expires_at,omitempty"`
	Receipt           string                 `json:"-"`
	MediaArchived     bool                   `json:"media_archived,omitempty"`
	MediaSizeBytes    int64                  `json:"media_size_bytes,omitempty"`
	MediaSHA256       string                 `json:"content_sha256,omitempty"`
	MediaProbe        *MediaStreamProbe      `json:"media_probe,omitempty"`
	MediaRef          *MediaAssetRef         `json:"media_ref,omitempty"`
	MediaObjectKey    string                 `json:"-"`
	MediaContentType  string                 `json:"-"`
	PosterObjectKey   string                 `json:"-"`
	MediaArchivedAt   *time.Time             `json:"-"`
	MediaExpiresAt    *time.Time             `json:"-"`
	MediaDeletedAt    *time.Time             `json:"-"`
	MediaDeleteReason string                 `json:"-"`
}

type VideoStudioJobError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (j VideoStudioJob) IsCCLane() bool { return j.Lane == VideoLaneCC || IsCCVideoTaskID(j.Receipt) }
func (j VideoStudioJob) IsDigitalHumanLane() bool {
	return j.Lane == VideoLaneDigitalHuman || IsDigitalHumanVideoTaskID(j.Receipt) || IsDigitalHumanVideoModel(j.Model)
}

func (j VideoStudioJob) Visible(now time.Time) VideoStudioJob {
	if IsDigitalHumanVideoModel(j.Model) {
		j.Model = CanonicalDigitalHumanModel(j.Model)
	}
	j.MediaArchived = false
	if j.Status == "uncertain" || j.Status == "review" {
		j.RetryPolicy, j.ResubmitAllowed = "poll_only", new(bool)
		j.Message = "提交结果待核实，请查询原任务状态，切勿重复生成"
		if j.Receipt != "" && j.IsCCLane() {
			j.Message = VideoReviewMessage
			j.BillingStatus = "held"
			j.Charged = new(bool)
		}
	}
	if j.Status == "failed" && j.Error != nil && (j.Error.Code == "upstream_overloaded" || j.Error.Code == "upstream_rate_limited" || j.Error.Code == "submission_not_sent") {
		j.RetryPolicy = "retry_after_delay"
		j.Charged = new(bool)
		j.Message = j.Error.Message
	}
	if j.Phase == "delivery_delayed" && j.IsCCLane() && j.Status != "completed" && j.Status != "failed" {
		j.GenerationStatus = "succeeded"
		j.BillingStatus = "held"
		j.Charged = new(bool)
		j.RetryPolicy = "poll_only"
		j.ResubmitAllowed = new(bool)
		j.Message = CCVideoDelayedMessage
	}
	if j.KeyID == VideoStudioWalletSlot && j.Status == "completed" && j.ChargedAmount == nil {
		j.BillingReview = true
	}
	switch {
	case j.IsCCLane() && j.Status != "completed" && j.Status != "failed":
		// A held receipt never expires on the generation clock, even if staging failed.
		j.ExpiresAt = nil
	case j.MediaDeletedAt != nil:
		deletedAt := *j.MediaDeletedAt
		j.ExpiresAt = &deletedAt
		if j.Status != "failed" {
			j.Status = "expired"
		}
	case j.MediaObjectKey != "":
		if j.Status == "completed" {
			j.MediaArchived = true
			if j.MediaExpiresAt != nil {
				expiry := *j.MediaExpiresAt
				j.ExpiresAt = &expiry
				if !now.Before(expiry) {
					j.Status = "expired"
				}
			}
		}
	case j.IsCCLane() || IsGoodPutVideoModel(j.Model) || j.Model == KlingVideoModel || (j.Model == MuseVideoModel && j.KeyID == VideoStudioWalletSlot):
		window := goodPutVideoReceiptWindow
		if IsWorkBuddyVideoTaskID(j.Receipt) {
			window = workBuddyVideoReceiptWindow
		}
		start := j.CreatedAt
		if j.IsCCLane() && j.MediaArchivedAt != nil {
			start = *j.MediaArchivedAt
		}
		expiry := start.Add(window)
		j.ExpiresAt = &expiry
		if !now.Before(expiry) && j.Receipt != "" && j.Status != "failed" {
			j.Status = "expired"
		}
	}
	if j.Status == "submitting" && now.Sub(j.CreatedAt) > 5*time.Minute {
		j.Status = "uncertain"
	}
	j.MediaSHA256 = NormalizeSHA256Hex(j.MediaSHA256)
	if j.MediaProbe != nil {
		j.MediaProbe = j.MediaProbe.Clone()
	}
	if j.ID != "" {
		fetchable := j.Status == "completed" && j.MediaDeletedAt == nil && (j.MediaArchived || j.Receipt != "")
		fetchPath := ""
		if fetchable {
			fetchPath = "/video/jobs/" + j.ID + "/content"
		}
		j.MediaRef = &MediaAssetRef{
			ResourceType:  MediaResourceTypeVideo,
			ResourceID:    j.ID,
			TakeID:        j.ID,
			ContentSHA256: j.MediaSHA256,
			ByteSize:      j.MediaSizeBytes,
			MimeType:      strings.TrimSpace(j.MediaContentType),
			Fetchable:     fetchable,
			FetchPath:     fetchPath,
		}
	}
	return j
}

var ErrVideoStudioNotFound = errors.New("video studio job not found")

// Writes only metadata observed in the delivered file; it cannot affect a wallet or a receipt.
type VideoStudioDurationWriter interface {
	RecordVideoStudioDuration(context.Context, VideoStudioJob, int64) error
}

// VideoStudioMediaMetadataWriter optionally persists measured stream probe metadata alongside
// actual_duration_ms while keeping legacy VideoStudioDurationWriter implementations compatible.
type VideoStudioMediaMetadataWriter interface {
	RecordVideoStudioMediaMetadata(context.Context, VideoStudioJob, int64, *MediaStreamProbe) error
}

type VideoStudioStore interface {
	VideoStudioDurationWriter
	VideoStudioCatalogueGroups(ctx context.Context, userID, boundGroupID int64, shared []int64) ([]VideoStudioCatalogueGroup, error)
	VideoStudioGroupIDs(context.Context, int64) ([]int64, error)
	ClaimVideoStudioJob(context.Context, VideoStudioJob) (bool, error)
	FindVideoStudioJob(context.Context, int64, string) (VideoStudioJob, error)
	ListVideoStudioJobs(context.Context, int64, string, int) ([]VideoStudioJob, error)
	UpdateVideoStudioJob(context.Context, int64, string, string, string, bool) error
}

type VideoStudioBoundLister interface {
	FindBoundVideoStudioJob(context.Context, int64, int64, int64, string) (VideoStudioJob, error)
	ListBoundVideoStudioJobs(context.Context, int64, int64, int64, string, int) ([]VideoStudioJob, error)
}

func (s *APIKeyService) VideoStudioStore() VideoStudioStore {
	if s == nil {
		return nil
	}
	r, _ := s.apiKeyRepo.(VideoStudioStore)
	return r
}

type VideoStudioMuseOptions struct {
	ResolutionMaxBytes int      `json:"resolution_max_bytes"`
	ExtraMaxBytes      int      `json:"extra_max_bytes"`
	TimeoutMax         int      `json:"timeout_max"`
	NativeSizeMaxBytes int      `json:"native_size_max_bytes"`
	VideoModes         []string `json:"video_modes,omitempty"`
}

const VideoStudioMaxReferences = 10

const (
	CCMaxReferenceImages         = 30
	CCRegistryMaxReferenceImages = 50
	CCMaxReferenceAudios         = 10
	CCMaxReferenceVideos         = 10
	CCMaxReferences              = CCMaxReferenceImages + CCMaxReferenceAudios + CCMaxReferenceVideos
	CCRegistryMaxReferences      = CCRegistryMaxReferenceImages + CCMaxReferenceAudios + CCMaxReferenceVideos
	CCMaxPromptChars             = 15000
)

func ValidVideoStudioPrompt(model, prompt string) bool {
	if !utf8.ValidString(prompt) {
		return false
	}
	if IsDigitalHumanVideoModel(model) {
		// Digital human lipsync is driven by audio; prompt is an optional style/expression hint.
		return len(prompt) <= 2000
	}
	if strings.TrimSpace(prompt) == "" {
		return false
	}
	if spec, ok := ccModelSpecFor(model); ok {
		return len(prompt) <= utf8.UTFMax*spec.MaxPromptChars && utf8.RuneCountInString(prompt) <= spec.MaxPromptChars
	}
	return len(prompt) <= 8192
}

type VideoStudioDurationMode string

const (
	VideoStudioDurationAutomatic  VideoStudioDurationMode = "automatic"
	VideoStudioDurationSelectable VideoStudioDurationMode = "selectable"
)

type VideoStudioModel struct {
	Family                              string   `json:"family"`
	Tags                                []string `json:"tags"`
	BestFor                             string   `json:"best_for"`
	DisplayPriority                     int      `json:"display_priority"`
	Resolutions                         []string `json:"resolutions"`
	Ratios                              []string `json:"ratios"`
	PriceTiers                          []string `json:"price_tiers"`
	SupportsMedia                       bool     `json:"supports_media"`
	FrameRefExclusive                   bool     `json:"frame_ref_exclusive"`
	RegistryRevisionID                  string   `json:"registry_revision_id"`
	quoteBinding                        *ccQuoteBinding
	legacyDigitalHumanQuoteID           string
	ReferenceVideoSizeQuotes            map[string]map[int]float64               `json:"reference_video_size_quotes,omitempty"`
	ReferenceVideoQuoteID               string                                   `json:"reference_video_quote_id,omitempty"`
	BillingStrategy                     string                                   `json:"billing_strategy,omitempty"`
	OfficialPrices                      map[string]MediaStudioVideoOfficialPrice `json:"official_prices,omitempty"`
	DurationMode                        VideoStudioDurationMode                  `json:"duration_mode"`
	ReferenceKinds                      []string                                 `json:"reference_kinds"`
	MuseOptions                         *VideoStudioMuseOptions                  `json:"muse_options,omitempty"`
	ID                                  string                                   `json:"id"`
	Label                               string                                   `json:"label"`
	Provider                            string                                   `json:"provider"`
	MinSeconds                          int                                      `json:"min_seconds"`
	MaxSeconds                          int                                      `json:"max_seconds"`
	DefaultSeconds                      int                                      `json:"default_seconds"`
	Sizes                               []string                                 `json:"sizes"`
	DefaultSize                         string                                   `json:"default_size,omitempty"`
	SupportsFrames                      bool                                     `json:"supports_frames"`
	SupportsCombinedFramesAndReferences bool                                     `json:"supports_combined_frames_and_references"`
	MaxReferenceImages                  int                                      `json:"max_reference_images"`
	MaxReferenceAudios                  int                                      `json:"max_reference_audios"`
	MaxReferenceVideos                  int                                      `json:"max_reference_videos"`
	MaxPromptChars                      int                                      `json:"max_prompt_chars"`
	SupportsSeed                        bool                                     `json:"supports_seed"`
	SupportsAudio                       bool                                     `json:"supports_audio"`
	SupportsWatermark                   bool                                     `json:"supports_watermark"`
	SupportsPromptExtend                bool                                     `json:"supports_prompt_extend"`
	CropModes                           []string                                 `json:"crop_modes,omitempty"`
	DefaultCropMode                     string                                   `json:"default_crop_mode,omitempty"`
	SupportsPlateVideo                  bool                                     `json:"supports_plate_video,omitempty"`
	SupportsPortraitImage               bool                                     `json:"supports_portrait_image,omitempty"`
	LongClipThresholdSeconds            int                                      `json:"long_clip_threshold_seconds,omitempty"`
	LongClipSurchargeMultiplier         float64                                  `json:"long_clip_surcharge_multiplier,omitempty"`
	Recommended                         bool                                     `json:"recommended,omitempty"`
	MaxReferences                       int                                      `json:"max_references"`
	Quotes                              map[int]float64                          `json:"quotes"`
	SizeQuotes                          map[string]map[int]float64               `json:"size_quotes,omitempty"`
	Currency                            string                                   `json:"currency"`
	QuoteID                             string                                   `json:"quote_id"`
	KeyID                               int64                                    `json:"-"`
	GroupID                             int64                                    `json:"-"`
}

var legacyVideoCatalogue = [...]string{
	MuseVideoModel,
	GoodPutH3Model,
	KlingVideoModel,
	GoodPutWanVideoModel,
	GoodPutWanVideoPrimeModel,
	GoodPutWan27T2VModel,
	GoodPutWan27I2VModel,
	GoodPutWan27R2VModel,
	DigitalHumanModelLatentSyncLite,
	DigitalHumanModelInfiniteTalkFast,
	DigitalHumanModelInfiniteTalkPro,
	DigitalHumanModelNova,
	DigitalHumanModelAria,
}

func isVideoStudioCatalogueModel(id string) bool {
	return slices.Contains(studioCatalogue(), id)
}

var seedanceDisplayIdentity = regexp.MustCompile(`^seedance-(\d+(?:\.\d+)*)(?:-([a-z0-9-]+))?$`)

// normalizeCCVideoDisplayLabel projects legacy auto-generated registry labels
// (e.g. "Seedance 2.6 即梦版", "Seedance 2.5 flash-nv", "Seedance 2.6") onto the
// unified official-style naming without mutating persisted specs or SpecSHA256.
func normalizeCCVideoDisplayLabel(id, rawLabel string) string {
	trimmedID := strings.ToLower(strings.TrimSpace(id))
	label := strings.TrimSpace(rawLabel)
	parts := seedanceDisplayIdentity.FindStringSubmatch(trimmedID)
	if parts == nil {
		return label
	}
	ver, variant := parts[1], parts[2]
	switch {
	case trimmedID == "seedance-2.6":
		if label == "" || strings.EqualFold(label, trimmedID) || label == "Seedance 2.6" {
			return "Seedance 2.6 Pro"
		}
	case variant == "jm":
		if label == "" || strings.EqualFold(label, trimmedID) ||
			label == fmt.Sprintf("Seedance %s 即梦版", ver) ||
			label == fmt.Sprintf("Seedance %s（即梦版）", ver) ||
			label == fmt.Sprintf("Seedance %s jm", ver) {
			return fmt.Sprintf("Seedance %s", ver)
		}
	case variant == "flash-nv":
		if label == "" || strings.EqualFold(label, trimmedID) ||
			label == fmt.Sprintf("Seedance %s flash-nv", ver) {
			return fmt.Sprintf("Seedance %s Flash Lite", ver)
		}
	case variant == "portrait":
		if label == "" || strings.EqualFold(label, trimmedID) ||
			label == fmt.Sprintf("Seedance %s（真人人脸免审）", ver) ||
			label == fmt.Sprintf("Seedance %s 人像版", ver) {
			return fmt.Sprintf("Seedance %s Portrait（人像免审）", ver)
		}
	}
	return label
}

func studioModel(id string) VideoStudioModel { return currentRegistry().studioModel(id) }
func (registry *registrySnapshot) studioModel(id string) VideoStudioModel {
	m := VideoStudioModel{ID: id, DurationMode: VideoStudioDurationSelectable, MaxReferences: VideoStudioMaxReferences, ReferenceKinds: []string{"image", "video", "audio"}, MaxSeconds: 15, DefaultSeconds: 5}
	if spec, ok := registry.models[id]; ok {
		m.Label = normalizeCCVideoDisplayLabel(id, spec.Label)
		m.Provider = "cc"
		m.Family, m.DisplayPriority = spec.Family, spec.DisplayPriority
		// Project old and new priority ranges onto the same display scale.
		// Never rewrite persisted spec hashes or historical quote bindings.
		if i := slices.Index(registry.catalogue, id); i >= 0 {
			m.DisplayPriority = i + 1
		}
		m.Tags, m.BestFor = spec.visibleGuide()
		m.Resolutions, m.Ratios = slices.Clone(spec.Resolutions), slices.Clone(spec.Ratios)
		m.PriceTiers, m.BillingStrategy = spec.priceTiers(), spec.PricingMode
		m.SupportsMedia, m.FrameRefExclusive, m.RegistryRevisionID = spec.SupportsMedia, spec.FrameRefExclusive, registry.id
		m.MinSeconds = spec.MinSeconds
		m.MaxSeconds = spec.MaxSeconds
		m.DefaultSeconds = spec.DefaultSeconds
		m.SupportsFrames = spec.SupportsFrames
		m.SupportsCombinedFramesAndReferences = spec.SupportsCombinedFramesAndReferences
		m.MaxReferenceImages = spec.MaxReferenceImages
		m.MaxReferenceAudios = spec.MaxReferenceAudios
		m.MaxReferenceVideos = spec.MaxReferenceVideos
		m.MaxReferences = spec.MaxReferenceImages + spec.MaxReferenceAudios + spec.MaxReferenceVideos
		m.MaxPromptChars = spec.MaxPromptChars
		var kinds []string
		if spec.MaxReferenceImages > 0 || spec.SupportsFrames {
			kinds = append(kinds, "image")
		}
		if spec.MaxReferenceAudios > 0 {
			kinds = append(kinds, "audio")
		}
		if spec.MaxReferenceVideos > 0 {
			kinds = append(kinds, "video")
		}
		m.ReferenceKinds = kinds
		for _, tier := range spec.Resolutions {
			for _, ratio := range spec.Ratios {
				m.Sizes = append(m.Sizes, ccSizes[tier][slices.Index(ccRatios, ratio)])
			}
		}
		return m
	}
	switch id {
	case MuseVideoModel:
		m.Provider = "muse"
		m.ReferenceKinds = append(m.ReferenceKinds, "file")
		m.MuseOptions = &VideoStudioMuseOptions{
			ResolutionMaxBytes: 64,
			ExtraMaxBytes:      4096,
			TimeoutMax:         600,
			NativeSizeMaxBytes: 64,
			VideoModes:         []string{"edit", "extend"},
		}
		m.Label = "Muse"
		m.DurationMode = VideoStudioDurationSelectable
		m.MinSeconds, m.MaxSeconds, m.DefaultSeconds = MuseVideoMinSeconds, MuseVideoMaxSeconds, MuseVideoDefaultSeconds
		m.Sizes = []string{"16:9", "9:16", "1:1", "4:3", "3:4", "21:9"}
	case GoodPutH3Model:
		m.Provider = "h3"
		m.Label = "H3"
		m.SupportsFrames = true
		m.MinSeconds = 4
		m.Sizes = []string{"1344x768", "768x1344", "768x768", "1024x768", "768x1024", "1536x672"}
	case GoodPutH3FastModel:
		// Preserve the distinct legacy variant's metadata without offering a new
		// Fast entry in the session catalogue or routing it as standard H3.
		m.Provider = "h3"
		m.Label = "H3 Fast"
		m.SupportsFrames = true
		m.SupportsSeed = true
		m.MinSeconds = 5
		m.MaxSeconds = 14
		m.Sizes = []string{"1344x768", "768x1344"}
	case KlingVideoModel:
		m.Provider = "kling"
		m.Label = "可灵 3.0"
		m.SupportsFrames = true
		m.MinSeconds = 5
		m.MaxReferences = 0
		m.ReferenceKinds = []string{"image"}
		m.Sizes = []string{"1280x720", "720x1280", "720x720"}
	default:
		if spec, ok := DigitalHumanModelSpecFor(id); ok {
			m.ID = spec.ID
			m.Provider = VideoLaneDigitalHuman
			m.Family = VideoLaneDigitalHuman
			m.Label = spec.Label
			m.Tags = slices.Clone(spec.Tags)
			m.BestFor = spec.BestFor
			m.Recommended = spec.Recommended
			m.DisplayPriority = spec.DisplayPriority
			m.PriceTiers = slices.Clone(spec.PriceTiers)
			m.BillingStrategy = "per_second"
			m.SupportsMedia = true
			m.SupportsPlateVideo = spec.SupportsPlateVideo
			m.SupportsPortraitImage = spec.SupportsPortraitImage
			m.CropModes = slices.Clone(spec.CropModes)
			m.DefaultCropMode = spec.DefaultCropMode
			m.MinSeconds = DigitalHumanMinSeconds
			m.MaxSeconds = DigitalHumanMaxSeconds
			m.DefaultSeconds = DigitalHumanDefaultSeconds
			m.Sizes = slices.Clone(spec.Sizes)
			m.DefaultSize = spec.DefaultSize
			m.LongClipThresholdSeconds, m.LongClipSurchargeMultiplier = digitalHumanPricingParams(nil, id)
			m.MaxReferenceVideos = 1
			m.MaxReferenceAudios = 1
			if !spec.SupportsPlateVideo {
				m.MaxReferenceVideos = 0
				m.MaxReferenceImages = 1
				m.ReferenceKinds = []string{"image", "audio"}
			} else if spec.SupportsPortraitImage {
				m.MaxReferenceImages = 1
				m.ReferenceKinds = []string{"video", "image", "audio"}
			} else {
				m.MaxReferenceImages = 0
				m.ReferenceKinds = []string{"video", "audio"}
			}
			m.MaxReferences = 2
			m.MaxPromptChars = 2000
			if spec.ID == DigitalHumanModelAria {
				m.MaxPromptChars = 1200
			}
		} else if spec, ok := goodPutWanSpec(id); ok {
			m.Provider = "wan"
			m.Label = spec.label
			m.MinSeconds, m.MaxSeconds, m.DefaultSeconds = spec.minSeconds, spec.maxSeconds, spec.defaultSeconds
			m.SupportsFrames = spec.supportsFrames
			m.SupportsSeed = true
			m.SupportsAudio = spec.supportsAudio
			m.SupportsWatermark = true
			m.SupportsPromptExtend = true
			m.MaxReferences = spec.maxReferences
			if len(spec.referenceKinds) > 0 {
				m.ReferenceKinds = slices.Clone(spec.referenceKinds)
			} else {
				m.ReferenceKinds = nil
			}
			for _, tier := range spec.tiers {
				m.Sizes = append(m.Sizes, tier.sizes[:]...)
			}
		}
	}
	return m
}

// QuoteFor uses the default-size quote only when the caller omitted size, or
// when all advertised sizes share the same pricing table.
func (m VideoStudioModel) QuoteFor(size string, seconds int) (float64, bool) {
	quotes := m.Quotes
	if m.SizeQuotes != nil && size != "" {
		quotes = m.SizeQuotes[size]
	}
	amount := quotes[seconds]
	return amount, finitePositiveVideoCost(amount)
}

// Listing is advisory. A fresh catalogue is compared on submit, then shared key admission and the media gateway run.
func (s *OpenAIGatewayService) VideoStudioModels(ctx context.Context, keys []*APIKey) ([]VideoStudioModel, error) {
	var wallets []videoCatalogueWallet
	for _, k := range keys {
		if k == nil || k.Group == nil || k.GroupID == nil || k.Group.ID != *k.GroupID || k.User == nil || k.User.ID != k.UserID || !k.User.IsActive() || !k.IsActive() || k.IsExpired() || k.IsQuotaExhausted() {
			continue
		}
		g := k.Group
		if !g.IsActive() || g.IsSubscriptionType() || !GroupAllowsImageGeneration(g) || !studioWalletAccess(s.cfg, k.User, g) {
			continue
		}
		factor, err := s.freshStudioVideoRate(ctx, k)
		if err != nil {
			return nil, err
		}
		wallets = append(wallets, videoCatalogueWallet{k, factor})
	}
	return s.videoStudioModels(ctx, wallets)
}

func (s *OpenAIGatewayService) videoStudioModels(ctx context.Context, wallets []videoCatalogueWallet) ([]VideoStudioModel, error) {
	return s.videoStudioModelsWithAvailability(ctx, wallets, nil)
}

func (s *OpenAIGatewayService) videoStudioModelsWithAvailability(ctx context.Context, wallets []videoCatalogueWallet, unavailable *[]CreativeUnavailableModel) ([]VideoStudioModel, error) {
	out := []VideoStudioModel{}
	seen := map[string]bool{}
	accountsByGroup, err := s.videoCatalogueAccounts(ctx, wallets)
	if err != nil {
		return nil, err
	}
	for _, w := range wallets {
		k := w.key
		g := k.Group
		for _, id := range studioCatalogue() {
			if seen[id] || !s.StudioModelGroup(g, id) || (id == KlingVideoModel && !s.CanSubmitKlingVideo(g)) ||
				(IsGoodPutWanVideoModel(id) && !s.CanSubmitGoodPutVideo(g)) {
				continue
			}
			if IsCCVideoModel(id) {
				t := ccPriceTable(g, id, w.factor, accountsByGroup[g.ID])
				m := t.catalogue(k)
				if probe, _ := ctx.Value(ccSubmissionKey{}).(*ccSubmissionProbe); probe != nil && probe.model == id {
					d := t.resolveWithDecision(probe.size, probe.seconds, probe.video)
					if len(m.Sizes) > 0 || d.BlockedByMarginFloor {
						probe.decision = d
					}
				}
				if len(m.Sizes) > 0 {
					out = append(out, m)
					seen[id] = true
				} else if unavailable != nil {
					// Only diagnose an outage if the same delegated wallet, account
					// mapping and tariff could actually serve a baseline SKU.
					delisted, cooling := CCVideoUpstreamStatus(id)
					if (delisted || cooling) && len(ccPriceTableForSKUs(g, id, w.factor, accountsByGroup[g.ID], currentRegistry().skus[id]).catalogue(k).Sizes) > 0 {
						reason := "upstream_delisted"
						if cooling {
							reason = "upstream_cooling"
						}
						*unavailable = append(*unavailable, CreativeUnavailableModel{ID: id, Reason: reason})
						seen[id] = true
					}
				}
				continue
			}
			if IsDigitalHumanVideoModel(id) {
				if !s.CanSubmitDigitalHumanVideo(g, id) {
					continue
				}
				m := studioModel(id)
				m.KeyID = k.ID
				m.GroupID = g.ID
				if !s.priceVideoStudioModel(ctx, k, &m, w.factor) {
					continue
				}
				out = append(out, m)
				seen[id] = true
				continue
			}
			mapped := slices.ContainsFunc(accountsByGroup[g.ID], func(a VideoStudioCatalogueAccount) bool {
				if !a.IsSchedulable() {
					return false
				}
				switch id {
				case MuseVideoModel:
					return a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityMuseVideo) && a.GetModelMapping()[id] == id
				case GoodPutH3Model:
					return (a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityGoodPutVideo) && a.GetModelMapping()[id] == id) ||
						(s.PreferWorkBuddyVideoH3(g) && s.workBuddyVideoAccountMatches(&a.Account, id, a.HasAPIKey))
				case KlingVideoModel:
					return s.workBuddyVideoAccountMatches(&a.Account, id, a.HasAPIKey)
				default:
					if IsGoodPutWanVideoModel(id) {
						return a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityGoodPutVideo) && a.GetModelMapping()[id] == id
					}
				}
				return false
			})
			if !mapped {
				continue
			}
			if (id == MuseVideoModel && !s.HasMuseVideoPrice(ctx, k)) || (IsGoodPutVideoModel(id) && !s.HasGoodPutVideoPrice(ctx, k, id)) ||
				(id == KlingVideoModel && !s.HasKlingVideoPrice(ctx, k)) {
				continue
			}
			m := studioModel(id)
			m.KeyID = k.ID
			m.GroupID = g.ID
			if !s.priceVideoStudioModel(ctx, k, &m, w.factor) {
				continue
			}
			out = append(out, m)
			seen[id] = true
		}
		if len(out) == len(studioCatalogue()) {
			break
		}
	}
	// Wallets can contribute disjoint subsets of the registry catalogue.
	sortVideoModels(out, currentRegistry(), func(m *VideoStudioModel) string { return m.ID })
	return out, nil
}

// quoteVideoTierAmount computes a single non-CC video tier quote at ledger 8-decimal precision.
// Shared by priceVideoStudioModel and Model Plaza media projection so quotes stay single-sourced.
func quoteVideoTierAmount(rawRate float64, seconds int, factor, consumption float64, policy PricingCurrencySettings, k *APIKey) (float64, string) {
	if seconds <= 0 {
		return 0, ""
	}
	return quoteVideoTierAmountFloat(rawRate, float64(seconds), factor, consumption, policy, k)
}

func quoteVideoTierAmountFloat(rawRate, effectiveSeconds, factor, consumption float64, policy PricingCurrencySettings, k *APIKey) (float64, string) {
	if !finitePositiveVideoCost(rawRate) || !finitePositiveVideoCost(factor) || !finitePositiveVideoCost(effectiveSeconds) {
		return 0, ""
	}
	cost := mediaUnitCost(rawRate*effectiveSeconds, factor)
	applyConsumptionMultiplier(cost, consumption)
	settleCostWithPolicy(cost, policy)
	finalizeUsageCurrency(cost, k, false)
	return QuantizeUsageBillingAmount(cost.ActualCost), costCurrency(cost)
}

func (s *OpenAIGatewayService) priceVideoStudioModel(ctx context.Context, k *APIKey, m *VideoStudioModel, factor float64) bool {
	if !finitePositiveVideoCost(factor) {
		return false
	}
	// Admission above requires an explicit group price. A group video card
	// wins over the legacy group rates except for Wan's exact model/tier map.
	// No channel fallback or inferred default can create a Studio quote.
	var card *ResolvedPricing
	consumption := 1.0
	if !IsGoodPutWanVideoModel(m.ID) && s.resolver != nil {
		if id := videoGroupPricingModel(k.Group, m.ID); id != "" {
			r := s.resolveOpenAIChannelPricing(ctx, id, k)
			if r != nil && r.Source == PricingSourceGroup && r.Mode == BillingModeVideo {
				card = r
				consumption = s.billingService.modelConsumptionMultiplier(m.ID)
			}
		}
	}
	policy := s.billingService.currentCurrencyPolicy()
	quoteTier := func(tier string) (map[int]float64, bool) {
		var rate float64
		if card != nil {
			rate = resolvedRequestUnitPrice(card, CostInput{SizeTier: tier, Resolver: s.resolver})
		} else if v := k.Group.GetVideoPriceForModel(m.ID, tier); v != nil {
			rate = *v
		}
		if !finitePositiveVideoCost(rate) {
			return nil, false
		}
		quotes := make(map[int]float64, m.MaxSeconds-m.MinSeconds+1)
		for n := m.MinSeconds; n <= m.MaxSeconds; n++ {
			amount, unit := quoteVideoTierAmount(rate, n, factor, consumption, policy, k)
			if !finitePositiveVideoCost(amount) || (m.Currency != "" && m.Currency != unit) {
				return nil, false
			}
			m.Currency = unit
			quotes[n] = amount
		}
		return quotes, true
	}
	var priceTable any
	if m.ID == MuseVideoModel {
		strategy, _, _, ok := museVideoGroupPricing(k.Group)
		if !ok {
			return false
		}
		m.BillingStrategy = strategy
		quotes := make(map[int]float64, m.MaxSeconds-m.MinSeconds+1)
		for n := m.MinSeconds; n <= m.MaxSeconds; n++ {
			cost := s.calculateOpenAIVideoCost(ctx, MuseVideoModel, k, &OpenAIForwardResult{
				VideoCount: 1, VideoDurationSeconds: n, VideoResolution: VideoBillingResolution720P,
			}, factor)
			finalizeUsageCurrency(cost, k, false)
			amount := QuantizeUsageBillingAmount(cost.ActualCost)
			unit := costCurrency(cost)
			if !finitePositiveVideoCost(amount) || (m.Currency != "" && m.Currency != unit) {
				return false
			}
			m.Currency = unit
			quotes[n] = amount
		}
		m.Quotes = quotes
		priceTable = []any{strategy, m.Quotes}
	} else if spec, ok := DigitalHumanModelSpecFor(m.ID); ok {
		longThreshold, longMult := digitalHumanPricingParams(s.cfg, m.ID)
		m.LongClipThresholdSeconds = longThreshold
		m.LongClipSurchargeMultiplier = longMult
		m.SizeQuotes = make(map[string]map[int]float64, len(spec.Sizes))
		for _, size := range spec.Sizes {
			tier := DigitalHumanTierForSize(m.ID, size)
			rate := s.resolveDigitalHumanRawRate(ctx, k, m.ID, tier)
			if !finitePositiveVideoCost(rate) {
				return false
			}
			quotes := make(map[int]float64, m.MaxSeconds-m.MinSeconds+1)
			for n := m.MinSeconds; n <= m.MaxSeconds; n++ {
				effectiveSec := DigitalHumanEffectiveBilledSeconds(n, longThreshold, longMult)
				amount, unit := quoteVideoTierAmountFloat(rate, effectiveSec, factor, consumption, policy, k)
				if !finitePositiveVideoCost(amount) || (m.Currency != "" && m.Currency != unit) {
					return false
				}
				m.Currency = unit
				quotes[n] = amount
			}
			m.SizeQuotes[size] = quotes
		}
		m.Quotes = m.SizeQuotes[spec.DefaultSize]
		priceTable = []any{spec.DefaultSize, m.SizeQuotes}
	} else if spec, ok := goodPutWanSpec(m.ID); ok {
		m.SizeQuotes = make(map[string]map[int]float64, len(m.Sizes))
		for _, tier := range spec.tiers {
			quotes, ok := quoteTier(tier.resolution)
			if !ok {
				return false
			}
			for _, size := range tier.sizes {
				m.SizeQuotes[size] = quotes
			}
		}
		m.Quotes = m.SizeQuotes[spec.defaultSize]
		priceTable = []any{spec.defaultSize, m.SizeQuotes}
	} else {
		var ok bool
		m.Quotes, ok = quoteTier(VideoBillingResolution720P)
		if !ok {
			return false
		}
		priceTable = m.Quotes
	}
	prices, err := json.Marshal(priceTable)
	if err != nil {
		return false
	}
	quoteID := func(id string) string {
		sum := sha256.Sum256([]byte(fmt.Sprintf("%d:%d:%d:%s:%s:%s", k.UserID, k.ID, k.Group.ID, id, m.Currency, prices)))
		return hex.EncodeToString(sum[:])
	}
	m.QuoteID = quoteID(m.ID)
	// Recompute old revisions from the same fresh prices and wallet, never trust a stale quote.
	if aliases := DigitalHumanModelAliases(m.ID); len(aliases) == 2 {
		m.legacyDigitalHumanQuoteID = quoteID(aliases[1])
	}
	return true
}

type videoStudioQuoteKey struct{}

type videoStudioQuote struct {
	requestID string
	amount    float64
	currency  string
}

func WithVideoStudioQuote(ctx context.Context, amount float64, currency string) context.Context {
	return context.WithValue(ctx, videoStudioQuoteKey{}, videoStudioQuote{amount: amount, currency: currency})
}
func WithVideoStudioSubmission(ctx context.Context, id string, amount float64, currency string) context.Context {
	return context.WithValue(ctx, videoStudioQuoteKey{}, videoStudioQuote{requestID: id, amount: amount, currency: currency})
}
func acceptsStudioQuote(ctx context.Context, amount float64, currency string) bool {
	expected, studio := ctx.Value(videoStudioQuoteKey{}).(videoStudioQuote)
	return !studio || (finitePositiveVideoCost(expected.amount) && expected.amount == amount && expected.currency == currency)
}
func (s *OpenAIGatewayService) StudioMuseQuoteMatches(ctx context.Context, k *APIKey, seconds int) bool {
	if ctx.Value(videoStudioQuoteKey{}) == nil {
		return true
	}
	k = s.apiKeyWithFreshGroupMediaPricing(ctx, k)
	if k == nil || k.Group == nil || k.GroupID == nil {
		return false
	}
	factor, err := s.freshStudioVideoRate(ctx, k)
	if err != nil {
		return false
	}
	cost := s.calculateOpenAIVideoCost(ctx, MuseVideoModel, k, &OpenAIForwardResult{VideoCount: 1, VideoDurationSeconds: seconds, VideoResolution: VideoBillingResolution720P}, factor)
	finalizeUsageCurrency(cost, k, false)
	return acceptsStudioQuote(ctx, QuantizeUsageBillingAmount(cost.ActualCost), costCurrency(cost))
}
