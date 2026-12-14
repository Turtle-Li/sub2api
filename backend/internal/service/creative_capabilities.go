package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/canvasrender"
	"github.com/Wei-Shaw/sub2api/internal/config"
)

// Public projections use an allowlist. Never marshal a wallet, group, account,
// quote identifier or routing record into a delegated response.
type CreativeCapabilityModel struct {
	Provider                            string                               `json:"provider,omitempty"`
	Label                               string                               `json:"label,omitempty"`
	Recommended                         bool                                 `json:"recommended,omitempty"`
	Tags                                []string                             `json:"tags,omitempty"`
	BestFor                             string                               `json:"best_for,omitempty"`
	Currency                            string                               `json:"currency,omitempty"`
	PriceUnit                           string                               `json:"price_unit,omitempty"`
	UnitPrice                           *float64                             `json:"unit_price,omitempty"`
	SitePrices                          map[string]BatchImageModelPriceRange `json:"site_prices,omitempty"`
	VideoQuotes                         map[int]float64                      `json:"video_quotes,omitempty"`
	VideoSizeQuotes                     map[string]map[int]float64           `json:"video_size_quotes,omitempty"`
	ReferenceVideoSizeQuotes            map[string]map[int]float64           `json:"reference_video_size_quotes,omitempty"`
	SupportsAudio                       bool                                 `json:"supports_audio,omitempty"`
	MinSeconds                          int                                  `json:"min_seconds,omitempty"`
	MaxSeconds                          int                                  `json:"max_seconds,omitempty"`
	DefaultSeconds                      int                                  `json:"default_seconds,omitempty"`
	DurationMode                        VideoStudioDurationMode              `json:"duration_mode,omitempty"`
	SupportsFrames                      bool                                 `json:"supports_frames"`
	SupportsCombinedFramesAndReferences bool                                 `json:"supports_combined_frames_and_references,omitempty"`
	MaxReferenceImages                  int                                  `json:"max_reference_images,omitempty"`
	MaxReferenceAudios                  int                                  `json:"max_reference_audios,omitempty"`
	MaxReferenceVideos                  int                                  `json:"max_reference_videos,omitempty"`
	MaxPromptChars                      int                                  `json:"max_prompt_chars,omitempty"`
	SupportsSeed                        bool                                 `json:"supports_seed"`
	ReferenceKinds                      []string                             `json:"reference_kinds,omitempty"`
	BillingStrategy                     string                               `json:"billing_strategy,omitempty"`
	ID                                  string                               `json:"id"`
	Sizes                               []string                             `json:"sizes"`
	MaxReferences                       int                                  `json:"max_references"`
	OfficialPrices                      map[string]MediaStudioOfficialPrice  `json:"official_prices"`
	Delegable                           bool                                 `json:"delegable"`
}
type creativeMediaModule struct {
	Operations   []string                  `json:"operations"`
	Enabled      bool                      `json:"enabled"`
	Delegable    bool                      `json:"delegable"`
	ReadOnly     bool                      `json:"read_only_in_cli"`
	DefaultModel string                    `json:"default_model,omitempty"`
	Models       []CreativeCapabilityModel `json:"models"`
}
type CreativeCapabilityService struct {
	settings   *SettingService
	images     *BatchImagePublicService
	video      *OpenAIGatewayService
	keys       *APIKeyService
	cfg        *config.Config
	membership MembershipStore
	bgm        *AudioStudioService
}

