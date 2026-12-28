package service

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/shanghaidelivery"
	"github.com/Wei-Shaw/sub2api/internal/runtimegate"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const (
	VideoLaneDigitalHuman = "digital_human"

	DigitalHumanVideoCreate  GrokMediaEndpoint = "digital_human_video_create"
	DigitalHumanVideoStatus  GrokMediaEndpoint = "digital_human_video_status"
	DigitalHumanVideoContent GrokMediaEndpoint = "digital_human_video_content"

	DigitalHumanModelAria             = "aria"
	DigitalHumanModelNova             = "nova"
	DigitalHumanSize540P              = "540p"
	DigitalHumanSize720P              = "720p"
	DigitalHumanSize1080P             = "1080p"
	DigitalHumanModelLatentSyncLite   = "echo"
	DigitalHumanModelInfiniteTalkFast = "pulse"
	DigitalHumanModelInfiniteTalkPro  = "aura"

	DigitalHumanMinSeconds                  = 5
	DigitalHumanMaxSeconds                  = 180
	DigitalHumanDefaultSeconds              = 10
	DigitalHumanLongClipThresholdSeconds    = 60
	DigitalHumanLongClipSurchargeMultiplier = 1.25
	DigitalHumanUserMaxConcurrency          = 3

	DigitalHumanCropAvatarSquare = "avatar_square"
	DigitalHumanCropNone         = "none"

	DigitalHumanSizeOriginal    = "original"
	DigitalHumanSizeAvatar      = "480x480"
	DigitalHumanSizePortrait    = "448x832"
	DigitalHumanSizeLandscape   = "832x480"
	DigitalHumanSizeSquareHD    = "720x720"
	DigitalHumanSizePortraitHD  = "720x1280"
	DigitalHumanSizeLandscapeHD = "1280x720"

	DigitalHumanInputPlateVideo    = "plate_video"
	DigitalHumanInputPortraitImage = "portrait_image"

	digitalHumanOutputDownloadMaxBytes = 300_000_000
	digitalHumanInlineMediaMaxBytes    = 20 << 20
	digitalHumanOutputFetchTimeout     = 3 * time.Minute
	digitalHumanJobExecuteTimeout      = 90 * time.Minute
)

var (
	ErrDigitalHumanUnavailable = errors.New("数字人服务暂未启用或算力暂不可用")
	ErrDigitalHumanInvalid     = errors.New("数字人请求参数无效")
	ErrDigitalHumanQuote       = errors.New("数字人报价或授权已变化，请刷新并重新确认")
	ErrDigitalHumanInputStage  = errors.New("数字人素材上传需要私有对象存储，当前请直接传入资产 URI 或 HTTPS 素材链接")
	ErrDigitalHumanInputUpload = errors.New("视频或音频素材上传暂时失败或超时，本次未扣费，请稍后重试")

	dhPublicIDPattern = regexp.MustCompile(`^dhv_[0-9a-f]{32}$`)
)

// DigitalHumanModelSpec defines the commercial tier, framing, input modes, and
// suggested default CNY per-second rates for a digital human video model.
type DigitalHumanModelSpec struct {
	ID                    string
	Label                 string
	Tier                  DigitalHumanTier
	Engine                DigitalHumanEngine
	BestFor               string
	Tags                  []string
	Recommended           bool
	DisplayPriority       int
	SupportsPlateVideo    bool
	SupportsPortraitImage bool
	Sizes                 []string
	DefaultSize           string
	CropModes             []string
	DefaultCropMode       string
	SizePriceCNY          map[string]float64
	SizePriceTier         map[string]string
	PriceTiers            []string
}

var digitalHumanModelOrder = []string{
	DigitalHumanModelLatentSyncLite,
	DigitalHumanModelInfiniteTalkFast,
	DigitalHumanModelInfiniteTalkPro,
	DigitalHumanModelNova,
	DigitalHumanModelAria,
}

var digitalHumanDefaultPriority = []string{
	DigitalHumanModelInfiniteTalkFast,
	DigitalHumanModelInfiniteTalkPro,
	DigitalHumanModelLatentSyncLite,
	DigitalHumanModelNova,
	DigitalHumanModelAria,
}

var digitalHumanModelSpecs = map[string]DigitalHumanModelSpec{
	DigitalHumanModelAria: {
		ID:                    DigitalHumanModelAria,
		Label:                 "数字人 · Aria",
		Tier:                  DigitalHumanTierD1,
		Engine:                DigitalHumanHeyGenAvatar6,
		BestFor:               "原生 1080p 讲解表现，支持单张正面人像（真人/虚拟均可）或动画/虚拟角色参考视频（≥2s，不支持真人视频底片）；擅长自然讲师手势、机位稳固、唇形精准，5–180 秒单段直出。",
		Tags:                  []string{"原生1080p", "自然手势", "人像/动画底片", "数字人"},
		Recommended:           false,
		DisplayPriority:       98,
		SupportsPlateVideo:    true,
		SupportsPortraitImage: true,
		Sizes:                 []string{DigitalHumanSize1080P},
		DefaultSize:           DigitalHumanSize1080P,
		CropModes:             []string{DigitalHumanCropNone},
		DefaultCropMode:       DigitalHumanCropNone,
		SizePriceCNY:          map[string]float64{DigitalHumanSize1080P: 0.68},
		SizePriceTier:         map[string]string{DigitalHumanSize1080P: VideoBillingResolution1080P},
		PriceTiers:            []string{VideoBillingResolution1080P},
	},
	DigitalHumanModelNova: {
		ID:                    DigitalHumanModelNova,
		Label:                 "数字人 · Nova",
		Tier:                  DigitalHumanTierC1,
		Engine:                DigitalHumanViduS3,
		BestFor:               "原生 1080p 极速出片，真人与虚拟角色皆有丰富表情和自然动作，支持动作提示词，5–180 秒单段直出。",
		Tags:                  []string{"原生1080p", "动作可控", "仅单张人像", "数字人"},
		Recommended:           false,
		DisplayPriority:       95,
		SupportsPlateVideo:    false,
		SupportsPortraitImage: true,
		Sizes:                 []string{DigitalHumanSize540P, DigitalHumanSize720P, DigitalHumanSize1080P},
		DefaultSize:           DigitalHumanSize1080P,
		CropModes:             []string{DigitalHumanCropNone},
		DefaultCropMode:       DigitalHumanCropNone,
		SizePriceCNY:          map[string]float64{DigitalHumanSize540P: 0.24, DigitalHumanSize720P: 0.36, DigitalHumanSize1080P: 0.48},
		SizePriceTier:         map[string]string{DigitalHumanSize540P: VideoBillingResolution480P, DigitalHumanSize720P: VideoBillingResolution720P, DigitalHumanSize1080P: VideoBillingResolution1080P},
		PriceTiers:            []string{VideoBillingResolution480P, VideoBillingResolution720P, VideoBillingResolution1080P},
	},
	DigitalHumanModelLatentSyncLite: {
		ID:                    DigitalHumanModelLatentSyncLite,
		Label:                 "数字人 · Echo",
		Tier:                  DigitalHumanTierA1,
		Engine:                DigitalHumanLatentSync,
		BestFor:               "仅重绘嘴部区域，完整保留原视频分辨率与构图细节，生成极快、单价最低；适合实拍或 AI 万能口播底片批量换词。",
		Tags:                  []string{"原片画质", "极速出片", "仅视频底片", "数字人"},
		Recommended:           false,
		DisplayPriority:       80,
		SupportsPlateVideo:    true,
		SupportsPortraitImage: false,
		Sizes:                 []string{DigitalHumanSizeOriginal},
		DefaultSize:           DigitalHumanSizeOriginal,
		CropModes:             []string{DigitalHumanCropNone},
		DefaultCropMode:       DigitalHumanCropNone,
		SizePriceCNY:          map[string]float64{DigitalHumanSizeOriginal: 0.12},
		SizePriceTier:         map[string]string{DigitalHumanSizeOriginal: VideoBillingResolution480P},
		PriceTiers:            []string{VideoBillingResolution480P},
	},
	DigitalHumanModelInfiniteTalkFast: {
		ID:                    DigitalHumanModelInfiniteTalkFast,
		Label:                 "数字人 · Pulse",
		Tier:                  DigitalHumanTierB1Fast,
		Engine:                DigitalHumanInfiniteTalk,
		BestFor:               "表情与头部微动流畅自然，支持视频底片与单张人像，提供 1:1 头像小窗与多画幅标清/高清选择，兼顾画质与性价比。",
		Tags:                  []string{"多画幅", "表情自然", "底片/单图", "数字人"},
		Recommended:           true,
		DisplayPriority:       85,
		SupportsPlateVideo:    true,
		SupportsPortraitImage: true,
		Sizes: []string{
			DigitalHumanSizeAvatar,
			DigitalHumanSizePortrait,
			DigitalHumanSizeLandscape,
			DigitalHumanSizeSquareHD,
			DigitalHumanSizePortraitHD,
			DigitalHumanSizeLandscapeHD,
		},
		DefaultSize:     DigitalHumanSizeAvatar,
		CropModes:       []string{DigitalHumanCropAvatarSquare, DigitalHumanCropNone},
		DefaultCropMode: DigitalHumanCropAvatarSquare,
		SizePriceCNY: map[string]float64{
			DigitalHumanSizeAvatar:      0.18,
			DigitalHumanSizePortrait:    0.22,
			DigitalHumanSizeLandscape:   0.22,
			DigitalHumanSizeSquareHD:    0.22,
			DigitalHumanSizePortraitHD:  0.36,
			DigitalHumanSizeLandscapeHD: 0.36,
		},
		SizePriceTier: map[string]string{
			DigitalHumanSizeAvatar:      VideoBillingResolution480P,
			DigitalHumanSizePortrait:    VideoBillingResolution720P,
			DigitalHumanSizeLandscape:   VideoBillingResolution720P,
			DigitalHumanSizeSquareHD:    VideoBillingResolution720P,
			DigitalHumanSizePortraitHD:  VideoBillingResolution1080P,
			DigitalHumanSizeLandscapeHD: VideoBillingResolution1080P,
		},
		PriceTiers: []string{
			VideoBillingResolution480P,
			VideoBillingResolution720P,
			VideoBillingResolution1080P,
		},
	},
	DigitalHumanModelInfiniteTalkPro: {
		ID:                    DigitalHumanModelInfiniteTalkPro,
		Label:                 "数字人 · Aura",
		Tier:                  DigitalHumanTierB1,
		Engine:                DigitalHumanInfiniteTalk,
		BestFor:               "精细还原唇齿纹理与面部光影，长段口播稳定不跳帧；支持视频底片与单张人像，适合商业主推与高质感正片。",
		Tags:                  []string{"细腻唇齿", "稳态长口播", "底片/单图", "数字人"},
		Recommended:           false,
		DisplayPriority:       90,
		SupportsPlateVideo:    true,
		SupportsPortraitImage: true,
		Sizes: []string{
			DigitalHumanSizeAvatar,
			DigitalHumanSizePortrait,
			DigitalHumanSizeLandscape,
			DigitalHumanSizeSquareHD,
			DigitalHumanSizePortraitHD,
			DigitalHumanSizeLandscapeHD,
		},
		DefaultSize:     DigitalHumanSizeAvatar,
		CropModes:       []string{DigitalHumanCropAvatarSquare, DigitalHumanCropNone},
		DefaultCropMode: DigitalHumanCropAvatarSquare,
		SizePriceCNY: map[string]float64{
			DigitalHumanSizeAvatar:      0.24,
			DigitalHumanSizePortrait:    0.32,
			DigitalHumanSizeLandscape:   0.32,
			DigitalHumanSizeSquareHD:    0.32,
			DigitalHumanSizePortraitHD:  0.48,
			DigitalHumanSizeLandscapeHD: 0.48,
		},
		SizePriceTier: map[string]string{
			DigitalHumanSizeAvatar:      VideoBillingResolution480P,
			DigitalHumanSizePortrait:    VideoBillingResolution720P,
			DigitalHumanSizeLandscape:   VideoBillingResolution720P,
			DigitalHumanSizeSquareHD:    VideoBillingResolution720P,
			DigitalHumanSizePortraitHD:  VideoBillingResolution1080P,
			DigitalHumanSizeLandscapeHD: VideoBillingResolution1080P,
		},
		PriceTiers: []string{
			VideoBillingResolution480P,
			VideoBillingResolution720P,
			VideoBillingResolution1080P,
		},
	},
}

