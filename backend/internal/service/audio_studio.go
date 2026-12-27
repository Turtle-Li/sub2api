package service

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	CanvasAudioKindTTS    = "tts"
	CanvasAudioKindBGM    = "bgm"
	CanvasAudioKindSFX    = "sfx"
	CanvasAudioKindUpload = "upload"

	CanvasAudioSourceTTSGenerated   = "tts_generated"
	CanvasAudioSourcePresetLibrary  = "preset_library"
	CanvasAudioSourceUserUpload     = "user_upload"
	CanvasAudioSourceAIBGMGenerated = "ai_bgm_generated"

	CanvasAudioStatusPending    = "pending"
	CanvasAudioStatusProcessing = "processing"
	CanvasAudioStatusCompleted  = "completed"
	CanvasAudioStatusFailed     = "failed"

	AudioStudioMaxTTSTextRunes   = 1200
	AudioStudioMaxTitleRunes     = 160
	AudioStudioMaxUploadBytes    = 20 << 20 // 20 MiB
	AudioStudioMaxGeneratedBytes = 32 << 20 // 32 MiB
	AudioStudioDefaultRetention  = 30 * 24 * time.Hour
	AudioStudioDefaultListLimit  = 60
	AudioStudioMaxListLimit      = 200
)

var (
	ErrAudioAssetNotFound         = errors.New("音频资产不存在或不可访问")
	ErrAudioAssetStateConflict    = errors.New("音频资产状态已变更")
	ErrAudioAssetInvalid          = errors.New("音频请求参数无效")
	ErrAudioAssetUnsupportedMedia = errors.New("仅支持 MP3、WAV、M4A、OGG 或 FLAC 音频文件")
	ErrAudioAssetTooLarge         = errors.New("音频文件超过大小限制")
	ErrAudioStorageUnavailable    = errors.New("音频存储服务暂不可用")
	ErrBGMProviderNotConfigured   = errors.New("当前尚未接入 AI BGM 生成模型，已预留扩展槽位")
)

type CanvasAudioMetadata struct {
	PresetTag      string             `json:"preset_tag,omitempty"`
	BGMMode        string             `json:"bgm_mode,omitempty"`
	BatchID        string             `json:"batch_id,omitempty"`
	TakeLabel      string             `json:"take_label,omitempty"`
	SiblingAssetID string             `json:"sibling_asset_id,omitempty"`
	FromSparePool  bool               `json:"from_spare_pool,omitempty"`
	EnergyCurve    []float64          `json:"energy_curve,omitempty"`
	IntroMS        int                `json:"intro_ms,omitempty"`
	BuildMS        int                `json:"build_ms,omitempty"`
	ClimaxMS       int                `json:"climax_ms,omitempty"`
	Model          string             `json:"model,omitempty"`
	VoiceID        string             `json:"voice_id,omitempty"`
	VoiceName      string             `json:"voice_name,omitempty"`
	Speed          float64            `json:"speed,omitempty"`
	Text           string             `json:"text,omitempty"`
	Prompt         string             `json:"prompt,omitempty"`
	Mood           string             `json:"mood,omitempty"`
	Instrumental   *bool              `json:"instrumental,omitempty"`
	Lyrics         string             `json:"lyrics,omitempty"`
	VocalGender    string             `json:"vocal_gender,omitempty"`
	ProviderID     string             `json:"provider_id,omitempty"`
	UpstreamTask   string             `json:"upstream_task_id,omitempty"`
	NodeID         string             `json:"node_id,omitempty"`
	BillableChar   int                `json:"billable_chars,omitempty"`
	ContentSHA256  string             `json:"content_sha256,omitempty"`
	MediaProbe     *MediaStreamProbe  `json:"media_probe,omitempty"`
	TTSTiming      *TTSTimingContract `json:"tts_timing,omitempty"`
}

type CanvasAudioAsset struct {
	ID               string               `json:"id"`
	UserID           int64                `json:"-"`
	BoardID          *string              `json:"board_id,omitempty"`
	Kind             string               `json:"kind"`
	Source           string               `json:"source"`
	Title            string               `json:"title"`
	MimeType         string               `json:"mime_type"`
	DurationMS       int                  `json:"duration_ms"`
	ByteSize         int64                `json:"byte_size"`
	ContentSHA256    string               `json:"content_sha256,omitempty"`
	MediaProbe       *MediaStreamProbe    `json:"media_probe,omitempty"`
	TTSTiming        *TTSTimingContract   `json:"tts_timing,omitempty"`
	MediaRef         *MediaAssetRef       `json:"media_ref,omitempty"`
	StorageKey       string               `json:"-"`
	Status           string               `json:"status"`
	Model            string               `json:"model,omitempty"`
	VoiceID          string               `json:"voice_id,omitempty"`
	Metadata         *CanvasAudioMetadata `json:"metadata,omitempty"`
	BillingRequestID *string              `json:"billing_request_id,omitempty"`
	ErrorMessage     string               `json:"error_message,omitempty"`
	CreatedAt        time.Time            `json:"created_at"`
	UpdatedAt        time.Time            `json:"updated_at"`
	ExpiresAt        *time.Time           `json:"expires_at,omitempty"`
}

