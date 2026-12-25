package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const mediaStudioPolicySetting = "media_studio_model_policy"

const mediaStudioH3OfficialTier = "768p"

type MediaStudioKind string

const (
	MediaStudioImage      MediaStudioKind = "image"
	MediaStudioVideo      MediaStudioKind = "video"
	MediaStudioAudio      MediaStudioKind = "audio"
	MediaStudioVoiceClone MediaStudioKind = "voice_clone"
)

type MediaStudioPriceUnit string

const (
	MediaStudioPerImage  MediaStudioPriceUnit = "image"
	MediaStudioPerSecond MediaStudioPriceUnit = "second"
	MediaStudioPerVideo  MediaStudioPriceUnit = "video"
)

// Official source prices are display-only and must never enter a wallet debit.
type MediaStudioOfficialPrice struct {
	Amount     float64              `json:"amount"`
	Currency   string               `json:"currency"`
	Unit       MediaStudioPriceUnit `json:"unit"`
	SourceName string               `json:"source_name"`
	SourceURL  string               `json:"source_url"`
	VerifiedOn string               `json:"verified_on"`
}

type MediaStudioModelPolicy struct {
	PlazaStatus      string                              `json:"plaza_status,omitempty"`
	ReplacementModel string                              `json:"replacement_model,omitempty"`
	PlazaNoticeUntil string                              `json:"plaza_notice_until,omitempty"`
	Disabled         bool                                `json:"disabled"`
	OfficialPrices   map[string]MediaStudioOfficialPrice `json:"official_prices"`
}

func (p MediaStudioModelPolicy) IsPaused() bool {
	return p.Disabled || p.PlazaStatus == MediaPlazaAvailabilityDelisted
}

func (p MediaStudioModelPolicy) validPlaza(kind MediaStudioKind, model string) bool {
	if kind != MediaStudioVideo {
		return p.PlazaStatus == "" && p.ReplacementModel == "" && p.PlazaNoticeUntil == ""
	}
	switch p.PlazaStatus {
	case "", "auto", "hidden", MediaPlazaAvailabilityDelisted:
	default:
		return false
	}
	if p.ReplacementModel != "" && (!mediaStudioModelID.MatchString(p.ReplacementModel) || strings.EqualFold(p.ReplacementModel, model)) {
		return false
	}
	if p.PlazaNoticeUntil != "" {
		_, err := time.Parse(time.DateOnly, p.PlazaNoticeUntil)
		return err == nil
	}
	return true
}

type MediaStudioPolicy struct {
	Image      map[string]MediaStudioModelPolicy `json:"image"`
	Video      map[string]MediaStudioModelPolicy `json:"video"`
	Audio      map[string]MediaStudioModelPolicy `json:"audio,omitempty"`
	VoiceClone map[string]MediaStudioModelPolicy `json:"voice_clone,omitempty"`
}

type MediaStudioPolicySnapshot struct {
	Revision string            `json:"revision"`
	Models   MediaStudioPolicy `json:"models"`
}

type MediaStudioPolicyChange struct {
	ExpectedRevision string
	Kind             MediaStudioKind
	Model            string
	Policy           MediaStudioModelPolicy
}