func digitalHumanPortraitRequired(spec DigitalHumanModelSpec) *DigitalHumanError {
	return &DigitalHumanError{Code: "INVALID_INPUT", publicMessage: strings.Replace(spec.Label, " · ", " ", 1) + " 仅支持单张正面人像图"}
}

var digitalHumanLegacyIDs = map[string]string{
	"dh-latentsync-lite":   DigitalHumanModelLatentSyncLite,
	"dh-infinitetalk-fast": DigitalHumanModelInfiniteTalkFast,
	"dh-infinitetalk-pro":  DigitalHumanModelInfiniteTalkPro,
	"dh-nova":              DigitalHumanModelNova,
	"dh-aria":              DigitalHumanModelAria,
}

// CanonicalDigitalHumanModel normalizes exact model IDs, never voice names or substrings.
func CanonicalDigitalHumanModel(model string) string {
	id := strings.ToLower(strings.TrimSpace(model))
	if canonical, ok := digitalHumanLegacyIDs[id]; ok {
		return canonical
	}
	return id
}

// DigitalHumanModelAliases is for lookups only. Public lists use DigitalHumanModels.
func DigitalHumanModelAliases(model string) []string {
	id := CanonicalDigitalHumanModel(model)
	for legacy, canonical := range digitalHumanLegacyIDs {
		if canonical == id {
			return []string{id, legacy}
		}
	}
	return nil
}

func DigitalHumanGroupAllowsModel(group *Group, model string) bool {
	return group != nil && digitalHumanListContains(group.ModelAllowlist.Models, model)
}

func digitalHumanListContains(models []string, model string) bool {
	if !IsDigitalHumanVideoModel(model) {
		return false
	}
	id := CanonicalDigitalHumanModel(model)
	return slices.ContainsFunc(models, func(entry string) bool {
		return CanonicalDigitalHumanModel(entry) == id
	})
}

func canonicalDigitalHumanListing(ids []string) []string {
	if !slices.ContainsFunc(ids, IsDigitalHumanVideoModel) {
		return ids
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if IsDigitalHumanVideoModel(id) {
			id = CanonicalDigitalHumanModel(id)
			if slices.Contains(out, id) {
				continue
			}
		}
		out = append(out, id)
	}
	orderDigitalHumanModels(out, func(id string) string { return id })
	return out
}

// Keep unrelated models in place when multiple wallets or notices contribute cards.
func orderDigitalHumanModels[T any](items []T, id func(T) string) {
	var positions []int
	var models []T
	for i, item := range items {
		if IsDigitalHumanVideoModel(id(item)) {
			positions = append(positions, i)
			models = append(models, item)
		}
	}
	slices.SortStableFunc(models, func(a, b T) int {
		return slices.Index(digitalHumanModelOrder, CanonicalDigitalHumanModel(id(a))) - slices.Index(digitalHumanModelOrder, CanonicalDigitalHumanModel(id(b)))
	})
	for i, pos := range positions {
		items[pos] = models[i]
	}
}

func digitalHumanNativeLongClipModel(model string) bool {
	model = CanonicalDigitalHumanModel(model)
	return model == DigitalHumanModelNova || model == DigitalHumanModelAria
}

func IsDigitalHumanVideoModel(model string) bool {
	_, ok := digitalHumanModelSpecs[CanonicalDigitalHumanModel(model)]
	return ok
}

func DigitalHumanModelSpecFor(model string) (DigitalHumanModelSpec, bool) {
	spec, ok := digitalHumanModelSpecs[CanonicalDigitalHumanModel(model)]
	return spec, ok
}

func DigitalHumanModels() []string {
	return slices.Clone(digitalHumanModelOrder)
}

func IsDigitalHumanVideoTaskID(id string) bool {
	return dhPublicIDPattern.MatchString(strings.TrimSpace(id))
}

func DigitalHumanTierForSize(model, size string) string {
	spec, ok := DigitalHumanModelSpecFor(model)
	if !ok {
		return VideoBillingResolution480P
	}
	s := strings.ToLower(strings.TrimSpace(size))
	if s == "" {
		s = spec.DefaultSize
	}
	if tier, exists := spec.SizePriceTier[s]; exists {
		return tier
	}
	return VideoBillingResolution480P
}

func DigitalHumanDefaultRateForTier(model, tier string) float64 {
	spec, ok := DigitalHumanModelSpecFor(model)
	if !ok {
		return 0
	}
	t := strings.ToLower(strings.TrimSpace(tier))
	for size, mappedTier := range spec.SizePriceTier {
		if mappedTier == t {
			return spec.SizePriceCNY[size]
		}
	}
	return spec.SizePriceCNY[spec.DefaultSize]
}

func IsDigitalHumanVideoGroup(group *Group) bool {
	return group != nil && group.Platform == PlatformOpenAI && !group.IsSubscriptionType() &&
		GroupAllowsImageGeneration(group) && group.ModelAllowlist.Enabled &&
		onlyVideoFamily(group.ModelAllowlist.Models, VideoLaneDigitalHuman)
}

func isConfiguredDigitalHumanGroup(cfg *config.Config, group *Group) bool {
	if cfg == nil || group == nil || !cfg.DigitalHuman.Enabled {
		return false
	}
	if isConfiguredUnifiedVideoGroup(cfg, group) {
		return true
	}
	if cfg.Gateway.DigitalHumanGroupID > 0 && group.ID == cfg.Gateway.DigitalHumanGroupID && isVideoStudioModelOnly(group) {
		return true
	}
	return IsDigitalHumanVideoGroup(group) && group.IsExclusive
}