// HydrateMediaContract projects persisted audio metadata onto canonical top-level P0 fields
// (content_sha256, media_probe, tts_timing, media_ref) without exposing unfetchable links.
func (a *CanvasAudioAsset) HydrateMediaContract(now time.Time) {
	if a == nil {
		return
	}
	if a.Metadata != nil {
		if sha := NormalizeSHA256Hex(a.Metadata.ContentSHA256); sha != "" {
			a.ContentSHA256 = sha
		} else {
			a.ContentSHA256 = NormalizeSHA256Hex(a.ContentSHA256)
		}
		if a.Metadata.MediaProbe != nil {
			a.MediaProbe = a.Metadata.MediaProbe.Clone()
		}
		if a.Metadata.TTSTiming != nil {
			a.TTSTiming = a.Metadata.TTSTiming.Clone()
		}
	} else {
		a.ContentSHA256 = NormalizeSHA256Hex(a.ContentSHA256)
	}
	if a.ID == "" {
		return
	}
	expired := a.ExpiresAt != nil && !now.Before(*a.ExpiresAt)
	fetchable := a.Status == CanvasAudioStatusCompleted && strings.TrimSpace(a.StorageKey) != "" && !expired
	fetchPath := ""
	if fetchable {
		fetchPath = "/canvases/audio/assets/" + a.ID + "/content"
	}
	ref := &MediaAssetRef{
		ResourceType:  MediaResourceTypeAudio,
		ResourceID:    a.ID,
		TakeID:        a.ID,
		ContentSHA256: a.ContentSHA256,
		ByteSize:      a.ByteSize,
		MimeType:      strings.TrimSpace(a.MimeType),
		Fetchable:     fetchable,
		FetchPath:     fetchPath,
	}
	if a.Metadata != nil {
		ref.BatchID = strings.TrimSpace(a.Metadata.BatchID)
		ref.NodeID = strings.TrimSpace(a.Metadata.NodeID)
		ref.SiblingAssetID = strings.TrimSpace(a.Metadata.SiblingAssetID)
		if lbl := strings.TrimSpace(a.Metadata.TakeLabel); lbl != "" {
			ref.Variant = "take_" + strings.ToLower(lbl)
		}
	}
	a.MediaRef = ref
}

type CanvasAudioAssetFilter struct {
	BoardID string
	Kind    string
	Limit   int
	Offset  int
}

// CanvasAudioAssetStore persists user-scoped audio asset records.
type CanvasAudioAssetStore interface {
	Create(ctx context.Context, asset *CanvasAudioAsset) error
	GetByIDForUser(ctx context.Context, userID int64, assetID string) (*CanvasAudioAsset, error)
	GetByBillingRequestID(ctx context.Context, userID int64, billingRequestID string) (*CanvasAudioAsset, error)
	ListForUser(ctx context.Context, userID int64, filter CanvasAudioAssetFilter) ([]*CanvasAudioAsset, error)
	UpdateStatusAndContent(ctx context.Context, asset *CanvasAudioAsset) error
	DeleteForUser(ctx context.Context, userID int64, assetID string) (*CanvasAudioAsset, error)
}

// CanvasAudioBlobStore stores private audio binaries behind object storage or local disk.
type CanvasAudioBlobStore interface {
	Put(ctx context.Context, key, contentType string, data []byte) error
	Open(ctx context.Context, key string) (io.ReadCloser, int64, string, error)
	Delete(ctx context.Context, key string) error
}

// AudioStudioModel describes a TTS or future AI BGM model exposed to the canvas UI.
type AudioStudioModel struct {
	SparePoolDiscountRatio float64  `json:"spare_pool_discount_ratio,omitempty"`
	ID                     string   `json:"id"`
	Name                   string   `json:"name"`
	Label                  string   `json:"label,omitempty"`
	Recommended            bool     `json:"recommended,omitempty"`
	Tags                   []string `json:"tags,omitempty"`
	BestFor                string   `json:"best_for,omitempty"`
	Provider               string   `json:"provider"` // qwen | openai | gemini | grok | bgm_provider
	GroupID                int64    `json:"group_id,omitempty"`
	GroupName              string   `json:"group_name,omitempty"`
	Platform               string   `json:"platform,omitempty"`
	PricePer1MChars        float64  `json:"price_per_1m_chars,omitempty"`
	PricePerRequest        float64  `json:"price_per_request,omitempty"`
	UnitPrice              *float64 `json:"unit_price,omitempty"`
	PriceUnit              string   `json:"price_unit,omitempty"`
	Currency               string   `json:"currency,omitempty"`
	SupportsSpeed          bool     `json:"supports_speed"`
	SupportsCustomVce      bool     `json:"supports_custom_voice"`
	CharWeightMode         string   `json:"char_weight_mode,omitempty"` // "qwen_han2" | "unicode_rune"
}

type AudioStudioVoiceOption struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Gender      string   `json:"gender,omitempty"`
	Language    string   `json:"language,omitempty"`
	Source      string   `json:"source"`                // "system" | "custom"
	OwnerScope  string   `json:"owner_scope,omitempty"` // "personal" | "team" (for custom voices)
	Provider    string   `json:"provider,omitempty"`
	TargetModel string   `json:"target_model,omitempty"`
	Tags        []string `json:"tags,omitempty"`
}

// AudioStudioPresetTrack describes a built-in royalty-free mood track (populated in M3).
type AudioStudioPresetTrack struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Mood       string `json:"mood"`
	DurationMS int    `json:"duration_ms"`
	PreviewURL string `json:"preview_url,omitempty"`
}

type AudioStudioCatalog struct {
	BGMPresetTags    []AudioStudioBGMPresetTag `json:"bgm_preset_tags"`
	TTSEnabled       bool                      `json:"tts_enabled"`
	BGMEnabled       bool                      `json:"bgm_enabled"`
	VocalSongEnabled bool                      `json:"vocal_song_enabled"`
	Models           []AudioStudioModel        `json:"models"`
	SystemVoices     []AudioStudioVoiceOption  `json:"system_voices"`
	CustomVoices     []AudioStudioVoiceOption  `json:"custom_voices"`
	PresetBGMTracks  []AudioStudioPresetTrack  `json:"preset_bgm_tracks"`
	BGMModels        []AudioStudioModel        `json:"bgm_models"`
	UserBalance      float64                   `json:"user_balance"`
	MaxTextRunes     int                       `json:"max_text_runes"`
	MaxUploadBytes   int64                     `json:"max_upload_bytes"`
}

// BGMGenerationRequest is the standardized request contract for future AI BGM providers (M4).
type BGMGenerationRequest struct {
	PresetTag    string
	Mode         string
	Title        string
	assetID      string
	accounts     []int64
	Model        string
	Prompt       string
	DurationSec  int
	Instrumental bool
	Lyrics       string
	// Omit when unset: the serialized request is also the historical idempotency digest input.
	VocalGender string `json:"vocal_gender,omitempty"`
	Mood        string
	UserID      int64
	RequestID   string
}

