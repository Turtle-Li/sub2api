package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/canvasrender"
	"github.com/Wei-Shaw/sub2api/internal/config"
)

// Public projections use an allowlist. Never marshal a wallet, group, account,
// quote identifier or routing record into a delegated response.
type CreativeCapabilityModel struct {
	Family                              string                               `json:"family,omitempty"`
	RegistryRevisionID                  string                               `json:"registry_revision_id,omitempty"`
	Resolutions                         []string                             `json:"resolutions,omitempty"`
	Ratios                              []string                             `json:"ratios,omitempty"`
	PriceTiers                          []string                             `json:"price_tiers,omitempty"`
	DisplayPriority                     int                                  `json:"display_priority,omitempty"`
	SupportsMedia                       *bool                                `json:"supports_media,omitempty"`
	FrameRefExclusive                   *bool                                `json:"frame_ref_exclusive,omitempty"`
	Provider                            string                               `json:"provider,omitempty"`
	Label                               string                               `json:"label,omitempty"`
	Recommended                         bool                                 `json:"recommended,omitempty"`
	Tags                                []string                             `json:"tags,omitempty"`
	BestFor                             string                               `json:"best_for,omitempty"`
	Currency                            string                               `json:"currency,omitempty"`
	PriceUnit                           string                               `json:"price_unit,omitempty"`
	UnitPrice                           *float64                             `json:"unit_price,omitempty"`
	CharCountingRule                    string                               `json:"char_counting_rule,omitempty"`
	SitePrices                          map[string]BatchImageModelPriceRange `json:"site_prices,omitempty"`
	VideoQuotes                         map[int]float64                      `json:"video_quotes,omitempty"`
	VideoSizeQuotes                     map[string]map[int]float64           `json:"video_size_quotes,omitempty"`
	ReferenceVideoSizeQuotes            map[string]map[int]float64           `json:"reference_video_size_quotes,omitempty"`
	SupportsAudio                       bool                                 `json:"supports_audio,omitempty"`
	MinSeconds                          int                                  `json:"min_seconds,omitempty"`
	MaxSeconds                          int                                  `json:"max_seconds,omitempty"`
	DefaultSeconds                      int                                  `json:"default_seconds,omitempty"`
	DurationMode                        VideoStudioDurationMode              `json:"duration_mode,omitempty"`
	SupportsFrames                      bool                                 `json:"supports_frames,omitempty"`
	SupportsCombinedFramesAndReferences bool                                 `json:"supports_combined_frames_and_references"`
	MaxReferenceImages                  int                                  `json:"max_reference_images,omitempty"`
	MaxReferenceAudios                  int                                  `json:"max_reference_audios,omitempty"`
	MaxReferenceVideos                  int                                  `json:"max_reference_videos,omitempty"`
	MaxPromptChars                      int                                  `json:"max_prompt_chars,omitempty"`
	SupportsSeed                        bool                                 `json:"supports_seed,omitempty"`
	ReferenceKinds                      []string                             `json:"reference_kinds,omitempty"`
	CropModes                           []string                             `json:"crop_modes,omitempty"`
	DefaultCropMode                     string                               `json:"default_crop_mode,omitempty"`
	SupportsPlateVideo                  bool                                 `json:"supports_plate_video,omitempty"`
	SupportsPortraitImage               bool                                 `json:"supports_portrait_image,omitempty"`
	LongClipThresholdSeconds            int                                  `json:"long_clip_threshold_seconds,omitempty"`
	LongClipSurchargeMultiplier         float64                              `json:"long_clip_surcharge_multiplier,omitempty"`
	BillingStrategy                     string                               `json:"billing_strategy,omitempty"`
	ID                                  string                               `json:"id"`
	Sizes                               []string                             `json:"sizes,omitempty"`
	DefaultSize                         string                               `json:"default_size,omitempty"`
	AspectRatios                        []string                             `json:"aspect_ratios,omitempty"`
	MaxConcurrency                      int                                  `json:"max_concurrency,omitempty"`
	ConcurrencyScope                    string                               `json:"concurrency_scope,omitempty"`
	MaxReferences                       int                                  `json:"max_references,omitempty"`
	OfficialPrices                      map[string]MediaStudioOfficialPrice  `json:"official_prices,omitempty"`
	Delegable                           bool                                 `json:"delegable"`
}