func isDigitalHumanModelAvailable(cfg *config.Config, model string) bool {
	if cfg == nil || !cfg.DigitalHuman.Enabled || !IsDigitalHumanVideoModel(model) {
		return false
	}
	switch CanonicalDigitalHumanModel(model) {
	case DigitalHumanModelAria:
		return heygenReady(cfg.DigitalHuman)
	case DigitalHumanModelNova:
		return cfg.DigitalHuman.ViduEnabled
	default:
		return true
	}
}

func (s *OpenAIGatewayService) CanSubmitDigitalHumanVideo(group *Group, model string) bool {
	if s == nil || !isDigitalHumanModelAvailable(s.cfg, model) {
		return false
	}
	if !DigitalHumanGroupAllowsModel(group, model) {
		return false
	}
	return isConfiguredDigitalHumanGroup(s.cfg, group)
}

func (s *OpenAIGatewayService) SetDigitalHumanDispatcher(fn func() *DigitalHumanDispatcher) {
	if s == nil {
		return
	}
	s.digitalHumanDispatcherFn = fn
}

func (s *OpenAIGatewayService) digitalHumanDispatcher() *DigitalHumanDispatcher {
	if s == nil || s.digitalHumanDispatcherFn == nil {
		return nil
	}
	d := s.digitalHumanDispatcherFn()
	if d != nil {
		s.bindDigitalHumanModalLedger(d)
	}
	return d
}

func (s *OpenAIGatewayService) bindDigitalHumanModalLedger(d *DigitalHumanDispatcher) {
	if s == nil || d == nil {
		return
	}
	repo := s.digitalHumanVideoJobs()
	if repo == nil {
		return
	}
	if q, ok := repo.(digitalHumanMonthlyLedgerQuerier); ok {
		d.EnsureModalLedgerSync(func(ctx context.Context, monthStart time.Time) (DigitalHumanMonthlyLedgerSnapshot, error) {
			return q.QueryDigitalHumanMonthlyLedger(ctx, "modal", monthStart)
		})
		return
	}
	if q, ok := repo.(digitalHumanMonthlyCostQuerier); ok {
		d.EnsureModalLedgerSync(func(ctx context.Context, monthStart time.Time) (DigitalHumanMonthlyLedgerSnapshot, error) {
			spent, err := q.SumDigitalHumanMonthlyCostUSD(ctx, "modal", monthStart)
			if err != nil {
				return DigitalHumanMonthlyLedgerSnapshot{}, err
			}
			return DigitalHumanMonthlyLedgerSnapshot{SettledUSD: spent}, nil
		})
		return
	}
	d.RequireModalLedger()
}

// DigitalHumanEffectiveBilledSeconds computes the weighted billing seconds for a
// digital human clip: seconds up to threshold (default 60s) bill at 1.0x, while
// excess seconds above threshold bill at surchargeMultiplier (default 1.25x) to
// cover multi-segment overlap compute and seamless crossfade stitching.
func DigitalHumanEffectiveBilledSeconds(seconds, threshold int, surchargeMultiplier float64) float64 {
	if seconds <= 0 {
		return 0
	}
	if threshold <= 0 {
		threshold = DigitalHumanLongClipThresholdSeconds
	}
	if surchargeMultiplier < 1.0 || math.IsNaN(surchargeMultiplier) {
		surchargeMultiplier = DigitalHumanLongClipSurchargeMultiplier
	}
	if seconds <= threshold {
		return float64(seconds)
	}
	return float64(threshold) + float64(seconds-threshold)*surchargeMultiplier
}

// Native single-take models incur no segment overlap or stitching surcharge.
func digitalHumanPricingParams(cfg *config.Config, model string) (int, float64) {
	if digitalHumanNativeLongClipModel(model) {
		return DigitalHumanMaxSeconds, 1
	}
	return digitalHumanLongClipParams(cfg)
}

func digitalHumanLongClipParams(cfg *config.Config) (int, float64) {
	threshold := DigitalHumanLongClipThresholdSeconds
	mult := DigitalHumanLongClipSurchargeMultiplier
	if cfg != nil {
		if cfg.DigitalHuman.LongClipThresholdSeconds >= 10 {
			threshold = cfg.DigitalHuman.LongClipThresholdSeconds
		}
		if cfg.DigitalHuman.LongClipSurchargeMultiplier >= 1.0 && !math.IsNaN(cfg.DigitalHuman.LongClipSurchargeMultiplier) {
			mult = cfg.DigitalHuman.LongClipSurchargeMultiplier
		}
	}
	return threshold, mult
}

func dhChainSerialTimeoutSeconds(dh config.DigitalHumanConfig, chain []string) int {
	total := 0
	for _, name := range chain {
		switch name {
		case "colab_l4", "colab_big":
			if dh.ColabEnabled && dh.ColabRequestTimeoutSeconds > 0 {
				total += dh.ColabRequestTimeoutSeconds
			}
		case "modal":
			if dh.ModalEnabled && dh.ModalTimeoutSeconds > 0 {
				total += dh.ModalTimeoutSeconds
			}
		case "runninghub":
			if dh.RunningHubEnabled && dh.RunningHubTimeoutSeconds > 0 {
				total += dh.RunningHubTimeoutSeconds
			}
		case "ppio":
			if dh.PPIOEnabled && dh.PPIOTimeoutSeconds > 0 {
				total += dh.PPIOTimeoutSeconds
			}
		case "heygen":
			if dh.HeyGenEnabled && dh.HeyGenTimeoutSeconds > 0 {
				total += dh.HeyGenTimeoutSeconds
			}
		case "vidu":
			if dh.ViduEnabled && dh.ViduTimeoutSeconds > 0 {
				total += dh.ViduTimeoutSeconds
			}
		case "ai302":
			if dh.AI302Enabled && dh.AI302TimeoutSeconds > 0 {
				total += dh.AI302TimeoutSeconds
			}
		}
	}
	return total
}

// digitalHumanExecuteTimeout guarantees the outer job context is always longer
// than the worst-case active fallback chain (bounded by the 3h staging TTL) so
// Sub2API never abandons a live paid render mid-flight.
func (s *OpenAIGatewayService) digitalHumanExecuteTimeout(seconds int, inputKind string, model ...string) time.Duration {
	timeout := digitalHumanJobExecuteTimeout
	if s != nil && s.cfg != nil {
		dh := s.cfg.DigitalHuman
		maxProvSec := slices.Max([]int{dh.RunningHubTimeoutSeconds, dh.ColabRequestTimeoutSeconds, dh.ModalTimeoutSeconds, dh.PPIOTimeoutSeconds, dh.AI302TimeoutSeconds})
		chainSec := max(dhChainSerialTimeoutSeconds(dh, dh.A1Providers), dhChainSerialTimeoutSeconds(dh, dh.B1Providers))
		if dh.HeyGenEnabled {
			maxProvSec = max(maxProvSec, dh.HeyGenTimeoutSeconds)
			chainSec = max(chainSec, dhChainSerialTimeoutSeconds(dh, dh.D1Providers))
		}
		if dh.ViduEnabled {
			maxProvSec = max(maxProvSec, dh.ViduTimeoutSeconds)
			chainSec = max(chainSec, dhChainSerialTimeoutSeconds(dh, dh.C1Providers))
		}
		effectiveSec := max(maxProvSec, chainSec)
		// Cap single-segment execution under the 3h staging presign window while
		// still keeping room for Colab -> Modal serial failover plus archiving.
		const maxSingleChainSec = 9300 // 2h35m (+16m buffer = 2h51m < 3h presign TTL)
		if effectiveSec > maxSingleChainSec {
			effectiveSec = maxSingleChainSec
		}
		if effectiveSec > 0 {
			candidate := time.Duration(effectiveSec)*time.Second + 16*time.Minute
			if candidate > timeout {
				timeout = candidate
			}
		}
		threshold, _ := digitalHumanLongClipParams(s.cfg)
		if (len(model) == 0 || !digitalHumanNativeLongClipModel(model[0])) && seconds > min(60, threshold) {
			target := dh.SegmentTargetSeconds
			if target < 15 {
				target = 40
			}
			segs := max(2, int(math.Ceil(float64(seconds)/float64(target))))
			parallel := 1
			if inputKind == DigitalHumanInputPlateVideo {
				parallel = dh.SegmentMaxConcurrency
				if parallel <= 0 {
					parallel = 2
				}
			}
			batches := (segs + parallel - 1) / parallel
			perBatchSec := max(maxProvSec, effectiveSec)
			segBudget := time.Duration(batches)*(time.Duration(perBatchSec)*time.Second+5*time.Minute) + 20*time.Minute
			if segBudget > timeout {
				timeout = segBudget
			}
		}
	}

	return min(timeout, 4*time.Hour)
}