type BGMTaskStatus struct {
	Takes        []BGMTake
	Status       string // pending | processing | completed | failed
	AudioBytes   []byte
	MimeType     string
	DurationMS   int
	ErrorMessage string
}

// BGMProvider defines the pluggable interface for future AI music generators
// (e.g., Suno, MiniMax Music, ElevenLabs Music, Lyria).
type BGMProvider interface {
	ID() string
	CatalogModels(ctx context.Context) []AudioStudioModel
	Submit(ctx context.Context, req BGMGenerationRequest) (upstreamTaskID string, err error)
	Poll(ctx context.Context, upstreamTaskID string) (BGMTaskStatus, error)
}

// BGMProviderRegistry holds pluggable AI BGM providers registered at startup or runtime.
type BGMProviderRegistry struct {
	mu        sync.RWMutex
	providers map[string]BGMProvider
	order     []string
}

func NewBGMProviderRegistry(providers ...BGMProvider) *BGMProviderRegistry {
	reg := &BGMProviderRegistry{
		providers: make(map[string]BGMProvider),
	}
	for _, p := range providers {
		reg.Register(p)
	}
	return reg
}

func (r *BGMProviderRegistry) Register(provider BGMProvider) {
	if r == nil || provider == nil {
		return
	}
	id := strings.TrimSpace(provider.ID())
	if id == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.providers[id]; !exists {
		r.order = append(r.order, id)
	}
	r.providers[id] = provider
}

func (r *BGMProviderRegistry) Enabled() bool {
	if r == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return len(r.CatalogModels(ctx)) > 0
}

func (r *BGMProviderRegistry) CatalogModels(ctx context.Context) []AudioStudioModel {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	ordered := make([]BGMProvider, 0, len(r.order))
	for _, id := range r.order {
		if p := r.providers[id]; p != nil {
			ordered = append(ordered, p)
		}
	}
	r.mu.RUnlock()
	var out []AudioStudioModel
	for _, p := range ordered {
		models := p.CatalogModels(ctx)
		for _, m := range models {
			if strings.TrimSpace(m.Provider) == "" {
				m.Provider = p.ID()
			}
			out = append(out, m)
		}
	}
	return out
}

func (r *BGMProviderRegistry) FindProviderForModel(ctx context.Context, modelID string) (BGMProvider, bool) {
	if r == nil {
		return nil, false
	}
	target := strings.TrimSpace(modelID)
	r.mu.RLock()
	ordered := make([]BGMProvider, 0, len(r.order))
	for _, id := range r.order {
		if p := r.providers[id]; p != nil {
			ordered = append(ordered, p)
		}
	}
	r.mu.RUnlock()
	for _, p := range ordered {
		for _, m := range p.CatalogModels(ctx) {
			if strings.EqualFold(strings.TrimSpace(m.ID), target) || target == "" {
				return p, true
			}
		}
	}
	return nil, false
}