type creativeBGMModel struct {
	ID                     string   `json:"id"`
	Name                   string   `json:"name"`
	Label                  string   `json:"label,omitempty"`
	Recommended            bool     `json:"recommended,omitempty"`
	Tags                   []string `json:"tags,omitempty"`
	BestFor                string   `json:"best_for,omitempty"`
	Provider               string   `json:"provider"`
	PricePerRequest        float64  `json:"price_per_request,omitempty"`
	UnitPrice              *float64 `json:"unit_price,omitempty"`
	PriceUnit              string   `json:"price_unit,omitempty"`
	Currency               string   `json:"currency,omitempty"`
	SparePoolDiscountRatio float64  `json:"spare_pool_discount_ratio,omitempty"`
}
type CreativeUnavailableModel struct {
	ID                    string   `json:"id"`
	Reason                string   `json:"reason"`
	SuggestedAlternatives []string `json:"suggested_alternatives"`
}

type creativeMediaModule struct {
	UnavailableModels []CreativeUnavailableModel `json:"unavailable_models,omitempty"`
	Operations        []string                   `json:"operations"`
	Enabled           bool                       `json:"enabled"`
	Delegable         bool                       `json:"delegable"`
	ReadOnly          bool                       `json:"read_only_in_cli"`
	DefaultModel      string                     `json:"default_model,omitempty"`
	Models            []CreativeCapabilityModel  `json:"models"`
}

type CapabilityQueryOptions struct {
	Modules []string
	Compact bool
}

var supportedCapabilityModules = []string{"image", "video", "digital_human", "audio_tts", "voice_clone", "bgm", "canvas", "director", "characters"}

// NormalizeCapabilityModules parses a comma-separated module filter query into canonical module names.
func NormalizeCapabilityModules(raw string) ([]string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	out := make([]string, 0, 8)
	seen := make(map[string]struct{}, 8)
	for _, part := range strings.Split(trimmed, ",") {
		tok := strings.ToLower(strings.TrimSpace(part))
		if tok == "" {
			continue
		}
		switch tok {
		case "tts":
			tok = "audio_tts"
		case "voice":
			tok = "voice_clone"
		case "dh", "digital-human", "lipsync":
			tok = "digital_human"
		case "ai_director", "ai-director", "storyboard_director":
			tok = "director"
		}
		if !slices.Contains(supportedCapabilityModules, tok) {
			return nil, fmt.Errorf("unknown capability module %q (supported: %s)", part, strings.Join(supportedCapabilityModules, ", "))
		}
		if _, dup := seen[tok]; !dup {
			seen[tok] = struct{}{}
			out = append(out, tok)
		}
	}
	return out, nil
}

type CreativeCapabilityService struct {
	settings   *SettingService
	images     *BatchImagePublicService
	video      *OpenAIGatewayService
	keys       *APIKeyService
	cfg        *config.Config
	membership MembershipStore
	bgm        *AudioStudioService
	voices     VoiceEnrollmentStore
}

func NewCreativeCapabilityService(settings *SettingService, images *BatchImagePublicService, video *OpenAIGatewayService, keys *APIKeyService, cfg *config.Config, membership MembershipStore) *CreativeCapabilityService {
	return &CreativeCapabilityService{settings: settings, images: images, video: video, keys: keys, cfg: cfg, membership: membership}
}

func (s *CreativeCapabilityService) SetVoiceStore(store VoiceEnrollmentStore) {
	if s != nil && store != nil {
		s.voices = store
	}
}

func (s *CreativeCapabilityService) ForUser(ctx context.Context, u *User) (map[string]any, error) {
	return s.ForUserWithOptions(ctx, u, CapabilityQueryOptions{})
}