func (s *OpenAIGatewayService) StopDigitalHumanJobs(ctx context.Context) error {
	if s == nil {
		return nil
	}
	s.dhCloseMu.Lock()
	s.dhClosed = true
	cancelRec := s.dhReconcileCancel
	doneRec := s.dhReconcileDone
	s.dhReconcileCancel = nil
	s.dhReconcileDone = nil
	s.dhCloseMu.Unlock()
	if cancelRec != nil {
		cancelRec()
	}
	done := make(chan struct{})
	go func() {
		if doneRec != nil {
			<-doneRec
		}
		s.dhWG.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// DigitalHumanVideoJob extends DurableVideoJob with digital human framing, provider,
// and cost tracking fields persisted in digital_human_video_jobs.
type DigitalHumanVideoJob struct {
	FailureCategory, FailureStage, UpstreamErrorCode string
	DurableVideoJob
	Tier             DigitalHumanTier
	Size             string
	CropMode         string
	InputKind        string
	Provider         string
	BilledSec        float64
	EstimatedCostUSD float64
	MediaObjectKey   string
	StagedOutputKey  string
	IsSegmented      bool
	StitchedStageKey string
	MasterDurationMS int
	NextPollAt       time.Time
	UpdatedAt        time.Time
}

type DigitalHumanSegment struct {
	Index, StartMS, EndMS                                   int
	Provider, NativeID, State, StagedOutputKey, FailureCode string
	BilledSec, EstimatedCostUSD                             float64
}

type DigitalHumanVideoJobRepository interface {
	ReserveDigitalHumanJob(ctx context.Context, job DigitalHumanVideoJob, publicEnabled bool) error
	FindDigitalHumanJob(ctx context.Context, publicID string, userID, keyID, groupID int64) (*DigitalHumanVideoJob, error)
	CompleteDigitalHumanJob(ctx context.Context, id, provider, externalJobID, mediaObjectKey string, billedSec, estimatedCostUSD float64) (bool, error)
	FailDigitalHumanJob(ctx context.Context, id, provider, externalJobID, code, message string) (bool, error)
	ReviewDigitalHumanJob(ctx context.Context, id, provider, externalJobID, reason, code, message string) (bool, error)
	ClaimDueReviewDigitalHumanJobs(ctx context.Context, limit int) ([]*DigitalHumanVideoJob, error)
	RescheduleDigitalHumanReview(ctx context.Context, id string, lease time.Time, delay time.Duration) error
	RecordDigitalHumanSubmission(ctx context.Context, id string, index int, provider, nativeID, stagedOutputKey string) error
	PlanDigitalHumanSegments(ctx context.Context, id string, masterMS int, segments []DigitalHumanSegment) error
	SaveDigitalHumanSegment(ctx context.Context, id string, seg DigitalHumanSegment) error
	ListDigitalHumanSegments(ctx context.Context, id string) ([]DigitalHumanSegment, error)
	RecordDigitalHumanStitch(ctx context.Context, id, key string) error
}

type digitalHumanVideoLedgerProvider interface {
	DigitalHumanVideoJobs() DigitalHumanVideoJobRepository
}

func (s *OpenAIGatewayService) digitalHumanVideoJobs() DigitalHumanVideoJobRepository {
	if s == nil || s.usageBillingRepo == nil {
		return nil
	}
	if p, ok := s.usageBillingRepo.(digitalHumanVideoLedgerProvider); ok {
		return p.DigitalHumanVideoJobs()
	}
	return nil
}

// DigitalHumanVideoRequest holds a validated digital human video studio / CLI request.
type DigitalHumanVideoRequest struct {
	Model          string
	Prompt         string
	Seconds        int
	DetectedAudioS int
	Size           string
	CropMode       string
	CropYRatio     float64
	QuoteID        string
	InputKind      string // "plate_video" | "portrait_image"
	VisualSource   string // HTTPS URL or data:video/... / data:image/...
	AudioSource    string // HTTPS URL or data:audio/...
	Media          CCMediaList
}

func (r *DigitalHumanVideoRequest) Info() GrokMediaRequestInfo {
	return GrokMediaRequestInfo{
		Model:           r.Model,
		Prompt:          r.Prompt,
		Size:            r.Size,
		Resolution:      DigitalHumanTierForSize(r.Model, r.Size),
		DurationSeconds: r.Seconds,
	}
}

// NormalizeDigitalHumanFraming validates and resolves default size and crop_mode
// for a digital human model.
func NormalizeDigitalHumanFraming(model, size, cropMode string) (string, string, error) {
	spec, ok := DigitalHumanModelSpecFor(model)
	if !ok {
		return "", "", ErrDigitalHumanInvalid
	}
	s := strings.ToLower(strings.TrimSpace(size))
	cm := strings.ToLower(strings.TrimSpace(cropMode))
	switch spec.ID {
	case DigitalHumanModelLatentSyncLite:
		if s == "" {
			s = DigitalHumanSizeOriginal
		}
		if s != DigitalHumanSizeOriginal {
			return "", "", errors.New("数字人 Echo 保持原视频底片画幅（size 仅支持 original 或留空）")
		}
		if cm == "" {
			cm = DigitalHumanCropNone
		}
		if cm != DigitalHumanCropNone {
			return "", "", errors.New("数字人 Echo 仅支持原画幅换口型（crop_mode 仅支持 none 或留空）")
		}
		return s, cm, nil
	case DigitalHumanModelAria:
		s = firstNonEmpty(s, spec.DefaultSize)
		cm = firstNonEmpty(cm, spec.DefaultCropMode)
		if !slices.Contains(spec.Sizes, s) || cm != DigitalHumanCropNone {
			return "", "", errors.New("数字人 Aria 仅支持 1080p，crop_mode 仅支持 none 或留空")
		}
		return s, cm, nil
	case DigitalHumanModelNova:
		s = firstNonEmpty(s, spec.DefaultSize)
		cm = firstNonEmpty(cm, spec.DefaultCropMode)
		if !slices.Contains(spec.Sizes, s) || cm != DigitalHumanCropNone {
			return "", "", errors.New("数字人 Nova 仅支持 540p / 720p / 1080p，crop_mode 仅支持 none 或留空")
		}
		return s, cm, nil
	case DigitalHumanModelInfiniteTalkFast, DigitalHumanModelInfiniteTalkPro:
		if s == "" {
			if cm == DigitalHumanCropNone {
				s = DigitalHumanSizePortrait
			} else {
				s = DigitalHumanSizeAvatar
			}
		}
		if !slices.Contains(spec.Sizes, s) {
			return "", "", fmt.Errorf("当前档位支持画幅：%s", strings.Join(spec.Sizes, " / "))
		}
		isSquare := s == DigitalHumanSizeAvatar || s == DigitalHumanSizeSquareHD
		if cm == "" {
			if isSquare {
				cm = DigitalHumanCropAvatarSquare
			} else {
				cm = DigitalHumanCropNone
			}
		}
		if !slices.Contains(spec.CropModes, cm) {
			return "", "", errors.New("crop_mode 仅支持 avatar_square（1:1 居中裁切）或 none（原构图全画幅）")
		}
		if !isSquare && cm == DigitalHumanCropAvatarSquare {
			return "", "", fmt.Errorf("%s 竖屏/横屏全画幅需搭配 crop_mode=none；人像居中裁切仅适用于 1:1 方形画幅（480x480 / 720x720）", s)
		}
		return s, cm, nil
	default:
		return "", "", ErrDigitalHumanInvalid
	}
}

// ProbeDigitalHumanAudioSeconds decodes a data:audio/... URI, measures its duration,
// and returns the ceiling billed seconds clamped to [5, 180] with 250 ms container tolerance.
func ProbeDigitalHumanAudioSeconds(ctx context.Context, audioDataURL string) (int, int, error) {
	mimeType, raw, err := decodeDigitalHumanDataURL(audioDataURL, "audio")
	if err != nil {
		return 0, 0, err
	}
	_, probe, fallbackMS := ProbeAudioMedia(ctx, raw, mimeType)
	var durMS int64
	if probe != nil {
		durMS = probe.EffectiveDurationMS()
	}
	if durMS <= 0 && fallbackMS > 0 {
		durMS = int64(fallbackMS)
	}
	if durMS <= 0 {
		return 0, 0, nil
	}
	if durMS > int64(DigitalHumanMaxSeconds)*1000+250 {
		return 0, int(durMS), fmt.Errorf("驱动音频时长 %.1f 秒超过数字人单次 %d 秒上限，请分段配音后生成", float64(durMS)/1000.0, DigitalHumanMaxSeconds)
	}
	billed := int(math.Ceil(float64(durMS) / 1000.0))
	if billed < DigitalHumanMinSeconds {
		billed = DigitalHumanMinSeconds
	}
	if billed > DigitalHumanMaxSeconds {
		billed = DigitalHumanMaxSeconds
	}
	return billed, int(durMS), nil
}

func decodeDigitalHumanDataURL(raw, expectedPrefix string) (string, []byte, error) {
	head, payload, ok := strings.Cut(strings.TrimSpace(raw), ",")
	if !ok || !strings.HasPrefix(head, "data:") || !strings.HasSuffix(head, ";base64") {
		return "", nil, errors.New("无效的内联媒体数据格式")
	}
	mimeType := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(head, "data:"), ";base64")))
	if expectedPrefix != "" && !strings.HasPrefix(mimeType, expectedPrefix+"/") {
		return "", nil, fmt.Errorf("媒体类型 %s 与期望类型 %s 不匹配", mimeType, expectedPrefix)
	}
	if len(payload) > base64.StdEncoding.EncodedLen(digitalHumanInlineMediaMaxBytes) {
		return "", nil, errors.New("内联媒体文件超过 20 MiB 上限，请先上传至长期资产后使用 asset:// 引用")
	}
	decoded, err := base64.StdEncoding.DecodeString(payload)
	if err != nil || len(decoded) == 0 || len(decoded) > digitalHumanInlineMediaMaxBytes {
		return "", nil, errors.New("内联媒体解码失败或超出体积上限")
	}
	return mimeType, decoded, nil
}