func (r *BGMProviderRegistry) GetByID(id string) (BGMProvider, bool) {
	if r == nil {
		return nil, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.providers[strings.TrimSpace(id)]
	return p, ok && p != nil
}

// AudioStudioService manages unified canvas audio assets and reserved BGM provider dispatch.
type AudioStudioService struct {
	store             CanvasAudioAssetStore
	blobs             CanvasAudioBlobStore
	bgmRegistry       *BGMProviderRegistry
	analyzer          AudioEnergyAnalyzer
	bgmStore          CanvasBGMStore
	bgmPricing        *bgmPricingService
	settings          *SettingService
	invalidateBalance func(context.Context, int64) error
	stopBGM           func()
	bgmDone           chan struct{}
}

func (s *AudioStudioService) SetSettingService(settings *SettingService) {
	if s == nil || settings == nil {
		return
	}
	s.settings = settings
}

func (s *AudioStudioService) effectiveSettings() *SettingService {
	if s == nil {
		return nil
	}
	if s.settings != nil {
		return s.settings
	}
	if s.bgmPricing != nil && s.bgmPricing.billing != nil {
		return s.bgmPricing.billing.settingService
	}
	return nil
}

func NewAudioStudioService(store CanvasAudioAssetStore, blobs CanvasAudioBlobStore, bgmRegistry *BGMProviderRegistry) *AudioStudioService {
	if bgmRegistry == nil {
		bgmRegistry = NewBGMProviderRegistry()
	}
	return &AudioStudioService{
		store:       store,
		blobs:       blobs,
		bgmRegistry: bgmRegistry,
	}
}

func (s *AudioStudioService) BGMRegistry() *BGMProviderRegistry {
	if s == nil {
		return nil
	}
	return s.bgmRegistry
}

func (s *AudioStudioService) FindByBillingRequestID(ctx context.Context, userID int64, billingRequestID string) (*CanvasAudioAsset, error) {
	if s == nil || s.store == nil {
		return nil, ErrAudioStorageUnavailable
	}
	reqID := strings.TrimSpace(billingRequestID)
	if userID <= 0 || reqID == "" {
		return nil, nil
	}
	asset, err := s.store.GetByBillingRequestID(ctx, userID, reqID)
	if err == nil && asset != nil {
		asset.HydrateMediaContract(time.Now().UTC())
	}
	return asset, err
}

func (s *AudioStudioService) SaveCompletedAudio(
	ctx context.Context,
	userID int64,
	boardID *string,
	kind, source, title string,
	audioBytes []byte,
	declaredMime string,
	model, voiceID string,
	billingRequestID *string,
	meta *CanvasAudioMetadata,
) (*CanvasAudioAsset, error) {
	return s.saveCompletedAudio(ctx, userID, boardID, kind, source, title, audioBytes, declaredMime, model, voiceID, billingRequestID, meta, "", nil, 0)
}

// SaveCompletedAudioWithProbe avoids duplicate SHA-256 and ffprobe work when a trusted
// internal caller (such as CLI TTS) has already probed the exact audio byte buffer.
func (s *AudioStudioService) SaveCompletedAudioWithProbe(
	ctx context.Context,
	userID int64,
	boardID *string,
	kind, source, title string,
	audioBytes []byte,
	declaredMime string,
	model, voiceID string,
	billingRequestID *string,
	meta *CanvasAudioMetadata,
	precomputedSHA256 string,
	precomputedProbe *MediaStreamProbe,
	precomputedDurationMS int,
) (*CanvasAudioAsset, error) {
	return s.saveCompletedAudio(ctx, userID, boardID, kind, source, title, audioBytes, declaredMime, model, voiceID, billingRequestID, meta, precomputedSHA256, precomputedProbe, precomputedDurationMS)
}

func (s *AudioStudioService) saveCompletedAudio(
	ctx context.Context,
	userID int64,
	boardID *string,
	kind, source, title string,
	audioBytes []byte,
	declaredMime string,
	model, voiceID string,
	billingRequestID *string,
	meta *CanvasAudioMetadata,
	precomputedSHA256 string,
	precomputedProbe *MediaStreamProbe,
	precomputedDurationMS int,
) (*CanvasAudioAsset, error) {
	if s == nil || s.store == nil || s.blobs == nil {
		return nil, ErrAudioStorageUnavailable
	}
	if userID <= 0 || len(audioBytes) == 0 {
		return nil, ErrAudioAssetInvalid
	}
	maxBytes := int64(AudioStudioMaxGeneratedBytes)
	if source == CanvasAudioSourceUserUpload {
		maxBytes = AudioStudioMaxUploadBytes
	}
	if int64(len(audioBytes)) > maxBytes {
		return nil, ErrAudioAssetTooLarge
	}
	if !IsValidCanvasAudioKind(kind) || !IsValidCanvasAudioSource(source) {
		return nil, ErrAudioAssetInvalid
	}
	if boardID != nil && *boardID != "" && !CanvasID(*boardID) {
		return nil, ErrAudioAssetInvalid
	}
	cleanTitle := sanitizeAudioTitle(title, kind)
	mimeType, ext, ok := SniffAudioMIME(audioBytes, declaredMime)
	if !ok {
		return nil, ErrAudioAssetUnsupportedMedia
	}
	// Reject video-only MP4/WebM containers masquerading as audio assets before persisting.
	if mimeType == "audio/mp4" || mimeType == "audio/webm" {
		if hasAudio, probed := probeHasAudioStreamWithFFprobe(ctx, audioBytes); probed && !hasAudio {
			return nil, ErrAudioAssetUnsupportedMedia
		}
	}

	assetID := uuid.NewString()
	storageKey := buildCanvasAudioStorageKey(userID, assetID, ext)
	if err := s.blobs.Put(ctx, storageKey, mimeType, audioBytes); err != nil {
		return nil, fmt.Errorf("store audio blob: %w", err)
	}

	var metaCopy CanvasAudioMetadata
	if meta != nil {
		metaCopy = *meta
		if meta.MediaProbe != nil {
			metaCopy.MediaProbe = meta.MediaProbe.Clone()
		}
		if meta.TTSTiming != nil {
			metaCopy.TTSTiming = meta.TTSTiming.Clone()
		}
	}
	contentSHA := NormalizeSHA256Hex(precomputedSHA256)
	probe := precomputedProbe.Clone()
	fallbackDuration := precomputedDurationMS
	if contentSHA == "" || probe == nil {
		contentSHA, probe, fallbackDuration = ProbeAudioMedia(ctx, audioBytes, mimeType)
	}
	metaCopy.ContentSHA256 = contentSHA
	metaCopy.MediaProbe = probe.Clone()
	if kind == CanvasAudioKindTTS && source == CanvasAudioSourceTTSGenerated && metaCopy.TTSTiming == nil {
		metaCopy.TTSTiming = BuildTTSTimingUnavailable(metaCopy.Text, probe)
	}

	var durationMS int
	if kind == CanvasAudioKindBGM {
		durationMS = s.analyzeBGM(ctx, &metaCopy, audioBytes, ext, 0)
	}
	if durationMS == 0 {
		if ms := probe.EffectiveDurationMS(); ms > 0 {
			durationMS = int(ms)
		} else if fallbackDuration > 0 {
			durationMS = fallbackDuration
		} else {
			durationMS = ProbeAudioDurationMS(ctx, audioBytes, mimeType)
		}
	}
	now := time.Now().UTC()
	expiresAt := now.Add(AudioStudioDefaultRetention)
	asset := &CanvasAudioAsset{
		ID:               assetID,
		UserID:           userID,
		BoardID:          normalizeOptionalBoardID(boardID),
		Kind:             kind,
		Source:           source,
		Title:            cleanTitle,
		MimeType:         mimeType,
		DurationMS:       durationMS,
		ByteSize:         int64(len(audioBytes)),
		StorageKey:       storageKey,
		Status:           CanvasAudioStatusCompleted,
		Model:            strings.TrimSpace(model),
		VoiceID:          strings.TrimSpace(voiceID),
		Metadata:         &metaCopy,
		BillingRequestID: normalizeOptionalString(billingRequestID),
		CreatedAt:        now,
		UpdatedAt:        now,
		ExpiresAt:        &expiresAt,
	}
	asset.HydrateMediaContract(now)
	if err := s.store.Create(ctx, asset); err != nil {
		// Check whether the DB insert actually committed (e.g. lost ACK) or collided
		// with an existing record BEFORE deleting the newly written blob. If the lookup
		// itself fails due to a DB error, keep the blob for orphan cleanup rather than
		// risking a completed DB row pointing at a deleted object.
		lookupCtx, lookupCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer lookupCancel()
		if asset.BillingRequestID != nil {
			existing, lookupErr := s.store.GetByBillingRequestID(lookupCtx, userID, *asset.BillingRequestID)
			if lookupErr != nil {
				return nil, err
			}
			if existing != nil {
				if existing.StorageKey != storageKey {
					_ = s.blobs.Delete(context.WithoutCancel(ctx), storageKey)
				}
				existing.HydrateMediaContract(now)
				return existing, nil
			}
		}
		existingByID, lookupErr := s.store.GetByIDForUser(lookupCtx, userID, assetID)
		if lookupErr != nil {
			return nil, err
		}
		if existingByID != nil {
			if existingByID.StorageKey != storageKey {
				_ = s.blobs.Delete(context.WithoutCancel(ctx), storageKey)
			}
			existingByID.HydrateMediaContract(now)
			return existingByID, nil
		}
		_ = s.blobs.Delete(context.WithoutCancel(ctx), storageKey)
		return nil, err
	}
	return asset, nil
}

func (s *AudioStudioService) SubmitBGM(ctx context.Context, userID int64, boardID *string, title string, req BGMGenerationRequest) (*CanvasAudioAsset, error) {
	if s == nil || s.store == nil || s.blobs == nil {
		return nil, ErrAudioStorageUnavailable
	}
	if s.bgmStore != nil && s.bgmPricing != nil {
		return s.submitManagedBGM(ctx, userID, boardID, title, req)
	}
	if s.bgmRegistry == nil || !s.bgmRegistry.Enabled() {
		return nil, ErrBGMProviderNotConfigured
	}
	if req.VocalGender != "" || (!req.Instrumental && req.Lyrics != "") {
		req.Title = title
		var err error
		req, err = normalizeBGMRequest(req)
		if err != nil {
			return nil, err
		}
		title = req.Title
	}
	if userID <= 0 || strings.TrimSpace(req.Prompt) == "" {
		return nil, ErrAudioAssetInvalid
	}
	provider, ok := s.bgmRegistry.FindProviderForModel(ctx, req.Model)
	if !ok {
		return nil, ErrBGMProviderNotConfigured
	}
	req.UserID = userID
	if req.RequestID != "" {
		if existing, err := s.store.GetByBillingRequestID(ctx, userID, req.RequestID); err == nil && existing != nil {
			existing.HydrateMediaContract(time.Now().UTC())
			return existing, nil
		}
	}
	upstreamID, err := provider.Submit(ctx, req)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	expiresAt := now.Add(AudioStudioDefaultRetention)
	inst := req.Instrumental
	var billingReq *string
	if strings.TrimSpace(req.RequestID) != "" {
		v := strings.TrimSpace(req.RequestID)
		billingReq = &v
	}
	asset := &CanvasAudioAsset{
		ID:       uuid.NewString(),
		UserID:   userID,
		BoardID:  normalizeOptionalBoardID(boardID),
		Kind:     CanvasAudioKindBGM,
		Source:   CanvasAudioSourceAIBGMGenerated,
		Title:    sanitizeAudioTitle(title, CanvasAudioKindBGM),
		MimeType: "audio/mpeg",
		Status:   CanvasAudioStatusProcessing,
		Model:    strings.TrimSpace(req.Model),
		Metadata: &CanvasAudioMetadata{
			Model:        strings.TrimSpace(req.Model),
			Prompt:       strings.TrimSpace(req.Prompt),
			Mood:         strings.TrimSpace(req.Mood),
			Instrumental: &inst,
			Lyrics:       req.Lyrics,
			VocalGender:  req.VocalGender,
			ProviderID:   provider.ID(),
			UpstreamTask: upstreamID,
		},
		BillingRequestID: billingReq,
		CreatedAt:        now,
		UpdatedAt:        now,
		ExpiresAt:        &expiresAt,
	}
	if err := s.store.Create(ctx, asset); err != nil {
		return nil, err
	}
	asset.HydrateMediaContract(now)
	return asset, nil
}

// PeekAssetForUser performs a pure read-only lookup of a user's persisted audio asset
// and hydrates its current media contract without triggering upstream BGM polling or
// any side effects. Used by idempotency replay projection to compute live fetchability.
func (s *AudioStudioService) PeekAssetForUser(ctx context.Context, userID int64, assetID string) (*CanvasAudioAsset, error) {
	if s == nil || s.store == nil {
		return nil, ErrAudioStorageUnavailable
	}
	if userID <= 0 || !CanvasID(assetID) {
		return nil, ErrAudioAssetNotFound
	}
	asset, err := s.store.GetByIDForUser(ctx, userID, assetID)
	if err != nil {
		return nil, err
	}
	if asset == nil {
		return nil, ErrAudioAssetNotFound
	}
	asset.HydrateMediaContract(time.Now().UTC())
	return asset, nil
}

func (s *AudioStudioService) GetAssetForUser(ctx context.Context, userID int64, assetID string) (*CanvasAudioAsset, error) {
	if s == nil || s.store == nil {
		return nil, ErrAudioStorageUnavailable
	}
	if userID <= 0 || !CanvasID(assetID) {
		return nil, ErrAudioAssetNotFound
	}
	asset, err := s.store.GetByIDForUser(ctx, userID, assetID)
	if err != nil {
		return nil, err
	}
	if asset == nil {
		return nil, ErrAudioAssetNotFound
	}
	if s.bgmStore != nil && asset.Source == CanvasAudioSourceAIBGMGenerated && asset.Status == CanvasAudioStatusProcessing && asset.Metadata != nil && asset.Metadata.ProviderID == kieBGMProviderID {
		out, pollErr := s.pollManagedBGM(ctx, asset)
		if pollErr == nil && out != nil {
			out.HydrateMediaContract(time.Now().UTC())
		}
		return out, pollErr
	}
	// If this is an in-flight async AI BGM task, poll its registered provider opportunistically.
	if asset.Source == CanvasAudioSourceAIBGMGenerated &&
		(asset.Status == CanvasAudioStatusPending || asset.Status == CanvasAudioStatusProcessing) &&
		asset.Metadata != nil && asset.Metadata.ProviderID != "" && asset.Metadata.UpstreamTask != "" &&
		s.bgmRegistry != nil {
		if provider, ok := s.bgmRegistry.GetByID(asset.Metadata.ProviderID); ok {
			if status, pollErr := provider.Poll(ctx, asset.Metadata.UpstreamTask); pollErr == nil {
				switch status.Status {
				case CanvasAudioStatusCompleted:
					if len(status.AudioBytes) > 0 && s.blobs != nil {
						if mime, ext, valid := SniffAudioMIME(status.AudioBytes, status.MimeType); valid {
							// Use a unique candidate key per poll attempt so concurrent pollers
							// can never overwrite each other's blob contents under a shared key.
							key := buildCanvasAudioStorageKey(userID, asset.ID+"-"+uuid.NewString()[:8], ext)
							if putErr := s.blobs.Put(ctx, key, mime, status.AudioBytes); putErr == nil {
								sha, probe, fallbackDur := ProbeAudioMedia(ctx, status.AudioBytes, mime)
								candidate := *asset
								metaCopy := *asset.Metadata
								metaCopy.ContentSHA256 = sha
								metaCopy.MediaProbe = probe.Clone()
								candidate.Metadata = &metaCopy
								candidate.StorageKey = key
								candidate.MimeType = mime
								candidate.ByteSize = int64(len(status.AudioBytes))
								if ms := probe.EffectiveDurationMS(); ms > 0 {
									candidate.DurationMS = int(ms)
								} else if status.DurationMS > 0 {
									candidate.DurationMS = status.DurationMS
								} else {
									candidate.DurationMS = fallbackDur
								}
								candidate.Status = CanvasAudioStatusCompleted
								candidate.UpdatedAt = time.Now().UTC()

								updateErr := s.store.UpdateStatusAndContent(ctx, &candidate)
								switch {
								case updateErr == nil:
									asset = &candidate
								case errors.Is(updateErr, ErrAudioAssetStateConflict) || errors.Is(updateErr, ErrAudioAssetNotFound):
									// Definite CAS loss (another poller won or row was deleted):
									// clean up our loser candidate blob and re-read authoritative row.
									_ = s.blobs.Delete(context.WithoutCancel(ctx), key)
									latest, reloadErr := s.store.GetByIDForUser(ctx, userID, assetID)
									if reloadErr != nil {
										return nil, reloadErr
									}
									if latest == nil {
										return nil, ErrAudioAssetNotFound
									}
									asset = latest
								default:
									// Uncertain DB failure (may be a lost ACK): do NOT delete the
									// candidate blob and never return an unconfirmed completed asset.
									latest, reloadErr := s.store.GetByIDForUser(ctx, userID, assetID)
									if reloadErr != nil {
										return nil, updateErr
									}
									if latest == nil {
										return nil, ErrAudioAssetNotFound
									}
									asset = latest
								}
							}
						}
					}
				case CanvasAudioStatusFailed:
					candidate := *asset
					if asset.Metadata != nil {
						metaCopy := *asset.Metadata
						candidate.Metadata = &metaCopy
					}
					candidate.Status = CanvasAudioStatusFailed
					candidate.ErrorMessage = strings.TrimSpace(status.ErrorMessage)
					candidate.UpdatedAt = time.Now().UTC()
					updateErr := s.store.UpdateStatusAndContent(ctx, &candidate)
					switch updateErr {
					case nil:
						asset = &candidate
					default:
						latest, reloadErr := s.store.GetByIDForUser(ctx, userID, assetID)
						if reloadErr != nil {
							return nil, updateErr
						}
						if latest == nil {
							return nil, ErrAudioAssetNotFound
						}
						asset = latest
					}
				}
			}
		}
	}
	asset.HydrateMediaContract(time.Now().UTC())
	return asset, nil
}

func (s *AudioStudioService) ListAssetsForUser(ctx context.Context, userID int64, filter CanvasAudioAssetFilter) ([]*CanvasAudioAsset, error) {
	if s == nil || s.store == nil {
		return nil, ErrAudioStorageUnavailable
	}
	if userID <= 0 {
		return nil, ErrAudioAssetNotFound
	}
	if filter.BoardID != "" && !CanvasID(filter.BoardID) {
		return nil, ErrAudioAssetInvalid
	}
	if filter.Kind != "" && !IsValidCanvasAudioKind(filter.Kind) {
		return nil, ErrAudioAssetInvalid
	}
	if filter.Limit <= 0 {
		filter.Limit = AudioStudioDefaultListLimit
	}
	if filter.Limit > AudioStudioMaxListLimit {
		filter.Limit = AudioStudioMaxListLimit
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	assets, err := s.store.ListForUser(ctx, userID, filter)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	for _, asset := range assets {
		asset.HydrateMediaContract(now)
	}
	return assets, nil
}

func (s *AudioStudioService) OpenAssetContent(ctx context.Context, userID int64, assetID string) (*CanvasAudioAsset, io.ReadCloser, int64, string, error) {
	if s == nil || s.store == nil || s.blobs == nil {
		return nil, nil, 0, "", ErrAudioStorageUnavailable
	}
	asset, err := s.GetAssetForUser(ctx, userID, assetID)
	if err != nil {
		return nil, nil, 0, "", err
	}
	if asset.Status != CanvasAudioStatusCompleted || strings.TrimSpace(asset.StorageKey) == "" {
		return nil, nil, 0, "", ErrAudioAssetNotFound
	}
	if asset.ExpiresAt != nil && time.Now().UTC().After(*asset.ExpiresAt) {
		return nil, nil, 0, "", ErrAudioAssetNotFound
	}
	rc, size, contentType, err := s.blobs.Open(ctx, asset.StorageKey)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil, 0, "", ErrAudioAssetNotFound
		}
		return nil, nil, 0, "", err
	}
	if strings.TrimSpace(contentType) == "" {
		contentType = asset.MimeType
	}
	if size <= 0 {
		size = asset.ByteSize
	}
	return asset, rc, size, contentType, nil
}