func (s *CreativeCapabilityService) ForUserWithOptions(ctx context.Context, u *User, opts CapabilityQueryOptions) (map[string]any, error) {
	want := func(name string) bool {
		return len(opts.Modules) == 0 || slices.Contains(opts.Modules, name)
	}
	var policy MediaStudioPolicySnapshot
	if want("image") || want("video") || want("digital_human") || want("audio_tts") || want("voice_clone") {
		var err error
		policy, err = s.settings.MediaCatalogueDisplay(ctx)
		if err != nil {
			return nil, err
		}
	}
	g := s.cfg.Gateway
	modules := map[string]any{}
	if want("image") {
		image, err := s.imageCapabilities(ctx, u, policy.Models)
		if err != nil {
			return nil, err
		}
		modules["image"] = image
	}
	if want("video") || want("digital_human") {
		video, err := s.videoCapabilities(ctx, u, policy.Models)
		if err != nil {
			return nil, err
		}
		if opts.Compact {
			compactVideoCapabilityModule(&video)
		}
		if want("video") {
			modules["video"] = video
		}
		if want("digital_human") {
			modules["digital_human"] = filterDigitalHumanCapabilityModule(video, s.cfg != nil && s.cfg.DigitalHuman.Enabled)
		}
	}
	if want("audio_tts") || want("voice_clone") {
		audio, voice, err := s.audioCapabilities(ctx, u, policy.Models)
		if err != nil {
			return nil, err
		}
		if want("audio_tts") {
			modules["audio_tts"] = audio
		}
		if want("voice_clone") {
			modules["voice_clone"] = voice
		}
	}
	if want("bgm") {
		bgm := s.bgm.BGMModelsForUser(ctx, u.ID)
		bgmModels := make([]creativeBGMModel, 0, len(bgm))
		for i := range bgm {
			enrichBGMModelGuide(&bgm[i])
			bgmModels = append(bgmModels, creativeBGMModel{
				ID:                     bgm[i].ID,
				Name:                   bgm[i].Name,
				Label:                  bgm[i].Label,
				Recommended:            bgm[i].Recommended,
				Tags:                   bgm[i].Tags,
				BestFor:                bgm[i].BestFor,
				Provider:               bgm[i].Provider,
				PricePerRequest:        bgm[i].PricePerRequest,
				UnitPrice:              bgm[i].UnitPrice,
				PriceUnit:              bgm[i].PriceUnit,
				Currency:               bgm[i].Currency,
				SparePoolDiscountRatio: bgm[i].SparePoolDiscountRatio,
			})
		}
		modules["bgm"] = map[string]any{
			"enabled":          g.CreativeCanvasEnabled && len(bgm) > 0,
			"delegable":        g.CreativeCanvasEnabled && len(bgm) > 0,
			"read_only_in_cli": false,
			"default_model":    selectDefaultBGMModel(bgm),
			"models":           bgmModels,
			"operations":       []string{"catalog", "quote", "generate", "get", "download"},
		}
	}
	var directorWallet *CanvasDirectorResolvedWallet
	if want("director") || want("canvas") {
		directorWallet = s.resolveDirectorWalletSafe(ctx, u)
	}
	if want("director") {
		modules["director"] = s.directorCapabilities(directorWallet)
	}
	if want("characters") {
		modules["characters"] = map[string]any{"enabled": true, "operations": []string{"list", "get", "resolve", "create", "assemble", "update", "upload", "delete"}, "max_characters": 4, "slots": append(characterCardSlots(), "plate_video"), "modes": []string{"auto", "prompt", "refs"}, "prompt_limit_bytes": 8192, "graph_version": CanvasCharacterVersion, "usage": "角色卡可用 da_cc_ ID 或 @handle 寻址。画布 v5 支持 note.character_ref 和分镜 characters，声纹权限独立校验。"}
	}
	if want("canvas") {
		modules["canvas"] = map[string]any{
			"enabled":          g.CreativeCanvasEnabled,
			"read_only_in_cli": false,
			"graph_version":    CanvasCharacterVersion,
			"operations": []string{
				"list", "get", "create", "update", "duplicate", "storyboard", "director_patch", "bind", "delete",
				"audio_assets_list", "audio_assets_get", "audio_assets_upload", "audio_assets_delete", "audio_presets_download",
				"overlays_list", "overlays_upload", "overlays_delete",
				"export_capabilities", "exports_create", "exports_list", "exports_get", "exports_download",
			},
			"node_kinds":              []string{"image", "video", "video-draft", "note", "group"},
			"director_enabled":        g.CreativeCanvasEnabled && (directorWallet != nil || g.PlaygroundEnabled),
			"director_wallet_enabled": g.CreativeCanvasEnabled && directorWallet != nil,
			"export_enabled":          g.CreativeCanvasEnabled && g.CanvasExport.Enabled,
			"export_renderer_mode":    canvasExportRendererMode(g.CanvasExport),
			"preset_bgm_ids":          builtinPresetBGMIDs(),
		}
	}
	out := map[string]any{
		"version": "v1", "generated_at": time.Now().UTC(),
		"funding_policy": map[string][]string{
			"bonus_balance_allowed":  {"llm", "image"},
			"permanent_balance_only": {"video", "audio_tts", "audio_bgm", "voice_enroll", "director"},
		},
		"modules": modules,
	}
	if opts.Compact {
		out["detail"] = "compact"
	}
	return out, nil
}