func NewCreativeCapabilityService(settings *SettingService, images *BatchImagePublicService, video *OpenAIGatewayService, keys *APIKeyService, cfg *config.Config, membership MembershipStore) *CreativeCapabilityService {
	return &CreativeCapabilityService{settings: settings, images: images, video: video, keys: keys, cfg: cfg, membership: membership}
}
func (s *CreativeCapabilityService) ForUser(ctx context.Context, u *User) (map[string]any, error) {
	policy, err := s.settings.MediaCatalogueDisplay(ctx)
	if err != nil {
		return nil, err
	}
	image, err := s.imageCapabilities(ctx, u, policy.Models)
	if err != nil {
		return nil, err
	}
	video, err := s.videoCapabilities(ctx, u, policy.Models)
	if err != nil {
		return nil, err
	}
	g := s.cfg.Gateway
	audio, voice, err := s.audioCapabilities(ctx, u, policy.Models)
	if err != nil {
		return nil, err
	}
	bgm := s.bgm.BGMModelsForUser(ctx, u.ID)
	return map[string]any{
		"version": "v1", "generated_at": time.Now().UTC(),
		"funding_policy": map[string][]string{
			"bonus_balance_allowed":  {"llm", "image"},
			"permanent_balance_only": {"video", "audio_tts", "audio_bgm", "voice_enroll"},
		},
		"modules": map[string]any{
			"image": image, "video": video,
			"audio_tts":   audio,
			"bgm":         map[string]any{"enabled": g.CreativeCanvasEnabled && len(bgm) > 0, "delegable": g.CreativeCanvasEnabled && len(bgm) > 0, "read_only_in_cli": false, "default_model": selectDefaultBGMModel(bgm), "models": bgm, "operations": []string{"catalog", "quote", "generate", "get", "download"}},
			"voice_clone": voice,
			"canvas": map[string]any{
				"enabled":          g.CreativeCanvasEnabled,
				"read_only_in_cli": false,
				"graph_version":    CanvasAudioVersion,
				"operations": []string{
					"list", "get", "create", "update", "duplicate", "storyboard", "director_patch", "bind", "delete",
					"audio_assets_list", "audio_assets_get", "audio_assets_upload", "audio_assets_delete", "audio_presets_download",
					"overlays_list", "overlays_upload", "overlays_delete",
					"export_capabilities", "exports_create", "exports_list", "exports_get", "exports_download",
				},
				"node_kinds":           []string{"image", "video", "video-draft", "note", "group"},
				"director_enabled":     g.CreativeCanvasEnabled && g.PlaygroundEnabled,
				"export_enabled":       g.CreativeCanvasEnabled && g.CanvasExport.Enabled,
				"export_renderer_mode": canvasExportRendererMode(g.CanvasExport),
				"preset_bgm_ids":       builtinPresetBGMIDs(),
			},
		},
	}, nil
}
func (s *CreativeCapabilityService) imageCapabilities(ctx context.Context, u *User, policy MediaStudioPolicy) (creativeMediaModule, error) {
	out := creativeMediaModule{Models: []CreativeCapabilityModel{}, Operations: []string{"list", "get", "items", "download", "quote", "create", "cancel"}}
	if !s.images.enabled() {
		return out, nil
	}
	wallet, err := s.settings.ImageStudioWalletConfig(ctx)
	if err != nil || wallet.GroupID == 0 {
		return out, err
	}
	g, err := s.images.ImageStudioWalletGroup(ctx, wallet.GroupID)
	if errors.Is(err, ErrImageStudioWalletGroup) || errors.Is(err, ErrGroupNotFound) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out.Enabled = true
	models, err := s.images.ListModels(ctx, BatchImageOwner{UserID: u.ID, GroupID: &g.ID, StudioAccountIDs: wallet.AccountIDs, StudioWallet: true})
	if err != nil {
		return out, err
	}
	bind := CanDelegateStudioGroup(s.cfg, "image", u, g)
	for _, m := range policy.ImageCatalogue(models.Data) {
		p := CreativeCapabilityModel{
			ID:             m.ID,
			Provider:       m.Provider,
			Sizes:          []string{},
			OfficialPrices: m.OfficialPrices,
			SitePrices:     m.Prices,
			PriceUnit:      "per_image",
			Delegable:      bind,
		}
		if len(m.Prices) > 0 {
			p.Currency = PricingCurrencyCNY
		}
		if m.Capabilities != nil {
			p.Sizes = m.Capabilities.ImageSizes
			p.MaxReferences = m.Capabilities.MaxReferenceImages
		} else {
			for k := range m.Prices {
				p.Sizes = append(p.Sizes, k)
			}
			slices.Sort(p.Sizes)
		}
		enrichCapabilityModelGuide(MediaStudioImage, &p)
		out.Models = append(out.Models, p)
		out.Delegable = out.Delegable || bind
	}
	out.DefaultModel = selectDefaultCapabilityModel(out.Models, imageDefaultPriority)
	return out, nil
}
func (s *CreativeCapabilityService) videoCapabilities(ctx context.Context, u *User, policy MediaStudioPolicy) (creativeMediaModule, error) {
	out := creativeMediaModule{Enabled: s.cfg.Gateway.VideoStudioEnabled, Models: []CreativeCapabilityModel{}, Operations: []string{"list", "get", "download", "quote", "create"}}
	if !out.Enabled {
		return out, nil
	}
	store := s.keys.VideoStudioStore()
	if store == nil {
		return out, errors.New("video directory unavailable")
	}
	models, err := s.video.VideoStudioDirectory(ctx, store, u.ID, nil)
	if err != nil {
		return out, err
	}
	delegated, err := s.video.videoStudioDirectory(ctx, store, u.ID, nil, u)
	if err != nil {
		return out, err
	}
	for _, m := range policy.VideoCatalogue(models) {
		bind := slices.ContainsFunc(delegated, func(v VideoStudioModel) bool { return v.ID == m.ID })
		prices := map[string]MediaStudioOfficialPrice{}
		for size, v := range m.OfficialPrices {
			prices[size] = v.MediaStudioOfficialPrice
		}
		p := CreativeCapabilityModel{
			ID: m.ID, Label: m.Label, Sizes: m.Sizes, MaxReferences: m.MaxReferences, OfficialPrices: prices, Delegable: bind, Provider: m.Provider,
			Currency: m.Currency, PriceUnit: "per_video", VideoQuotes: m.Quotes, VideoSizeQuotes: m.SizeQuotes, ReferenceVideoSizeQuotes: m.ReferenceVideoSizeQuotes, SupportsAudio: m.SupportsAudio,
			MinSeconds: m.MinSeconds, MaxSeconds: m.MaxSeconds, DefaultSeconds: m.DefaultSeconds, DurationMode: m.DurationMode,
			SupportsFrames: m.SupportsFrames, SupportsSeed: m.SupportsSeed, ReferenceKinds: m.ReferenceKinds, BillingStrategy: m.BillingStrategy,
			SupportsCombinedFramesAndReferences: m.SupportsCombinedFramesAndReferences, MaxPromptChars: m.MaxPromptChars,
			MaxReferenceImages: m.MaxReferenceImages, MaxReferenceAudios: m.MaxReferenceAudios, MaxReferenceVideos: m.MaxReferenceVideos,
		}
		enrichCapabilityModelGuide(MediaStudioVideo, &p)
		out.Models = append(out.Models, p)
		out.Delegable = out.Delegable || bind
	}
	out.DefaultModel = selectDefaultCapabilityModel(out.Models, videoDefaultPriority)
	return out, nil
}

func canvasExportRendererMode(cfg config.CanvasExportConfig) string {
	mode := strings.ToLower(strings.TrimSpace(cfg.Mode))
	if mode == "remote" || (mode != "local" && strings.TrimSpace(cfg.RemoteURL) != "") {
		return "remote"
	}
	return "local"
}

func builtinPresetBGMIDs() []string {
	ids := make([]string, 0, len(canvasrender.BuiltinPresetBGMs))
	for _, p := range canvasrender.BuiltinPresetBGMs {
		ids = append(ids, p.ID)
	}
	return ids
}