func (s *AudioStudioService) DeleteAssetForUser(ctx context.Context, userID int64, assetID string) error {
	if s == nil || s.store == nil {
		return ErrAudioStorageUnavailable
	}
	if userID <= 0 || !CanvasID(assetID) {
		return ErrAudioAssetNotFound
	}
	if s.bgmStore != nil {
		a, e := s.store.GetByIDForUser(ctx, userID, assetID)
		if e != nil {
			return e
		}
		if a != nil && a.Status == CanvasAudioStatusProcessing && a.Metadata != nil && a.Metadata.ProviderID == kieBGMProviderID {
			return ErrBGMPending
		}
	}
	deleted, err := s.store.DeleteForUser(ctx, userID, assetID)
	if err != nil {
		return err
	}
	if deleted == nil {
		return ErrAudioAssetNotFound
	}
	if s.blobs != nil && strings.TrimSpace(deleted.StorageKey) != "" {
		_ = s.blobs.Delete(context.WithoutCancel(ctx), deleted.StorageKey)
	}
	return nil
}

func IsValidCanvasAudioKind(kind string) bool {
	switch kind {
	case CanvasAudioKindTTS, CanvasAudioKindBGM, CanvasAudioKindSFX, CanvasAudioKindUpload:
		return true
	default:
		return false
	}
}