func validDigitalHumanSourceURL(raw, kind string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false
	}
	if strings.HasPrefix(raw, "data:") {
		head, _, ok := strings.Cut(raw, ",")
		if !ok || !strings.HasSuffix(head, ";base64") {
			return false
		}
		mimeType := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(head, "data:"), ";base64")))
		return strings.HasPrefix(mimeType, kind+"/")
	}
	return dhMediaURL(raw)
}

// ParseDigitalHumanVideoRequest parses the normalized VideoStudio provider body
// (or direct JSON body) for a digital human model.
func ParseDigitalHumanVideoRequest(ctx context.Context, body []byte) (*DigitalHumanVideoRequest, error) {
	var raw struct {
		Model      string      `json:"model"`
		Prompt     string      `json:"prompt"`
		Seconds    int         `json:"seconds"`
		Size       string      `json:"size"`
		CropMode   string      `json:"crop_mode"`
		CropYRatio float64     `json:"crop_y_ratio"`
		QuoteID    string      `json:"quote_id"`
		Media      CCMediaList `json:"media"`
		VideoURL   string      `json:"video_url"`
		ImageURL   string      `json:"image_url"`
		AudioURL   string      `json:"audio_url"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, ErrDigitalHumanInvalid
	}
	model := CanonicalDigitalHumanModel(raw.Model)
	spec, ok := DigitalHumanModelSpecFor(model)
	if !ok {
		return nil, ErrDigitalHumanInvalid
	}
	size, cropMode, err := NormalizeDigitalHumanFraming(model, raw.Size, raw.CropMode)
	if err != nil {
		return nil, err
	}
	if math.IsNaN(raw.CropYRatio) || raw.CropYRatio < 0 || raw.CropYRatio > 0.5 {
		return nil, errors.New("crop_y_ratio 须在 0 到 0.5 之间")
	}

	media := slices.Clone(raw.Media)
	if strings.TrimSpace(raw.VideoURL) != "" {
		media = append(media, CCVideoMedia{Type: "reference_video", URL: strings.TrimSpace(raw.VideoURL)})
	}
	if strings.TrimSpace(raw.ImageURL) != "" {
		media = append(media, CCVideoMedia{Type: "reference_image", URL: strings.TrimSpace(raw.ImageURL)})
	}
	if strings.TrimSpace(raw.AudioURL) != "" {
		media = append(media, CCVideoMedia{Type: "reference_audio", URL: strings.TrimSpace(raw.AudioURL)})
	}

	var videos, images, audios []string
	for _, m := range media {
		u := strings.TrimSpace(m.URL)
		switch m.Type {
		case "reference_video":
			videos = append(videos, u)
		case "reference_image", "first_frame":
			images = append(images, u)
		case "reference_audio", "reference_voice":
			audios = append(audios, u)
		default:
			return nil, errors.New("数字人素材仅支持视频底片、正面人像图或驱动音频")
		}
	}
	if len(audios) != 1 {
		return nil, errors.New("数字人口播必须提供且仅提供 1 条驱动音频（支持上传音频或引用音频资产）")
	}
	if !validDigitalHumanSourceURL(audios[0], "audio") {
		return nil, errors.New("驱动音频须为有效的 HTTPS 链接或支持的音频文件（MP3/WAV/M4A/OGG/FLAC）")
	}
	if !spec.SupportsPlateVideo && (len(videos) != 0 || len(images) != 1) {
		return nil, digitalHumanPortraitRequired(spec)
	}
	if len(videos) > 1 || len(images) > 1 || (len(videos) == 0 && len(images) == 0) || (len(videos) > 0 && len(images) > 0) {
		return nil, errors.New("请提供 1 段视频底片（推荐）或 1 张正面人像图（二选一，不可同时传入）")
	}

	inputKind := DigitalHumanInputPlateVideo
	visualSource := ""
	if len(videos) == 1 {
		if !validDigitalHumanSourceURL(videos[0], "video") {
			return nil, errors.New("视频底片须为有效的 HTTPS 链接或 MP4/WebM 视频文件")
		}
		visualSource = videos[0]
	} else {
		if !spec.SupportsPortraitImage {
			return nil, errors.New("数字人 Echo 仅支持视频底片；单图直出可选择 Pulse、Aura、Nova 或 Aria")
		}
		if !validDigitalHumanSourceURL(images[0], "image") {
			return nil, errors.New("人像图须为有效的 HTTPS 链接或 PNG/JPEG/WebP 图片")
		}
		inputKind = DigitalHumanInputPortraitImage
		visualSource = images[0]
	}

	seconds := raw.Seconds
	detectedAudioS := 0
	if strings.HasPrefix(audios[0], "data:") {
		probedSec, _, probeErr := ProbeDigitalHumanAudioSeconds(ctx, audios[0])
		if probeErr != nil {
			return nil, probeErr
		}
		if probedSec > 0 {
			detectedAudioS = probedSec
			if seconds <= 0 {
				seconds = probedSec
			} else if probedSec > seconds {
				return nil, fmt.Errorf("驱动音频实测向上取整为 %d 秒，超过提交时长 %d 秒，请按实测时长重新报价", probedSec, seconds)
			}
		}
	}
	if seconds < DigitalHumanMinSeconds || seconds > DigitalHumanMaxSeconds {
		return nil, fmt.Errorf("数字人计费时长须在 %d-%d 秒之间（按驱动音频向上取整，最低 %d 秒起计）", DigitalHumanMinSeconds, DigitalHumanMaxSeconds, DigitalHumanMinSeconds)
	}

	return &DigitalHumanVideoRequest{
		Model:          model,
		Prompt:         strings.TrimSpace(raw.Prompt),
		Seconds:        seconds,
		DetectedAudioS: detectedAudioS,
		Size:           size,
		CropMode:       cropMode,
		CropYRatio:     raw.CropYRatio,
		QuoteID:        strings.TrimSpace(raw.QuoteID),
		InputKind:      inputKind,
		VisualSource:   visualSource,
		AudioSource:    audios[0],
		Media:          media,
	}, nil
}

const dhHandoffMessage = "数字人任务已移交后台续查，费用仍冻结，请查询原任务，切勿重复提交"

// PublicFailure keeps provider-specific codes and persisted diagnostics out of both receipt APIs.
func (j *DigitalHumanVideoJob) PublicFailure() *VideoStudioJobError {
	code := j.FailureCode
	if code == "" || digitalHumanPrivateCode.MatchString(code) {
		code = "digital_human_failed"
	}
	return &VideoStudioJobError{Code: code, Message: digitalHumanFailureMessage(j.FailureCode)}
}

// DigitalHumanVideoPublic formats a DigitalHumanVideoJob into the standard video receipt JSON.
func DigitalHumanVideoPublic(j *DigitalHumanVideoJob) gin.H {
	if j == nil {
		return gin.H{}
	}
	status := j.State
	if status == "pending" || status == "submitting" {
		status = "in_progress"
	}
	out := gin.H{
		"id":         j.PublicID,
		"object":     "video",
		"model":      CanonicalDigitalHumanModel(j.Model),
		"status":     status,
		"created_at": j.CreatedAt.Unix(),
		"seconds":    j.Seconds,
		"resolution": j.Resolution,
		"size":       j.Size,
		"crop_mode":  j.CropMode,
		"input_kind": j.InputKind,
	}
	switch status {
	case "completed":
		out["usage"] = gin.H{"duration_seconds": j.Seconds}
		out["video_url"] = "/v1/videos/" + j.PublicID + "/content"
	case "failed":
		failure := j.PublicFailure()
		code := failure.Code
		out["error"] = gin.H{"code": code, "message": failure.Message}
		if code == "upstream_rate_limited" || code == "submission_not_sent" || code == "503" || code == "429" || code == "DISABLED" || code == "QUOTA_EXCEEDED" {
			out["retry_policy"] = "retry_after_delay"
			out["charged"] = false
		}
	case "review":
		videoReview(out)
		if j.ReviewReason == "handoff_poll" {
			out["message"] = dhHandoffMessage
			out["error"] = gin.H{"code": "handoff_poll", "message": dhHandoffMessage}
		}
	}
	return out
}

func (s *OpenAIGatewayService) FindDigitalHumanVideoJob(ctx context.Context, key *APIKey, publicID string) (*DigitalHumanVideoJob, error) {
	repo := s.digitalHumanVideoJobs()
	if repo == nil || key == nil || key.GroupID == nil || key.Group == nil || key.Group.ID != *key.GroupID || !IsDigitalHumanVideoTaskID(publicID) {
		return nil, nil
	}
	job, err := repo.FindDigitalHumanJob(ctx, publicID, key.UserID, key.ID, *key.GroupID)
	if err != nil || job == nil || job.PublicID != publicID || job.UserID != key.UserID || job.APIKeyID != key.ID || job.GroupID != *key.GroupID {
		return nil, err
	}
	return job, nil
}

// SubmitDigitalHumanVideoJob validates authorization, pricing revision, and inputs,
// stages inline media to private object storage with short-lived signed URLs,
// reserves funds in digital_human_video_jobs, and dispatches asynchronously via
// OpsService.DigitalHumanDispatcher().
func (s *OpenAIGatewayService) SubmitDigitalHumanVideoJob(ctx context.Context, key *APIKey, req *DigitalHumanVideoRequest) (*DigitalHumanVideoJob, error) {
	repo := s.digitalHumanVideoJobs()
	dispatcher := s.digitalHumanDispatcher()
	if s == nil || s.cfg == nil || !s.cfg.DigitalHuman.Enabled || repo == nil || dispatcher == nil || key == nil || key.GroupID == nil || req == nil || !runtimegate.SharedWorkAllowed() {
		return nil, ErrDigitalHumanUnavailable
	}
	normalized := *req
	normalized.Model = CanonicalDigitalHumanModel(req.Model)
	req = &normalized
	spec, ok := DigitalHumanModelSpecFor(req.Model)
	if !ok {
		return nil, ErrDigitalHumanInvalid
	}
	if !spec.SupportsPlateVideo && req.InputKind != DigitalHumanInputPortraitImage {
		return nil, digitalHumanPortraitRequired(spec)
	}

	k := *key
	if s.channelService != nil && s.channelService.groupRepo != nil {
		g, err := s.channelService.groupRepo.GetByIDLite(ctx, *key.GroupID)
		if err != nil {
			return nil, ErrDigitalHumanUnavailable
		}
		k.Group = g
	}
	if !s.CanSubmitDigitalHumanVideo(k.Group, req.Model) {
		return nil, ErrGoodPutVideoGroup
	}

	factor, err := s.freshStudioVideoRate(ctx, &k)
	if err != nil {
		return nil, ErrDigitalHumanUnavailable
	}
	m := studioModel(req.Model)
	m.KeyID = k.ID
	m.GroupID = k.Group.ID
	if !s.priceVideoStudioModel(ctx, &k, &m, factor) {
		return nil, ErrDigitalHumanQuote
	}
	price, priced := m.QuoteFor(req.Size, req.Seconds)
	if !priced {
		return nil, ErrDigitalHumanQuote
	}
	studio, _ := ctx.Value(videoStudioQuoteKey{}).(videoStudioQuote)
	if req.QuoteID != "" && !m.AcceptsQuote(req.QuoteID, false) {
		return nil, ErrDigitalHumanQuote
	}
	if !acceptsStudioQuote(ctx, price, m.Currency) {
		return nil, ErrDigitalHumanQuote
	}

	// Reference amount is the 1x base price before user/group rate multiplier.
	tier := DigitalHumanTierForSize(req.Model, req.Size)
	rawRate := s.resolveDigitalHumanRawRate(ctx, &k, req.Model, tier)
	consumption := 1.0
	if s.resolver != nil && videoGroupPricingModel(k.Group, req.Model) != "" && s.billingService != nil {
		consumption = s.billingService.modelConsumptionMultiplier(req.Model)
	}
	longThreshold, longMult := digitalHumanPricingParams(s.cfg, req.Model)
	effectiveSec := DigitalHumanEffectiveBilledSeconds(req.Seconds, longThreshold, longMult)
	refAmount, _ := quoteVideoTierAmountFloat(rawRate, effectiveSec, 1.0, consumption, s.billingService.currentCurrencyPolicy(), &k)
	if !finitePositiveVideoCost(refAmount) {
		refAmount = price
	}

	jobID := uuid.NewString()
	publicID := "dhv_" + strings.ReplaceAll(uuid.NewString(), "-", "")

	// Materialize signed HTTPS URLs for any inline base64 media before reserving funds,
	// so missing object storage rejects cleanly with zero hold churn.
	visualURL, visualStageKey, err := s.prepareDigitalHumanMediaURL(ctx, k.UserID, jobID, req.InputKind, req.VisualSource)
	if err != nil {
		return nil, err
	}
	audioURL, audioStageKey, err := s.prepareDigitalHumanMediaURL(ctx, k.UserID, jobID, "audio", req.AudioSource)
	if err != nil {
		if visualStageKey != "" && s.mediaCloud != nil {
			s.mediaCloud.DeleteDigitalHumanStaging(context.WithoutCancel(ctx), []string{visualStageKey})
		}
		return nil, err
	}
	var stagingKeys []string
	if visualStageKey != "" {
		stagingKeys = append(stagingKeys, visualStageKey)
	}
	if audioStageKey != "" {
		stagingKeys = append(stagingKeys, audioStageKey)
	}
	var outputStageKey, outputPutURL string
	// Per-provider output staging keys are minted on demand inside
	// executeDigitalHumanJob / executeSegmentedDigitalHumanJob so late uploads
	// from a failed/timed-out attempt can never overwrite the winning output.

	billingUID, teamID := EffectiveCLIBillingUserID(ctx, k.UserID)
	now := time.Now()
	job := DigitalHumanVideoJob{
		DurableVideoJob: DurableVideoJob{
			ID:                jobID,
			PublicID:          publicID,
			Model:             req.Model,
			Lane:              VideoLaneDigitalHuman,
			UserID:            k.UserID,
			BillingUserID:     billingUID,
			TeamID:            teamID,
			APIKeyID:          k.ID,
			GroupID:           *k.GroupID,
			AccountID:         0,
			Seconds:           req.Seconds,
			Resolution:        tier,
			State:             "pending",
			HoldAmount:        price,
			ReferenceAmount:   refAmount,
			Multiplier:        factor,
			Currency:          m.Currency,
			AccountRate:       1,
			StudioGroupShared: k.ID == VideoStudioWalletSlot && studioSharedGroup(s.cfg, k.Group),
			StudioRequestID:   studio.requestID,
			CreatedAt:         now,
		},
		Tier:       spec.Tier,
		Size:       req.Size,
		CropMode:   req.CropMode,
		InputKind:  req.InputKind,
		UpdatedAt:  now,
		NextPollAt: now.Add(s.digitalHumanExecuteTimeout(req.Seconds, req.InputKind, req.Model) + 15*time.Minute),
	}

	publicEnabled := isConfiguredUnifiedVideoGroup(s.cfg, k.Group) ||
		(s.cfg.Gateway.DigitalHumanGroupID > 0 && s.cfg.Gateway.DigitalHumanGroupID == k.Group.ID)
	if err := repo.ReserveDigitalHumanJob(ctx, job, publicEnabled); err != nil {
		if s.mediaCloud != nil && len(stagingKeys) > 0 {
			s.mediaCloud.DeleteDigitalHumanStaging(context.WithoutCancel(ctx), stagingKeys)
		}
		return nil, err
	}
	s.invalidateGoodPutWallet(context.WithoutCancel(ctx), job.EffectiveBillingUserID())

	dhReq := DigitalHumanRequest{
		AudioSeconds: req.Seconds,
		RequestID:    job.ID, audioStageKey: audioStageKey, visualStageKey: visualStageKey,
		Tier:         spec.Tier,
		Engine:       spec.Engine,
		InputKind:    req.InputKind,
		VideoURL:     visualURL,
		AudioURL:     audioURL,
		OutputPutURL: outputPutURL,
		Prompt:       req.Prompt,
		CropMode:     req.CropMode,
		CropYRatio:   req.CropYRatio,
	}
	if req.Size != "" && req.Size != DigitalHumanSizeOriginal {
		dhReq.TargetSize = req.Size
	}

	s.dhCloseMu.Lock()
	closed := s.dhClosed
	if !closed {
		s.dhWG.Add(1)
	}
	s.dhCloseMu.Unlock()
	if closed {
		if err := dhPersist(func(c context.Context) error {
			_, err := repo.FailDigitalHumanJob(c, job.ID, "", "", "service_shutting_down", "服务正在重启，未提交推理，费用已退回")
			return err
		}); err != nil {
			return nil, err
		}
		if s.mediaCloud != nil && len(stagingKeys) > 0 {
			s.mediaCloud.DeleteDigitalHumanStaging(context.WithoutCancel(ctx), stagingKeys)
		}
		return nil, ErrDigitalHumanUnavailable
	}

	go func() {
		defer s.dhWG.Done()
		s.executeDigitalHumanJob(repo, dispatcher, job, dhReq, outputStageKey, stagingKeys)
	}()

	return &job, nil
}

func (s *OpenAIGatewayService) prepareDigitalHumanMediaURL(ctx context.Context, userID int64, jobID, role, source string) (string, string, error) {
	source = strings.TrimSpace(source)
	if dhMediaURL(source) {
		return source, "", nil
	}
	if !strings.HasPrefix(source, "data:") {
		return "", "", ErrDigitalHumanInvalid
	}
	if s.mediaCloud == nil || !s.mediaCloud.DigitalAssetObjectStoreEnabled() {
		return "", "", ErrDigitalHumanInputStage
	}
	expectedPrefix := "video"
	switch role {
	case DigitalHumanInputPortraitImage:
		expectedPrefix = "image"
	case "audio":
		expectedPrefix = "audio"
	}
	mimeType, raw, err := decodeDigitalHumanDataURL(source, expectedPrefix)
	if err != nil {
		return "", "", err
	}
	key, signedURL, err := s.mediaCloud.StageDigitalHumanInput(ctx, userID, jobID, role, mimeType, raw)
	if err != nil {
		slog.Warn("digital_human.input_stage_failed",
			"user_id", userID,
			"job_id", jobID,
			"role", role,
			"mime_type", mimeType,
			"size_bytes", len(raw),
			"error", err,
		)
		return "", "", ErrDigitalHumanInputUpload
	}
	return signedURL, key, nil
}

func (s *OpenAIGatewayService) archiveDigitalHumanResult(
	ctx context.Context,
	job DigitalHumanVideoJob,
	res *DigitalHumanResult,
	outputStageKey string,
) (string, error) {
	if !s.MediaCloudArchiveEnabled() {
		return "", ErrMediaCloudUnavailable
	}
	studioJobID := job.StudioRequestID
	if studioJobID == "" {
		studioJobID = job.ID
	}
	studioJob := VideoStudioJob{
		ID:      studioJobID,
		UserID:  job.UserID,
		KeyID:   job.APIKeyID,
		GroupID: job.GroupID,
		Model:   job.Model,
		Seconds: job.Seconds,
		Size:    job.Size,
		Lane:    VideoLaneDigitalHuman,
		Receipt: job.PublicID,
	}
	localFilm := job.IsSegmented && res != nil && res.localFilm != "" && res.Provider == "segmented"
	if job.IsSegmented || (!digitalHumanNativeLongClipModel(job.Model) && job.Seconds > 60) {
		prefix := fmt.Sprintf("%s/u%d/%s/stitched_", s.mediaCloud.digitalHumanStagingPrefix(), job.UserID, job.ID)
		if !job.IsSegmented || job.MasterDurationMS <= 0 || !localFilm && (job.StitchedStageKey != outputStageKey || !strings.HasPrefix(outputStageKey, prefix) || strings.ContainsAny(strings.TrimPrefix(outputStageKey, prefix), "/\\")) {
			return "", ErrMediaCloudUnavailable
		}
		studioJob.ActualDurationMS = int64(job.MasterDurationMS)
	}
	if old, lookupErr := s.mediaCloud.existingDigitalHumanArchive(ctx, studioJob); lookupErr != nil {
		return "", lookupErr
	} else if old != nil {
		if !job.IsSegmented && outputStageKey == "" {
			s.ackVideoAttempt(ctx, old.MediaObjectKey)
		}
		return old.MediaObjectKey, nil
	}
	if localFilm {
		film, e := os.Open(res.localFilm)
		if e != nil {
			return "", e
		}
		defer func() { _ = film.Close() }()
		info, e := film.Stat()
		if e != nil {
			return "", e
		}
		return s.archiveDHFile(ctx, studioJob, film, info.Size(), "video/mp4")
	}
	var attemptKey string
	if !job.IsSegmented && outputStageKey == "" && res != nil && !dhProviderUsesOutputPut(res.Provider) {
		ledger, ok := s.digitalHumanVideoJobs().(digitalHumanArchiveAttemptLedger)
		if !ok {
			return "", ErrMediaCloudUnavailable
		}
		// Digital human API-key jobs also archive under the Studio owner row.
		var info *DeliveryObjectStat
		var err error
		attemptKey, info, err = s.prepareVideoAttempt(ctx, DurableVideoJob{ID: job.ID, UserID: job.UserID}, &studioJob, func(previous, candidate string) (string, error) {
			return ledger.PersistDigitalHumanArchiveAttempt(ctx, job.ID, job.NextPollAt, previous, candidate)
		})
		if err != nil {
			return "", err
		}
		if info == nil && res.Provider == "runninghub" && dhMediaURL(res.OutputURL) {
			if relay := s.ccShanghaiFetcher(job.UserID); relay != nil {
				info, err = s.fetchCCArchive(ctx, relay, attemptKey, res.OutputURL)
				if err != nil {
					return "", err
				}
			}
		}
		if info != nil {
			if (res.OutputBytes > 0 && res.OutputBytes != info.Size) || (res.OutputSHA256 != "" && !strings.EqualFold(res.OutputSHA256, info.SHA256)) {
				return "", errDHInvalidFilm
			}
			if err = s.recordVideoAttempt(ctx, &studioJob, attemptKey, info); err != nil {
				return "", err
			}
			s.ackVideoAttempt(ctx, attemptKey)
			return studioJob.MediaObjectKey, nil
		}
	}
	var upload DigitalHumanUploadReceipt
	if !job.IsSegmented && outputStageKey != "" && (res == nil || dhProviderUsesOutputPut(res.Provider)) {
		if ledger, ok := s.digitalHumanVideoJobs().(dhUploadLedger); ok {
			var err error
			upload, err = ledger.DigitalHumanUploadDigest(ctx, outputStageKey)
			if err != nil {
				return "", err
			}
			if upload.OK {
				if res == nil {
					res = &DigitalHumanResult{Provider: job.Provider, OutputBytes: upload.Bytes, OutputSHA256: upload.SHA256}
				}
				if upload.StageKey != outputStageKey || upload.Bytes != res.OutputBytes || !strings.EqualFold(upload.SHA256, res.OutputSHA256) {
					return "", ErrMediaCloudUnavailable
				}
			}
		}
	}
	if !job.IsSegmented && outputStageKey != "" && res != nil && dhProviderUsesOutputPut(res.Provider) {
		if _, ok := s.mediaCloud.objectStore.(dhObjectCopier); ok {
			if _, err := s.validateDigitalHumanStagingKeyForJob(job, outputStageKey); err != nil {
				return "", err
			}
			if res.OutputBytes <= 0 || res.OutputBytes > digitalHumanOutputDownloadMaxBytes || !dhSHA256Pattern.MatchString(res.OutputSHA256) {
				return "", ErrMediaCloudUnavailable
			}
			ct := "video/mp4"
			if upload.OK {
				ct = upload.ContentType
			}
			dst := fmt.Sprintf("%s/u%d/%s/video-%s.mp4", s.mediaCloud.cosPrefix(), job.UserID, studioJob.ID, uuid.NewString())
			if err := s.mediaCloud.CopyObject(ctx, outputStageKey, dst, ct, map[string]string{"bytes": fmt.Sprint(res.OutputBytes), "sha256": res.OutputSHA256}); err != nil {
				if errors.Is(err, ErrBatchImageDeliveryObjectMissing) {
					return "", err
				}
				slog.Warn("digital human server-side copy failed; streaming from private staging")
			} else {
				meta, err := s.mediaCloud.recordVideoArchive(ctx, studioJob, dst, ct, res.OutputBytes, res.OutputSHA256, nil, "", []string{dst})
				if err != nil {
					return "", err
				}
				if meta == nil {
					return "", ErrMediaCloudUnavailable
				}
				return meta.MediaObjectKey, nil
			}
		}
	}
	tmp, err := os.CreateTemp("", "dh-output-*.mp4")
	if err != nil {
		return "", err
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()

	var (
		written     int64
		actualSHA   string
		contentType = "video/mp4"
	)

	// Direct-upload providers (Colab, Modal, PPIO) must always supply valid
	// bytes and 64-hex SHA256; Modal must additionally archive strictly from its
	// private staging object without ever falling back to unauthenticated GET.
	putProvider := !job.IsSegmented && res != nil && dhProviderUsesOutputPut(res.Provider)
	if putProvider {
		if res.OutputBytes <= 0 || !dhSHA256Pattern.MatchString(strings.TrimSpace(res.OutputSHA256)) {
			return "", errors.New("digital human output missing required bytes or sha256 metadata")
		}
		if res.Provider == "modal" && strings.TrimSpace(outputStageKey) == "" {
			return "", errors.New("digital human modal output missing private staging key")
		}
	}

	// Read strictly from the winning attempt's isolated staging object whenever
	// outputStageKey is present; never silently fall back to public HTTP GET.
	loadedFromStage := false
	if strings.TrimSpace(outputStageKey) != "" {
		if s.mediaCloud == nil {
			return "", ErrMediaCloudUnavailable
		}
		rc, size, ct, openErr := s.mediaCloud.OpenDigitalHumanStagingObject(ctx, outputStageKey)
		if openErr != nil {
			return "", fmt.Errorf("open digital human staging output: %w", openErr)
		}
		if size == 0 && res == nil && !job.IsSegmented {
			_ = rc.Close()
			return "", errDHInvalidFilm
		}
		h := sha256.New()
		n, copyErr := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(rc, digitalHumanOutputDownloadMaxBytes+1))
		_ = rc.Close()
		if copyErr != nil || n != size || n <= 0 || n > digitalHumanOutputDownloadMaxBytes {
			return "", errors.New("digital human winning staging output missing or unreadable")
		}
		written = n
		actualSHA = hex.EncodeToString(h.Sum(nil))
		if strings.TrimSpace(ct) != "" {
			contentType = ct
		}
		loadedFromStage = true
	}

	if !loadedFromStage {
		if res == nil || !dhMediaURL(res.OutputURL) {
			return "", errors.New("digital human result missing valid output URL")
		}
		fetchCtx, cancel := context.WithTimeout(ctx, digitalHumanOutputFetchTimeout)
		defer cancel()
		httpReq, err := http.NewRequestWithContext(fetchCtx, http.MethodGet, res.OutputURL, nil)
		if err != nil {
			return "", err
		}
		resp, err := dhMediaFetch(httpReq)
		if err != nil {
			return "", err
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return "", fmt.Errorf("digital human output fetch returned HTTP %d", resp.StatusCode)
		}
		if _, err := tmp.Seek(0, io.SeekStart); err != nil {
			return "", err
		}
		if err := tmp.Truncate(0); err != nil {
			return "", err
		}
		h := sha256.New()
		n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(resp.Body, digitalHumanOutputDownloadMaxBytes+1))
		if err != nil || n <= 0 || n > digitalHumanOutputDownloadMaxBytes {
			return "", errors.New("digital human output download failed or exceeded limit")
		}
		written = n
		actualSHA = hex.EncodeToString(h.Sum(nil))
		if ct := strings.TrimSpace(resp.Header.Get("Content-Type")); strings.HasPrefix(strings.ToLower(ct), "video/") {
			contentType = ct
		}
	}

	if !job.IsSegmented && res != nil {
		if (putProvider || res.OutputBytes > 0) && written != res.OutputBytes {
			return "", fmt.Errorf("%w: digital human output byte mismatch: expected %d, got %d", errDHInvalidFilm, res.OutputBytes, written)
		}
		if (putProvider || res.OutputSHA256 != "") && !strings.EqualFold(actualSHA, res.OutputSHA256) {
			return "", fmt.Errorf("%w: digital human output sha256 mismatch", errDHInvalidFilm)
		}
	}

	if job.IsSegmented || (!digitalHumanNativeLongClipModel(job.Model) && job.Seconds > 60) {
		if !loadedFromStage || outputStageKey == "" || job.StitchedStageKey != outputStageKey {
			return "", ErrMediaCloudUnavailable
		}
		if err := verifyDHFilm(ctx, tmp.Name(), job.Size, float64(job.MasterDurationMS)/1000); err != nil {
			return "", err
		}
	}
	if res == nil && !job.IsSegmented {
		var head [12]byte
		if _, err := tmp.ReadAt(head[:], 0); err != nil || shanghaidelivery.VideoContainer(head) == "" {
			return "", errDHInvalidFilm
		}
		contentType = shanghaidelivery.VideoContainer(head)
	}
	if attemptKey != "" {
		var head [12]byte
		if _, err := tmp.ReadAt(head[:], 0); err != nil {
			return "", errDHInvalidFilm
		}
		contentType = shanghaidelivery.VideoContainer(head)
		if contentType == "" {
			return "", errDHInvalidFilm
		}
		file := &ccVideoFile{File: tmp, size: written, contentType: contentType}
		info, err := s.putVideoAttempt(ctx, attemptKey, file)
		if err != nil {
			return "", err
		}
		if info.SHA256 != actualSHA {
			return "", errDHInvalidFilm
		}
		if err = s.recordVideoAttempt(ctx, &studioJob, attemptKey, info); err != nil {
			return "", err
		}
		s.previewCCStudioFile(ctx, studioJob, file)
		return studioJob.MediaObjectKey, nil
	}
	return s.archiveDHFile(ctx, studioJob, tmp, written, contentType)
}

var errDHInvalidFilm = errors.New("invalid digital human film")

func (s *OpenAIGatewayService) archiveDHFile(ctx context.Context, studioJob VideoStudioJob, tmp *os.File, written int64, contentType string) (string, error) {
	meta, err := s.mediaCloud.ArchiveVideoWithProbe(ctx, studioJob, tmp, written, contentType, nil, nil)
	if err != nil || meta == nil || meta.MediaObjectKey == "" {
		if err == nil {
			err = ErrMediaCloudUnavailable
		}
		return "", err
	}
	// Best-effort poster & duration probe using the already-downloaded file.
	studioJob.MediaObjectKey = meta.MediaObjectKey
	studioJob.MediaContentType = meta.MediaContentType
	studioJob.MediaSizeBytes = meta.MediaSizeBytes
	studioJob.MediaSHA256 = meta.MediaSHA256
	studioJob.MediaArchivedAt = &meta.ArchivedAt
	studioJob.MediaExpiresAt = &meta.ExpiresAt
	s.previewCCStudioFile(ctx, studioJob, &ccVideoFile{File: tmp, size: written, contentType: contentType})
	return meta.MediaObjectKey, nil
}

// Resolve the configured card name without changing the model persisted on the job.
func videoGroupPricingModel(g *Group, model string) string {
	if IsDigitalHumanVideoModel(model) {
		for _, id := range DigitalHumanModelAliases(model) {
			if matchGroupModelPricing(g, id) != nil {
				return id
			}
		}
	} else if matchGroupModelPricing(g, model) != nil {
		return model
	}
	return ""
}

func (s *OpenAIGatewayService) resolveDigitalHumanRawRate(ctx context.Context, k *APIKey, model, tier string) float64 {
	if k != nil && k.Group != nil {
		for _, id := range DigitalHumanModelAliases(model) {
			if s != nil && s.resolver != nil && matchGroupModelPricing(k.Group, id) != nil {
				if r := s.resolveOpenAIChannelPricing(ctx, id, k); r != nil && r.Source == PricingSourceGroup && r.Mode == BillingModeVideo {
					if rate := resolvedRequestUnitPrice(r, CostInput{SizeTier: tier, Resolver: s.resolver}); finitePositiveVideoCost(rate) {
						return rate
					}
				}
			}
			// A flat group rate must not shadow the other spelling's explicit tier.
			if v := lookupVideoModelPriceExact(k.Group.VideoModelPrices, id, tier); v != nil && finitePositiveVideoCost(*v) {
				return *v
			}
		}
		if v := k.Group.GetVideoPrice(tier); v != nil && finitePositiveVideoCost(*v) {
			return *v
		}
	}
	return DigitalHumanDefaultRateForTier(model, tier)
}

var digitalHumanPrivateCode = regexp.MustCompile(`(?i)vidu|heygen|infinitetalk|latentsync|runninghub|modal|colab|avatar[_ -]?6|\bs3\b`)

func digitalHumanFailureMessage(code string) string {
	switch strings.ToUpper(strings.TrimSpace(code)) {
	case "SERVICE_SHUTTING_DOWN":
		return "服务正在重启，未提交推理，费用已退回"
	case "VIDU_FAILED":
		return "数字人 Nova 生成失败，已自动退还冻结金额"
	case "HEYGEN_FAILED":
		return "数字人 Aria 生成失败，已自动退还冻结金额"
	case "AUDIT_REJECTED":
		return "素材或动作指令未通过上游安全审核，已自动释放冻结金额"
	case "DISABLED", "BUDGET_EXHAUSTED", "CREDIT_INSUFFICIENT":
		return "数字人算力当前不可用，本次未扣费，请稍后重试"
	case "COOLDOWN", "503", "BOOT_503", "429", "UNREACHABLE", "QUOTA_EXCEEDED":
		return "数字人推理节点当前繁忙，已自动释放冻结金额，请稍后重试"
	case "REALISTIC_HUMAN_VIDEO_NOT_ALLOWED":
		return "数字人 Aria 视频底片仅支持动画或虚拟角色（不支持真人视频）；真人视频底片请改用 Echo / Pulse / Aura，或改传单张正面人像图。本次未扣费，已自动释放冻结金额"
	case "BAD_REQUEST", "INVALID_INPUT", "INVALID_TIER", "INVALID_ENGINE":
		return "数字人输入参数或素材不符合要求，未扣费"
	case "CANCELED":
		return "数字人任务已取消，已释放冻结金额"
	default:
		return "数字人视频生成失败，已自动退还冻结金额"
	}
}