func compactVideoCapabilityModule(mod *creativeMediaModule) {
	if mod == nil {
		return
	}
	for i := range mod.Models {
		m := &mod.Models[i]
		m.VideoQuotes = compactDurationQuotes(m.VideoQuotes, m.MinSeconds, m.DefaultSeconds, m.MaxSeconds)
		if len(m.VideoSizeQuotes) > 0 {
			compacted := make(map[string]map[int]float64, len(m.VideoSizeQuotes))
			for sz, q := range m.VideoSizeQuotes {
				compacted[sz] = compactDurationQuotes(q, m.MinSeconds, m.DefaultSeconds, m.MaxSeconds)
			}
			m.VideoSizeQuotes = compacted
		}
		if len(m.ReferenceVideoSizeQuotes) > 0 {
			compacted := make(map[string]map[int]float64, len(m.ReferenceVideoSizeQuotes))
			for sz, q := range m.ReferenceVideoSizeQuotes {
				compacted[sz] = compactDurationQuotes(q, m.MinSeconds, m.DefaultSeconds, m.MaxSeconds)
			}
			m.ReferenceVideoSizeQuotes = compacted
		}
	}
}

func filterDigitalHumanCapabilityModule(video creativeMediaModule, dhEnabled bool) creativeMediaModule {
	out := creativeMediaModule{
		Enabled:    video.Enabled && dhEnabled,
		Operations: slices.Clone(video.Operations),
		Models:     []CreativeCapabilityModel{},
	}
	for _, id := range digitalHumanModelOrder {
		for _, m := range video.Models {
			if CanonicalDigitalHumanModel(m.ID) == id {
				m.ID = id
				out.Models = append(out.Models, m)
				out.Delegable = out.Delegable || m.Delegable
				break
			}
		}
	}
	out.DefaultModel = selectDefaultCapabilityModel(out.Models, digitalHumanDefaultPriority)
	return out
}