func IsValidCanvasAudioSource(source string) bool {
	switch source {
	case CanvasAudioSourceTTSGenerated, CanvasAudioSourcePresetLibrary, CanvasAudioSourceUserUpload, CanvasAudioSourceAIBGMGenerated:
		return true
	default:
		return false
	}
}

func buildCanvasAudioStorageKey(userID int64, assetID, ext string) string {
	cleanExt := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ext)), ".")
	if cleanExt == "" {
		cleanExt = "mp3"
	}
	return path.Join("canvas-audio", strconv.FormatInt(userID, 10), assetID+"."+cleanExt)
}

func sanitizeAudioTitle(title, kind string) string {
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		switch kind {
		case CanvasAudioKindTTS:
			trimmed = "分镜旁白"
		case CanvasAudioKindBGM:
			trimmed = "背景音乐"
		case CanvasAudioKindSFX:
			trimmed = "音效素材"
		default:
			trimmed = "音频素材"
		}
	}
	var b strings.Builder
	count := 0
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			continue
		}
		_, _ = b.WriteRune(r)
		count++
		if count >= AudioStudioMaxTitleRunes {
			break
		}
	}
	res := strings.TrimSpace(b.String())
	if res == "" {
		return "音频素材"
	}
	return res
}

func normalizeOptionalBoardID(boardID *string) *string {
	if boardID == nil {
		return nil
	}
	v := strings.TrimSpace(*boardID)
	if v == "" {
		return nil
	}
	return &v
}