var (
	ErrMediaStudioPolicyInvalid = infraerrors.BadRequest("MEDIA_STUDIO_POLICY_INVALID", "Invalid model or official reference price")
	ErrMediaStudioPolicyChanged = infraerrors.Conflict("MEDIA_STUDIO_POLICY_CHANGED", "Model settings have changed; reload before saving")
	ErrMediaStudioModelDisabled = infraerrors.Forbidden("MEDIA_STUDIO_MODEL_DISABLED", "This model is paused for new workspace jobs")
	mediaStudioModelID          = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._/:-]{0,127}$`)
)

func (p MediaStudioPolicy) Model(kind MediaStudioKind, model string) MediaStudioModelPolicy {
	model = normalizeChannelPricingModelName(model)
	switch kind {
	case MediaStudioImage:
		return p.Image[model]
	case MediaStudioVideo:
		if IsDigitalHumanVideoModel(model) {
			for _, id := range DigitalHumanModelAliases(model) {
				if policy, ok := p.Video[id]; ok {
					return policy
				}
			}
		}
		return p.Video[model]
	case MediaStudioAudio:
		return p.Audio[model]
	case MediaStudioVoiceClone:
		return p.VoiceClone[model]
	default:
		return MediaStudioModelPolicy{}
	}
}

func (p MediaStudioPolicy) applyDefaults() {
	const aliyunBeijing = "阿里云百炼（华北 2 · 北京）"
	for _, seed := range []struct {
		models                    map[string]MediaStudioModelPolicy
		id, source, documentation string
		unit                      MediaStudioPriceUnit
		prices                    map[string]float64
	}{
		{p.Video, GoodPutWanVideoModel, aliyunBeijing, "https://help.aliyun.com/zh/model-studio/wan3-0-video",
			MediaStudioPerSecond, map[string]float64{"480p": 0.30, "720p": 0.60, "1080p": 1.20}},
		{p.Video, GoodPutWanVideoPrimeModel, aliyunBeijing, "https://help.aliyun.com/zh/model-studio/wan3-0-video",
			MediaStudioPerSecond, map[string]float64{"480p": 0.45, "720p": 0.90, "1080p": 1.80}},
		{p.Video, GoodPutWan27T2VModel, aliyunBeijing, "https://help.aliyun.com/zh/model-studio/wan2-7-video",
			MediaStudioPerSecond, map[string]float64{"720p": 0.60, "1080p": 1.00}},
		{p.Video, GoodPutWan27I2VModel, aliyunBeijing, "https://help.aliyun.com/zh/model-studio/wan2-7-video",
			MediaStudioPerSecond, map[string]float64{"720p": 0.60, "1080p": 1.00}},
		{p.Video, GoodPutWan27R2VModel, aliyunBeijing, "https://help.aliyun.com/zh/model-studio/wan2-7-video",
			MediaStudioPerSecond, map[string]float64{"720p": 0.60, "1080p": 1.00}},
		{p.Video, GoodPutH3Model, "MiniMax 开放平台（中国大陆）", "https://platform.minimax.cn/docs/pricing/overview",
			MediaStudioPerSecond, map[string]float64{mediaStudioH3OfficialTier: 0.50}},
		{p.Image, "wan2.7-image", aliyunBeijing, "https://help.aliyun.com/zh/model-studio/wan2-7-image",
			MediaStudioPerImage, map[string]float64{"1K": 0.20, "2K": 0.20}},
		{p.Image, "wan2.7-image-pro", aliyunBeijing, "https://help.aliyun.com/zh/model-studio/wan2-7-image-pro",
			MediaStudioPerImage, map[string]float64{"1K": 0.50, "2K": 0.50}},
	} {
		if _, overridden := seed.models[seed.id]; overridden {
			continue
		}
		prices := make(map[string]MediaStudioOfficialPrice, len(seed.prices))
		for tier, amount := range seed.prices {
			prices[tier] = MediaStudioOfficialPrice{
				Amount: amount, Currency: PricingCurrencyCNY, Unit: seed.unit,
				SourceName: seed.source, SourceURL: seed.documentation, VerifiedOn: "2026-11-22",
			}
		}
		seed.models[seed.id] = MediaStudioModelPolicy{OfficialPrices: prices}
	}
}

func mediaStudioPriceUnit(kind MediaStudioKind, model, tier string) MediaStudioPriceUnit {
	switch kind {
	case MediaStudioAudio:
		if tier == "default" {
			return "million_chars"
		}
	case MediaStudioVoiceClone:
		if tier == "default" {
			return "enrollment"
		}
	case MediaStudioImage:
		if _, ok := batchImageModelPlatform(model); ok && (tier == "1K" || tier == "2K" || tier == "4K") {
			return MediaStudioPerImage
		}
	case MediaStudioVideo:
		if slices.Contains(mediaStudioVideoOfficialTiers(model), tier) {
			if model == MuseVideoModel {
				return MediaStudioPerVideo
			}
			return MediaStudioPerSecond
		}
	}
	return ""
}

func mediaStudioVideoOfficialTiers(model string) []string {
	if spec, ok := currentRegistry().models[model]; ok && (spec.orderable() || spec.Status == "delisted") {
		return slices.Clone(spec.Resolutions)
	}
	if spec, ok := goodPutWanSpec(model); ok {
		tiers := make([]string, 0, len(spec.tiers))
		// Keep canonical ascending resolution order (480p, 720p, 1080p).
		for _, res := range []string{VideoBillingResolution480P, VideoBillingResolution720P, VideoBillingResolution1080P} {
			for _, tier := range spec.tiers {
				if tier.resolution == res {
					tiers = append(tiers, res)
				}
			}
		}
		return tiers
	}
	if spec, ok := DigitalHumanModelSpecFor(model); ok {
		return slices.Clone(spec.PriceTiers)
	}
	switch model {
	case GoodPutH3Model:
		return []string{mediaStudioH3OfficialTier}
	case KlingVideoModel:
		return []string{VideoBillingResolution720P}
	case MuseVideoModel:
		return []string{"default"}
	default:
		return nil
	}
}

func (c MediaStudioPolicyChange) valid() bool {
	if !mediaStudioModelID.MatchString(c.Model) || c.Model != normalizeChannelPricingModelName(c.Model) || c.Policy.OfficialPrices == nil || !c.Policy.validPlaza(c.Kind, c.Model) {
		return false
	}
	if c.Kind == MediaStudioImage {
		if _, ok := batchImageModelPlatform(c.Model); !ok {
			return false
		}
	} else if c.Kind == MediaStudioAudio || c.Kind == MediaStudioVoiceClone {
		if !IsAudioWalletTTSModel(c.Model) {
			return false
		}
	} else if c.Kind != MediaStudioVideo || !isVideoStudioCatalogueModel(c.Model) && currentRegistry().models[c.Model].Status != "delisted" {
		return false
	}
	for tier, price := range c.Policy.OfficialPrices {
		unit := mediaStudioPriceUnit(c.Kind, c.Model, tier)
		if unit == "" || !price.valid(unit) {
			return false
		}
	}
	return true
}

func (p MediaStudioOfficialPrice) valid(unit MediaStudioPriceUnit) bool {
	if !finitePositiveVideoCost(p.Amount) || p.Unit != unit || (p.Currency != PricingCurrencyCNY && p.Currency != PricingCurrencyUSD) ||
		strings.TrimSpace(p.SourceName) == "" || len(p.SourceName) > 160 || len(p.SourceURL) > 512 {
		return false
	}
	parsed, err := url.Parse(p.SourceURL)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil || parsed.RawQuery != "" {
		return false
	}
	_, err = time.Parse(time.DateOnly, p.VerifiedOn)
	return err == nil
}

func (s *SettingService) readMediaStudioPolicy(ctx context.Context) (MediaStudioPolicySnapshot, string, error) {
	raw, err := s.settingRepo.GetValue(ctx, mediaStudioPolicySetting)
	if err != nil && !errors.Is(err, ErrSettingNotFound) {
		return MediaStudioPolicySnapshot{}, "", fmt.Errorf("read media studio model policy: %w", err)
	}
	snapshot, err := decodeMediaStudioPolicy(raw)
	return snapshot, raw, err
}

func decodeMediaStudioPolicy(raw string) (MediaStudioPolicySnapshot, error) {
	var snapshot MediaStudioPolicySnapshot
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &snapshot.Models); err != nil {
			return snapshot, fmt.Errorf("decode media studio model policy: %w", err)
		}
	}
	if snapshot.Models.Image == nil {
		snapshot.Models.Image = make(map[string]MediaStudioModelPolicy)
	}
	if snapshot.Models.Video == nil {
		snapshot.Models.Video = make(map[string]MediaStudioModelPolicy)
	}
	for model, policy := range snapshot.Models.Video {
		if !policy.validPlaza(MediaStudioVideo, model) {
			return snapshot, ErrMediaStudioPolicyInvalid
		}
	}
	snapshot.Revision = mediaStudioPolicyRevision(raw)
	return snapshot, nil
}

func (s *SettingService) MediaStudioPolicy(ctx context.Context) (MediaStudioPolicySnapshot, error) {
	snapshot, _, err := s.readMediaStudioPolicy(ctx)
	if err == nil {
		snapshot.Models.applyDefaults()
	}
	return snapshot, err
}

func (s *SettingService) UpdateMediaStudioPolicy(ctx context.Context, change MediaStudioPolicyChange) (MediaStudioPolicySnapshot, error) {
	if change.Kind == MediaStudioVideo && IsDigitalHumanVideoModel(change.Model) {
		change.Model = CanonicalDigitalHumanModel(change.Model)
	}
	if !change.valid() {
		return MediaStudioPolicySnapshot{}, ErrMediaStudioPolicyInvalid
	}
	snapshot, before, err := s.readMediaStudioPolicy(ctx)
	if err != nil {
		return MediaStudioPolicySnapshot{}, err
	}
	if snapshot.Revision != change.ExpectedRevision {
		return MediaStudioPolicySnapshot{}, ErrMediaStudioPolicyChanged
	}
	models := snapshot.Models.Video
	if change.Kind == MediaStudioAudio {
		if snapshot.Models.Audio == nil {
			snapshot.Models.Audio = map[string]MediaStudioModelPolicy{}
		}
		models = snapshot.Models.Audio
	}
	if change.Kind == MediaStudioVoiceClone {
		if snapshot.Models.VoiceClone == nil {
			snapshot.Models.VoiceClone = map[string]MediaStudioModelPolicy{}
		}
		models = snapshot.Models.VoiceClone
	}
	if change.Kind == MediaStudioImage {
		models = snapshot.Models.Image
	}
	if _, exists := models[change.Model]; !exists && len(models) >= 128 {
		return MediaStudioPolicySnapshot{}, ErrMediaStudioPolicyInvalid
	}
	models[change.Model] = change.Policy
	encoded, err := json.Marshal(snapshot.Models)
	if err != nil {
		return MediaStudioPolicySnapshot{}, fmt.Errorf("encode media studio model policy: %w", err)
	}
	repo, ok := s.settingRepo.(interface {
		CompareAndSet(context.Context, string, string, string) (bool, error)
	})
	if !ok {
		return MediaStudioPolicySnapshot{}, errors.New("media studio policy updates unavailable")
	}
	// Materialize the detached display snapshot before the write. Publish only
	// after CAS succeeds, in the same order as successful local writes.
	display, err := decodeMediaStudioPolicy(string(encoded))
	if err != nil {
		return MediaStudioPolicySnapshot{}, err
	}
	display.Models.applyDefaults()
	s.mediaCatalogueMu.Lock()
	defer s.mediaCatalogueMu.Unlock()
	saved, err := repo.CompareAndSet(ctx, mediaStudioPolicySetting, before, string(encoded))
	if err != nil {
		return MediaStudioPolicySnapshot{}, fmt.Errorf("save media studio model policy: %w", err)
	}
	if !saved {
		return MediaStudioPolicySnapshot{}, ErrMediaStudioPolicyChanged
	}
	s.mediaCatalogueDisplay = display
	s.mediaCatalogueUntil = time.Now().Add(time.Minute)
	snapshot.Revision = mediaStudioPolicyRevision(string(encoded))
	snapshot.Models.applyDefaults()
	return snapshot, nil
}

// CurrentMediaCatalogueDisplay fences video quotes against the shared setting,
// including a save on another serving slot. No TTL can mask a pause or edit.
func (s *SettingService) CurrentMediaCatalogueDisplay(ctx context.Context) (MediaStudioPolicySnapshot, error) {
	s.mediaCatalogueMu.Lock()
	before := s.mediaCatalogueDisplay.Revision
	s.mediaCatalogueMu.Unlock()
	raw, err := s.settingRepo.GetValue(ctx, mediaStudioPolicySetting)
	if err != nil && !errors.Is(err, ErrSettingNotFound) {
		return MediaStudioPolicySnapshot{}, err
	}
	s.mediaCatalogueMu.Lock()
	defer s.mediaCatalogueMu.Unlock()
	if s.mediaCatalogueDisplay.Revision == mediaStudioPolicyRevision(raw) {
		return s.mediaCatalogueDisplay, nil
	}
	v, err := decodeMediaStudioPolicy(raw)
	if err != nil {
		return MediaStudioPolicySnapshot{}, err
	}
	v.Models.applyDefaults()
	if s.mediaCatalogueDisplay.Revision == before {
		s.mediaCatalogueDisplay = v
		s.mediaCatalogueUntil = time.Now().Add(time.Minute)
	}
	return v, nil
}

// MediaCatalogueDisplay caches configured labels/prices/visibility only; never user grants or generation quotes.
func (s *SettingService) MediaCatalogueDisplay(ctx context.Context) (MediaStudioPolicySnapshot, error) {
	s.mediaCatalogueMu.Lock()
	defer s.mediaCatalogueMu.Unlock()
	if time.Now().Before(s.mediaCatalogueUntil) {
		return s.mediaCatalogueDisplay, nil
	}
	value, err := s.MediaStudioPolicy(ctx)
	if err == nil {
		s.mediaCatalogueDisplay = value
		s.mediaCatalogueUntil = time.Now().Add(time.Minute) // another serving instance may have edited the shared setting
	}
	return value, err
}

func mediaStudioPolicyRevision(raw string) string {
	digest := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(digest[:])
}