func compactDurationQuotes(quotes map[int]float64, minSec, defaultSec, maxSec int) map[int]float64 {
	if len(quotes) <= 5 {
		return quotes
	}
	anchors := []int{minSec, defaultSec, 5, 10, 15, maxSec}
	if maxSec >= 120 {
		anchors = []int{minSec, defaultSec, 10, 30, 60, 120, maxSec}
	} else if maxSec >= 60 {
		anchors = []int{minSec, defaultSec, 5, 10, 20, 30, maxSec}
	}
	out := make(map[int]float64, len(anchors))
	for _, sec := range anchors {
		if sec <= 0 {
			continue
		}
		if price, ok := quotes[sec]; ok {
			out[sec] = price
		}
	}
	if len(out) == 0 {
		return quotes
	}
	return out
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
			if len(m.Capabilities.AspectRatios) > 0 {
				p.AspectRatios = slices.Clone(m.Capabilities.AspectRatios)
			}
			p.MaxReferences = m.Capabilities.MaxReferenceImages
		} else {
			for k := range m.Prices {
				p.Sizes = append(p.Sizes, k)
			}
			slices.Sort(p.Sizes)
		}
		if len(p.AspectRatios) == 0 {
			if caps := s.images.ModelCapabilities(m.ID); caps != nil && len(caps.AspectRatios) > 0 {
				p.AspectRatios = slices.Clone(caps.AspectRatios)
			}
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
	var unavailable []CreativeUnavailableModel
	delegated, err := s.video.videoStudioDirectoryWithAvailability(ctx, store, u.ID, nil, u, &unavailable)
	if err != nil {
		return out, err
	}
	delegated = policy.VideoCatalogue(delegated)
	for _, item := range unavailable {
		if !policy.Model(MediaStudioVideo, item.ID).IsPaused() {
			item.SuggestedAlternatives = CCVideoSuggestedAlternatives(item.ID, delegated)
			out.UnavailableModels = append(out.UnavailableModels, item)
		}
	}
	for _, m := range policy.VideoCatalogue(models) {
		bind := slices.ContainsFunc(delegated, func(v VideoStudioModel) bool { return v.ID == m.ID })
		prices := map[string]MediaStudioOfficialPrice{}
		for size, v := range m.OfficialPrices {
			prices[size] = v.MediaStudioOfficialPrice
		}
		maxConc := 1
		if IsCCVideoModel(m.ID) {
			maxConc = CCVideoUserMaxConcurrency
		} else if IsDigitalHumanVideoModel(m.ID) {
			maxConc = DigitalHumanUserMaxConcurrency
		}
		priceUnit := "per_video"
		if IsDigitalHumanVideoModel(m.ID) {
			priceUnit = "per_second"
		}
		p := CreativeCapabilityModel{
			ID: m.ID, Label: m.Label, Sizes: m.Sizes, MaxConcurrency: maxConc, MaxReferences: m.MaxReferences, OfficialPrices: prices, Delegable: bind, Provider: m.Provider,
			Currency: m.Currency, PriceUnit: priceUnit, VideoQuotes: m.Quotes, VideoSizeQuotes: m.SizeQuotes, ReferenceVideoSizeQuotes: m.ReferenceVideoSizeQuotes, SupportsAudio: m.SupportsAudio,
			MinSeconds: m.MinSeconds, MaxSeconds: m.MaxSeconds, DefaultSeconds: m.DefaultSeconds, DurationMode: m.DurationMode,
			SupportsFrames: m.SupportsFrames, SupportsSeed: m.SupportsSeed, ReferenceKinds: m.ReferenceKinds, BillingStrategy: m.BillingStrategy,
			SupportsCombinedFramesAndReferences: m.SupportsCombinedFramesAndReferences, MaxPromptChars: m.MaxPromptChars,
			MaxReferenceImages: m.MaxReferenceImages, MaxReferenceAudios: m.MaxReferenceAudios, MaxReferenceVideos: m.MaxReferenceVideos,
			CropModes: m.CropModes, DefaultCropMode: m.DefaultCropMode, SupportsPlateVideo: m.SupportsPlateVideo, SupportsPortraitImage: m.SupportsPortraitImage,
			LongClipThresholdSeconds: m.LongClipThresholdSeconds, LongClipSurchargeMultiplier: m.LongClipSurchargeMultiplier,
		}
		switch m.Provider {
		case "cc":
			p.Family, p.RegistryRevisionID = m.Family, m.RegistryRevisionID
			p.Resolutions, p.Ratios, p.PriceTiers = m.Resolutions, m.Ratios, m.PriceTiers
			p.DisplayPriority, p.SupportsMedia, p.FrameRefExclusive = m.DisplayPriority, &m.SupportsMedia, &m.FrameRefExclusive
			p.ConcurrencyScope = "group"
		case VideoLaneDigitalHuman:
			p.Family = VideoLaneDigitalHuman
			p.PriceTiers = slices.Clone(m.PriceTiers)
			p.DisplayPriority = m.DisplayPriority
			supportsMedia := true
			p.SupportsMedia = &supportsMedia
			p.ConcurrencyScope = "group"
			p.Recommended = m.Recommended
			p.Tags = slices.Clone(m.Tags)
			p.BestFor = m.BestFor
		}
		enrichCapabilityModelGuide(MediaStudioVideo, &p)
		out.Models = append(out.Models, p)
		out.Delegable = out.Delegable || bind
	}
	applyLatestSeedanceRecommendation(out.Models, func(m *CreativeCapabilityModel) (string, *bool, bool) {
		return m.ID, &m.Recommended, true
	})
	out.DefaultModel = selectDefaultCapabilityModel(out.Models, videoPriority())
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

func (s *CreativeCapabilityService) resolveDirectorWalletSafe(ctx context.Context, u *User) *CanvasDirectorResolvedWallet {
	if s == nil || s.settings == nil || s.video == nil || s.keys == nil || s.cfg == nil || !s.cfg.Gateway.CreativeCanvasEnabled {
		return nil
	}
	cfg, err := s.settings.CanvasDirectorWalletConfig(ctx)
	if err != nil || !cfg.Enabled {
		return nil
	}
	wallet, err := s.video.ResolveDirectorWallet(ctx, s.keys, cfg, u)
	if err != nil {
		return nil
	}
	return wallet
}

func (s *CreativeCapabilityService) directorCapabilities(wallet *CanvasDirectorResolvedWallet) map[string]any {
	enabled := s != nil && s.cfg != nil && s.cfg.Gateway.CreativeCanvasEnabled && wallet != nil && len(wallet.Models) > 0
	out := map[string]any{
		"enabled":               enabled,
		"delegable":             enabled,
		"read_only_in_cli":      false,
		"funding_source":        "permanent_balance_only",
		"bonus_balance_allowed": false,
		"operations":            []string{"capabilities", "quote", "storyboard", "breakdown", "optimize", "assist"},
		"modes":                 []string{CanvasDirectorModeStoryboard, CanvasDirectorModeScriptBreakdown, CanvasDirectorModeOptimize, CanvasDirectorModeAssistant},
		"presets":               DirectorPresets(),
		"polish_actions":        DirectorPolishActions(),
		"max_shots":             CanvasStoryboardMaxShots,
		"min_shots":             CanvasStoryboardMinShots,
		"max_anchors":           CanvasStoryboardMaxAnchors,
		"when_to_use":           "规划多镜头视频短片（直接生成校验通过的 graph_version=4 分镜蓝图、一致性锚点、旁白与 BGM/字幕/片尾包装）、优化/扩写生图或生视频提示词、或结合已有画布上下文做导演诊断与修改建议时，优先调用 ttapi director。",
		"workflow_hint":         "推荐工作流：ttapi director quote（零费用预估）-> ttapi director storyboard --prompt \"...\" --board-id <id> --apply（一键落盘分镜）-> ttapi image/video/tts/bgm 逐镜生产 -> ttapi canvas export 合成成片。默认自动选用最新旗舰模型，也支持通过 --model 指定其他模型。",
		"cli_examples": []string{
			`ttapi director capabilities --json`,
			`ttapi director breakdown --file script.txt --preset comic_drama --dry-run --json`,
			`ttapi director quote --mode storyboard --prompt "暴雨霓虹夜巷发现发光怀表" --shots 4 --json`,
			`ttapi director storyboard --prompt "暴雨霓虹夜巷发现发光怀表" --preset cinematic --shots 4 --board-id <board_id> --apply --json`,
			`ttapi director optimize --prompt "咖啡杯特写" --action camera --board-id <board_id> --json`,
			`ttapi director assist --prompt "给当前画布第2镜增加情绪转折建议" --board-id <board_id> --json`,
		},
		"models": []CanvasDirectorWalletModel{},
	}
	if enabled {
		out["default_model"] = wallet.DefaultModel
		out["rate_multiplier"] = wallet.EffectiveRateMultiplier
		out["currency"] = wallet.Currency
		out["models"] = wallet.Models
	}
	return out
}