func normalizeOptionalString(val *string) *string {
	if val == nil {
		return nil
	}
	v := strings.TrimSpace(*val)
	if v == "" {
		return nil
	}
	return &v
}

// SniffAudioMIME verifies magic bytes so untrusted uploads or malformed upstream responses
// cannot smuggle non-audio payloads into private canvas audio storage.
func SniffAudioMIME(data []byte, declared string) (mimeType string, ext string, ok bool) {
	if len(data) < 4 {
		return "", "", false
	}
	// WAV: RIFF....WAVE
	if len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WAVE" {
		return "audio/wav", "wav", true
	}
	// OGG / Opus in Ogg container: OggS
	if string(data[0:4]) == "OggS" {
		return "audio/ogg", "ogg", true
	}
	// FLAC: fLaC
	if string(data[0:4]) == "fLaC" {
		return "audio/flac", "flac", true
	}
	// M4A / MP4 audio: ....ftyp
	if len(data) >= 12 && string(data[4:8]) == "ftyp" {
		return "audio/mp4", "m4a", true
	}
	// MP3 with ID3 tag
	if string(data[0:3]) == "ID3" {
		return "audio/mpeg", "mp3", true
	}
	// Raw MP3 / ADTS AAC frame sync (0xFF followed by 0xE0..0xFF)
	if data[0] == 0xFF && (data[1]&0xE0) == 0xE0 {
		decl := strings.ToLower(strings.TrimSpace(strings.Split(declared, ";")[0]))
		if decl == "audio/aac" || decl == "audio/x-aac" {
			return "audio/aac", "aac", true
		}
		return "audio/mpeg", "mp3", true
	}
	// WebM / Matroska audio (EBML header)
	if data[0] == 0x1A && data[1] == 0x45 && data[2] == 0xDF && data[3] == 0xA3 {
		return "audio/webm", "webm", true
	}
	return "", "", false
}

// ProbeAudioDurationMS measures audio duration in milliseconds.
// It uses WAV header parsing for uncompressed PCM WAV, falls back to sandboxed ffprobe
// when installed, and uses a conservative bitrate fallback if ffprobe is unavailable.
func ProbeAudioDurationMS(ctx context.Context, data []byte, mimeType string) int {
	if len(data) == 0 {
		return 0
	}
	if mimeType == "audio/wav" {
		if ms := parseWAVDurationMS(data); ms > 0 {
			return ms
		}
	}
	if ms := probeDurationWithFFprobe(ctx, data); ms > 0 {
		return ms
	}
	// Conservative fallback (~128kbps = 16000 bytes/sec) when ffprobe is absent in dev/unit envs.
	est := int(math.Round(float64(len(data)) / 16000.0 * 1000.0))
	if est < 100 {
		return 100
	}
	return est
}

func parseWAVDurationMS(data []byte) int {
	if len(data) < 44 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return 0
	}
	var byteRate uint32
	var dataSize uint32
	offset := 12
	for offset+8 <= len(data) {
		chunkID := string(data[offset : offset+4])
		chunkSize := binary.LittleEndian.Uint32(data[offset+4 : offset+8])
		chunkStart := offset + 8
		if chunkStart > len(data) {
			break
		}
		if chunkID == "fmt " && chunkStart+16 <= len(data) {
			byteRate = binary.LittleEndian.Uint32(data[chunkStart+8 : chunkStart+12])
		} else if chunkID == "data" {
			avail := uint32(len(data) - chunkStart)
			if chunkSize == 0 || chunkSize > avail {
				dataSize = avail
			} else {
				dataSize = chunkSize
			}
			break
		}
		next := chunkStart + int(chunkSize)
		if chunkSize%2 == 1 {
			next++
		}
		if next <= offset {
			break
		}
		offset = next
	}
	if byteRate == 0 || dataSize == 0 {
		return 0
	}
	return int(math.Round(float64(dataSize) / float64(byteRate) * 1000.0))
}

func probeDurationWithFFprobe(ctx context.Context, data []byte) int {
	binaryPath, err := exec.LookPath("ffprobe")
	if err != nil {
		return 0
	}
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	tmp, err := os.CreateTemp("", "sub2-audio-probe-*")
	if err != nil {
		return 0
	}
	tmpName := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}()
	if _, err := tmp.Write(data); err != nil {
		return 0
	}
	if err := tmp.Close(); err != nil {
		return 0
	}
	cmd := exec.CommandContext(probeCtx, binaryPath,
		"-v", "error",
		"-protocol_whitelist", "file",
		"-show_entries", "format=duration",
		"-of", "default=noprint_wrappers=1:nokey=1",
		tmpName,
	)
	cmd.Env = []string{"LC_ALL=C"}
	out, err := cmd.Output()
	if err != nil {
		return 0
	}
	secs, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	if err != nil || math.IsNaN(secs) || math.IsInf(secs, 0) || secs <= 0 {
		return 0
	}
	return int(math.Round(secs * 1000.0))
}

// probeHasAudioStreamWithFFprobe verifies that a container payload (such as MP4/WebM)
// actually carries at least one audio stream. Returns (hasAudio, probeExecuted).
func probeHasAudioStreamWithFFprobe(ctx context.Context, data []byte) (bool, bool) {
	binaryPath, err := exec.LookPath("ffprobe")
	if err != nil {
		return false, false
	}
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	tmp, err := os.CreateTemp("", "sub2-audio-stream-probe-*")
	if err != nil {
		return false, false
	}
	tmpName := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}()
	if _, err := tmp.Write(data); err != nil {
		return false, false
	}
	if err := tmp.Close(); err != nil {
		return false, false
	}
	cmd := exec.CommandContext(probeCtx, binaryPath,
		"-v", "error",
		"-protocol_whitelist", "file",
		"-select_streams", "a:0",
		"-show_entries", "stream=codec_type",
		"-of", "default=noprint_wrappers=1:nokey=1",
		tmpName,
	)
	cmd.Env = []string{"LC_ALL=C"}
	out, err := cmd.Output()
	if err != nil {
		// Corrupt or unreadable container when ffprobe is present: reject as invalid audio.
		return false, true
	}
	return strings.Contains(strings.ToLower(string(out)), "audio"), true
}

// IsAudioStudioTTSModel reports whether a catalog model ID is a non-realtime speech synthesis model.
func IsAudioStudioTTSModel(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	if m == "" || strings.Contains(m, "realtime") || strings.Contains(m, "transcribe") || strings.Contains(m, "whisper") || strings.Contains(m, "stt") {
		return false
	}
	if strings.HasPrefix(m, "tts-") || strings.Contains(m, "-tts") || strings.HasSuffix(m, "tts") || strings.Contains(m, "_tts") {
		return true
	}
	if strings.Contains(m, "cosyvoice") || strings.Contains(m, "speech-") || strings.Contains(m, "audio-speech") {
		return true
	}
	return false
}

// AudioStudioTTSProvider classifies a TTS model into a normalized UI provider bucket.
func AudioStudioTTSProvider(model, platform string) string {
	m := strings.ToLower(strings.TrimSpace(model))
	p := strings.ToLower(strings.TrimSpace(platform))
	switch {
	case IsDashScopeQwenTTSModel(m) || strings.Contains(m, "cosyvoice"):
		return "qwen"
	case strings.Contains(m, "gemini") || p == PlatformGemini:
		return "gemini"
	case strings.Contains(m, "grok") || p == PlatformGrok:
		return "grok"
	default:
		return "openai"
	}
}

func EstimateAudioStudioTTSBillableChars(model, text string) int {
	if IsDashScopeQwenTTSModel(model) {
		return CountQwenTTSBillableChars(text)
	}
	return utf8.RuneCountInString(text)
}

// AudioStudioSystemVoices returns curated built-in voices that work across Qwen/OpenAI/Gemini/Grok TTS.
func AudioStudioSystemVoices() []AudioStudioVoiceOption {
	return []AudioStudioVoiceOption{
		{ID: "Cherry", Name: "Cherry（温柔女声）", Description: "自然清亮，适合短片旁白与品牌宣传", Gender: "female", Language: "zh/en", Source: "system", Provider: "qwen", Tags: []string{"推荐", "旁白"}},
		{ID: "Ethan", Name: "Ethan（沉稳男声）", Description: "低沉克制，适合电影叙事与科技解说", Gender: "male", Language: "zh/en", Source: "system", Provider: "qwen", Tags: []string{"电影感", "叙事"}},
		{ID: "Serena", Name: "Serena（知性女声）", Description: "语速从容，适合纪录片与产品演示", Gender: "female", Language: "zh/en", Source: "system", Provider: "qwen", Tags: []string{"产品", "解说"}},
		{ID: "Chelsie", Name: "Chelsie（元气女声）", Description: "活泼亲和，适合短视频与生活 Vlog", Gender: "female", Language: "zh/en", Source: "system", Provider: "qwen", Tags: []string{"活泼", "Vlog"}},
		{ID: "alloy", Name: "Alloy（中性通用）", Description: "OpenAI 标准均衡音色，自动适配各渠道", Gender: "neutral", Language: "multi", Source: "system", Provider: "openai", Tags: []string{"通用"}},
		{ID: "nova", Name: "Nova（明快女声）", Description: "清晰自然，中英文节奏感好", Gender: "female", Language: "multi", Source: "system", Provider: "openai", Tags: []string{"明快"}},
		{ID: "onyx", Name: "Onyx（磁性男声）", Description: "浑厚稳重，适合预告片与广告大片", Gender: "male", Language: "multi", Source: "system", Provider: "openai", Tags: []string{"广告"}},
		{ID: "shimmer", Name: "Shimmer（清柔女声）", Description: "柔和细腻，适合情感与治愈短片", Gender: "female", Language: "multi", Source: "system", Provider: "openai", Tags: []string{"治愈"}},
	}
}

func MarshalCanvasAudioMetadata(meta *CanvasAudioMetadata) ([]byte, error) {
	if meta == nil {
		return []byte("{}"), nil
	}
	return json.Marshal(meta)
}

func UnmarshalCanvasAudioMetadata(raw []byte) *CanvasAudioMetadata {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "{}" || string(trimmed) == "null" {
		return nil
	}
	var meta CanvasAudioMetadata
	if err := json.Unmarshal(trimmed, &meta); err != nil {
		return nil
	}
	return &meta
}
