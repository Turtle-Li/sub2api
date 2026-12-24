package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

const (
	CCVideoModel                                             = "seedance-2.5"
	CCVideoPortraitModel                                     = "seedance-2.5-portrait"
	CCVideoFlashModel                                        = "seedance-2.5-flash"
	CCVideo20Model                                           = "seedance-2.0"
	CCVideo20FastModel                                       = "seedance-2.0-fast"
	CCVideo20MiniModel                                       = "seedance-2.0-mini"
	CCVideoKling45Model                                      = "kling-4.5"
	CCVideoKling45RefModel                                   = "kling-4.5-ref"
	CCVideoOrigin                                            = "https://api.meaicc.com"
	OpenAIEndpointCapabilityCCVideo OpenAIEndpointCapability = "cc_video"
	// CCVideoUserMaxConcurrency caps simultaneous in-flight CC video jobs per
	// (user, group) wallet lane or per API key. CC accounts support high upstream
	// concurrency and do not share WorkBuddy/GoodPut fallback lanes, so users can
	// submit multiple Seedance / Kling 4.5 shots concurrently while keeping
	// per-job wallet holds isolated and bounded.
	CCVideoUserMaxConcurrency = 5
	CCVideoMinMarkupFloor     = 0.30 // cost markup, equivalent to 3/13 (~23.08%) gross margin
	CCVideoFallbackWarnMarkup = 0.50
	CCVideoMarginFloorVersion = "floor-markup-30pct-v1"
)

var ErrCCQuoteChanged = errors.New("视频报价或通道已变化，本次未扣费，请刷新后重新确认")
var ErrCCMarginFloorBlocked = errors.New("该视频档位或时长暂不可用，本次未扣费，请稍后重新查询报价或选择其他档位")

type DynamicCCModelSpec = ccModelSpec
type ccModelSpec struct {
	HybridTargetModel                   string               `json:"hybrid_target_model,omitempty"`
	ID                                  string               `json:"id"`
	Family                              string               `json:"family"`
	ProtocolAdapter                     string               `json:"protocol_adapter"`
	Origin                              string               `json:"origin"`
	Status                              string               `json:"status"`
	PricingMode                         string               `json:"pricing_mode"`
	Label                               string               `json:"label"`
	Tags                                []string             `json:"tags"`
	BestFor                             string               `json:"best_for"`
	DisplayPriority                     int                  `json:"display_priority"`
	MinSeconds                          int                  `json:"min_seconds"`
	MaxSeconds                          int                  `json:"max_seconds"`
	DefaultSeconds                      int                  `json:"default_seconds"`
	Resolutions                         []string             `json:"resolutions"`
	Ratios                              []string             `json:"ratios"`
	SupportsFrames                      bool                 `json:"supports_frames"`
	SupportsCombinedFramesAndReferences bool                 `json:"supports_combined_frames_and_references"`
	SupportsMedia                       bool                 `json:"supports_media"`
	MaxReferenceImages                  int                  `json:"max_reference_images"`
	MaxReferenceAudios                  int                  `json:"max_reference_audios"`
	MaxReferenceVideos                  int                  `json:"max_reference_videos"`
	MaxPromptChars                      int                  `json:"max_prompt_chars"`
	FrameRefExclusive                   bool                 `json:"frame_ref_exclusive"`
	SpecSHA256                          string               `json:"spec_sha256"`
	ReplacementModel                    string               `json:"replacement_model,omitempty"`
	DelistedAt                          *time.Time           `json:"delisted_at,omitempty"`
	PlazaNoticeUntil                    *time.Time           `json:"plaza_notice_until,omitempty"`
	ArchivedResolutions                 map[string]time.Time `json:"archived_resolutions,omitempty"`
}

var ccModelSpecs = map[string]ccModelSpec{
	CCVideoModel: {
		ID:                                  CCVideoModel,
		Label:                               "Seedance 2.5",
		MinSeconds:                          5,
		MaxSeconds:                          30,
		DefaultSeconds:                      5,
		Resolutions:                         []string{"480p", "720p", "1080p", "4k"},
		SupportsFrames:                      true,
		SupportsCombinedFramesAndReferences: false,
		MaxReferenceImages:                  CCMaxReferenceImages,
		MaxReferenceAudios:                  CCMaxReferenceAudios,
		MaxReferenceVideos:                  CCMaxReferenceVideos,
		MaxPromptChars:                      CCMaxPromptChars,
	},
	CCVideoPortraitModel: {
		ID:                                  CCVideoPortraitModel,
		Label:                               "Seedance 2.5（真人人脸免审）",
		MinSeconds:                          5,
		MaxSeconds:                          30,
		DefaultSeconds:                      5,
		Resolutions:                         []string{"480p", "720p"},
		SupportsFrames:                      true,
		SupportsCombinedFramesAndReferences: false,
		MaxReferenceImages:                  CCMaxReferenceImages,
		MaxReferenceAudios:                  CCMaxReferenceAudios,
		MaxReferenceVideos:                  CCMaxReferenceVideos,
		MaxPromptChars:                      CCMaxPromptChars,
	},
	CCVideoFlashModel: {
		ID:                                  CCVideoFlashModel,
		Label:                               "Seedance 2.5 Flash",
		MinSeconds:                          5,
		MaxSeconds:                          30,
		DefaultSeconds:                      5,
		Resolutions:                         []string{"480p", "720p"},
		SupportsFrames:                      true,
		SupportsCombinedFramesAndReferences: false,
		MaxReferenceImages:                  10,
		MaxReferenceAudios:                  5,
		MaxReferenceVideos:                  5,
		MaxPromptChars:                      CCMaxPromptChars,
	},
	CCVideo20Model: {
		ID:                                  CCVideo20Model,
		Label:                               "Seedance 2.0",
		MinSeconds:                          4,
		MaxSeconds:                          15,
		DefaultSeconds:                      5,
		Resolutions:                         []string{"720p"},
		SupportsFrames:                      true,
		SupportsCombinedFramesAndReferences: false,
		MaxReferenceImages:                  9,
		MaxReferenceAudios:                  3,
		MaxReferenceVideos:                  3,
		MaxPromptChars:                      CCMaxPromptChars,
	},
	CCVideo20FastModel: {
		ID:                                  CCVideo20FastModel,
		Label:                               "Seedance 2.0 Fast",
		MinSeconds:                          4,
		MaxSeconds:                          15,
		DefaultSeconds:                      5,
		Resolutions:                         []string{"720p"},
		SupportsFrames:                      true,
		SupportsCombinedFramesAndReferences: false,
		MaxReferenceImages:                  9,
		MaxReferenceAudios:                  3,
		MaxReferenceVideos:                  3,
		MaxPromptChars:                      CCMaxPromptChars,
	},
	CCVideo20MiniModel: {
		ID:                                  CCVideo20MiniModel,
		Label:                               "Seedance 2.0 Mini",
		MinSeconds:                          4,
		MaxSeconds:                          15,
		DefaultSeconds:                      5,
		Resolutions:                         []string{"480p", "720p"},
		SupportsFrames:                      true,
		SupportsCombinedFramesAndReferences: false,
		MaxReferenceImages:                  9,
		MaxReferenceAudios:                  3,
		MaxReferenceVideos:                  0,
		MaxPromptChars:                      CCMaxPromptChars,
	},
	CCVideoKling45Model: {
		ID:                                  CCVideoKling45Model,
		Label:                               "可灵 4.5",
		MinSeconds:                          4,
		MaxSeconds:                          45,
		DefaultSeconds:                      5,
		Resolutions:                         []string{"480p", "1080p"},
		SupportsFrames:                      true,
		SupportsCombinedFramesAndReferences: false,
		MaxReferenceImages:                  0,
		MaxReferenceAudios:                  0,
		MaxReferenceVideos:                  0,
		MaxPromptChars:                      CCMaxPromptChars,
	},
	CCVideoKling45RefModel: {
		ID:                                  CCVideoKling45RefModel,
		Label:                               "可灵 4.5 多图参考",
		MinSeconds:                          4,
		MaxSeconds:                          45,
		DefaultSeconds:                      5,
		Resolutions:                         []string{"480p", "1080p"},
		SupportsFrames:                      false,
		SupportsCombinedFramesAndReferences: false,
		MaxReferenceImages:                  6,
		MaxReferenceAudios:                  0,
		MaxReferenceVideos:                  0,
		MaxPromptChars:                      CCMaxPromptChars,
	},
}

func ccModelSpecFor(model string) (ccModelSpec, bool) {
	spec, ok := currentRegistry().models[model]
	return spec, ok && spec.orderable()
}

func IsCCVideoModel(model string) bool {
	spec, ok := ccModelSpecFor(model)
	return ok && spec.HybridTargetModel == ""
}

func ccDefaultSize(model string) string {
	if spec, ok := ccModelSpecFor(model); ok {
		return spec.defaultSize()
	}
	return goodPutWanDefaultSize
}

func (spec ccModelSpec) defaultSize() string {
	if len(spec.Resolutions) == 0 || len(spec.Ratios) == 0 {
		return ""
	}
	tier := spec.Resolutions[0]
	if slices.Contains(spec.Resolutions, "720p") {
		tier = "720p"
	}
	return ccSizes[tier][slices.Index(ccRatios, spec.Ratios[0])]
}

// CCVideoUsesBasePlusStep reports whether a logical CC model's upstream channels
// are purely per-request (Seedance 2.0 family and Kling 4.5 multi-image reference)
// and therefore exposed in admin pricing as a minimum-duration base price plus
// per-extra-second step price.
func CCVideoUsesBasePlusStep(model string) bool {
	return currentRegistry().models[model].PricingMode == "base_plus_second"
}

// CCVideoAdminPriceTiers returns the site-price editor tier keys for a CC model.
// Models with upstream per-second channels use one per-second tier per resolution
// ("480p", "720p", "1080p"); purely per-request models use paired "<res>:base"
// (covering min_seconds) and "<res>:step" (each additional second) tiers.
func CCVideoAdminPriceTiers(model string) []string {
	spec, ok := ccModelSpecFor(model)
	if !ok {
		return nil
	}
	return spec.priceTiers()
}
func (spec ccModelSpec) priceTiers() []string {
	if spec.PricingMode != "base_plus_second" {
		return slices.Clone(spec.Resolutions)
	}
	tiers := make([]string, 0, len(spec.Resolutions)*2)
	for _, res := range spec.Resolutions {
		tiers = append(tiers, res+":base", res+":step")
	}
	return tiers
}

func IsCCVideoGroup(g *Group) bool {
	return isVideoStudioModelOnly(g) && onlyVideoFamily(g.ModelAllowlist.Models, VideoLaneCC)
}

func configuredCCGroup(cfg *config.Config, g *Group) bool {
	return cfg != nil && g != nil && g.ID > 0 && (isConfiguredUnifiedVideoGroup(cfg, g) || (g.ID == cfg.Gateway.CCVideoGroupID && IsCCVideoGroup(g)))
}

func (a *Account) ccOrigin() bool {
	base := strings.TrimSuffix(strings.TrimSpace(a.GetCredential("base_url")), "/")
	return strings.EqualFold(base, CCVideoOrigin) || strings.EqualFold(base, CCVideoOrigin+"/v1")
}

func (a *Account) supportsCCVideo() bool {
	if a == nil || a.IsShadow() || a.Platform != PlatformOpenAI || a.Type != AccountTypeAPIKey || !a.ccOrigin() {
		return false
	}
	if flag, exists := a.Extra["openai_cc_video_supported"]; exists {
		return flag == true
	}
	caps, _ := a.openAIEndpointCapabilitySet()
	return caps["cc_video"]
}

type ccSKUPolicy struct {
	Mode     string   `json:"mode"`
	Families []string `json:"allowed_families"`
	Adapters []string `json:"allowed_adapters"`
	Denied   []string `json:"denied_skus"`
	Revision int64    `json:"policy_revision"`
}

// Only a compiled registry (including a dry-run candidate) can grant membership.
// A configured mapping is an exact SKU allowlist, never a model rewrite.
func (r *registrySnapshot) allowsSKU(a *Account, model, sku string) bool {
	if !a.supportsCCVideo() {
		return false
	}
	model = r.backingID(model)
	m := r.models[model]
	if !m.orderable() || !slices.ContainsFunc(r.skus[model], func(s ccSKU) bool { return s.ID == sku && (s.Status == "active" || s.Status == "canary") }) {
		return false
	}
	if value := a.Credentials["cc_sku_policy"]; value != nil {
		raw, err := json.Marshal(value)
		var policy ccSKUPolicy
		if err != nil || decodeDispatch(raw, &policy) != nil || policy.Revision < 0 || slices.Contains(policy.Denied, sku) || len(policy.Families) > 0 && !slices.Contains(policy.Families, m.Family) || len(policy.Adapters) > 0 && !slices.Contains(policy.Adapters, m.ProtocolAdapter) {
			return false
		}
		switch policy.Mode {
		case "registry_managed":
			return true
		case "", "exact":
		default:
			return false
		}
	}
	raw := a.Credentials["model_mapping"]
	if raw == nil {
		return true
	}
	switch m := raw.(type) {
	case map[string]any:
		return len(m) == 0 || m[sku] == sku
	case map[string]string:
		return len(m) == 0 || m[sku] == sku
	}
	return false
}

// ccSKU describes an upstream CC routing target and its internal procurement cost.
// UpstreamCost is strictly used for internal least-cost routing (per-second vs
// per-request) and never caps or replaces the user-facing per-second tariff.
type DynamicCCSKU = ccSKU
type ccSKU struct {
	ID                 string     `json:"id"`
	LogicalModel       string     `json:"logical_model"`
	Resolution         string     `json:"resolution"`
	Material           string     `json:"material"`
	UpstreamUnit       string     `json:"upstream_unit"`
	UpstreamCost       float64    `json:"upstream_cost"`
	MinSeconds         int        `json:"min_seconds"`
	MaxSeconds         int        `json:"max_seconds"`
	BillingGranularity string     `json:"billing_granularity"`
	Ratios             []string   `json:"ratios"`
	BaselineCostMin    float64    `json:"baseline_cost_min"`
	BaselineCostMax    float64    `json:"baseline_cost_max"`
	Status             string     `json:"status"`
	ArchivedAt         *time.Time `json:"archived_at,omitempty"`
}

var ccCoreRatios = []string{"16:9", "9:16", "1:1"}

var ccSKUs = map[string][]ccSKU{
	CCVideoModel: {
		{Resolution: "480p", Material: "all", UpstreamUnit: "second", UpstreamCost: 0.18, ID: "cc-sd2.5-480"},
		{Resolution: "480p", Material: "nv", UpstreamUnit: "request", UpstreamCost: 4.40, ID: "cc-sd2.5-t-480"},
		{Resolution: "720p", Material: "all", UpstreamUnit: "second", UpstreamCost: 0.22, ID: "cc-sd2.5-720"},
		{Resolution: "720p", Material: "all", UpstreamUnit: "request", UpstreamCost: 4.20, ID: "cc-sd2.5-t-720"},
		{Resolution: "1080p", Material: "all", UpstreamUnit: "second", UpstreamCost: 0.28, ID: "cc-sd2.5-1080"},
		{Resolution: "1080p", Material: "all", UpstreamUnit: "request", UpstreamCost: 7.40, ID: "cc-sd2.5-t-1080"},
		{Resolution: "4k", Material: "all", UpstreamUnit: "second", UpstreamCost: 0.35, ID: "cc-sd2.5-4k"},
		{Resolution: "4k", Material: "all", UpstreamUnit: "request", UpstreamCost: 9.90, ID: "cc-sd2.5-t-4k"},
	},
	CCVideoPortraitModel: {
		{Resolution: "480p", Material: "nv", UpstreamUnit: "second", UpstreamCost: 0.25, ID: "sd-2.5-d2"},
		{Resolution: "480p", Material: "nv", UpstreamUnit: "request", UpstreamCost: 4.40, ID: "cc-sd2.5-t-480"},
		{Resolution: "720p", Material: "nv", UpstreamUnit: "second", UpstreamCost: 0.31, ID: "sd-2.5-d3"},
		{Resolution: "720p", Material: "all", UpstreamUnit: "request", UpstreamCost: 4.20, ID: "cc-sd2.5-t-720"},
		{Resolution: "720p", Material: "nv", UpstreamUnit: "request", UpstreamCost: 5.90, ID: "sd-2.5-c2"},
	},
	CCVideoFlashModel: {
		{Resolution: "480p", Material: "all", UpstreamUnit: "second", UpstreamCost: 0.14, ID: "cc-sd2.5-flash-480"},
		{Resolution: "480p", Material: "nv", UpstreamUnit: "request", UpstreamCost: 4.00, ID: "cc-sd2.5-flash-t-480"},
		{Resolution: "480p", Material: "nv", UpstreamUnit: "request", UpstreamCost: 4.20, ID: "sd-2.5-f2-480"},
		{Resolution: "720p", Material: "nv", UpstreamUnit: "second", UpstreamCost: 0.20, ID: "cc-sd2.5-flash-720"},
		{Resolution: "720p", Material: "nv", UpstreamUnit: "request", UpstreamCost: 4.40, ID: "cc-sd2.5-flash-t-720"},
		{Resolution: "720p", Material: "nv", UpstreamUnit: "request", UpstreamCost: 5.40, ID: "sd-2.5-f2-720"},
	},
	CCVideo20Model: {
		{Resolution: "720p", Material: "nv", UpstreamUnit: "request", UpstreamCost: 2.80, ID: "cc-sd2-720"},
		{Resolution: "720p", Material: "all", UpstreamUnit: "request", UpstreamCost: 3.50, ID: "sd-2-c8"},
	},
	CCVideo20FastModel: {
		{Resolution: "720p", Material: "nv", UpstreamUnit: "request", UpstreamCost: 1.60, ID: "cc-sd2-fast-720"},
		{Resolution: "720p", Material: "all", UpstreamUnit: "request", UpstreamCost: 1.80, Ratios: ccCoreRatios, ID: "sd-2-c4"},
		{Resolution: "720p", Material: "nv", UpstreamUnit: "request", UpstreamCost: 2.50, ID: "sd-2-c5"},
		{Resolution: "720p", Material: "all", UpstreamUnit: "request", UpstreamCost: 2.80, ID: "sd-2-c7"},
	},
	CCVideo20MiniModel: {
		{Resolution: "480p", Material: "nv", UpstreamUnit: "request", UpstreamCost: 0.80, ID: "cc-sd2-mini-480"},
		{Resolution: "720p", Material: "nv", UpstreamUnit: "request", UpstreamCost: 1.20, ID: "cc-sd2-mini-720"},
	},
	CCVideoKling45Model: {
		{Resolution: "480p", Material: "nv", UpstreamUnit: "second", UpstreamCost: 0.16, ID: "cc-kling-4.5-480"},
		{Resolution: "480p", Material: "nv", UpstreamUnit: "request", UpstreamCost: 2.90, ID: "cc-kling-4.5-t-480"},
		{Resolution: "1080p", Material: "nv", UpstreamUnit: "second", UpstreamCost: 0.45, ID: "cc-kling-4.5-1080"},
		{Resolution: "1080p", Material: "nv", UpstreamUnit: "request", UpstreamCost: 4.60, ID: "cc-kling-4.5-t-1080"},
	},
	CCVideoKling45RefModel: {
		{Resolution: "480p", Material: "nv", UpstreamUnit: "request", UpstreamCost: 2.90, ID: "cc-kling-4.5-t-480"},
		{Resolution: "1080p", Material: "nv", UpstreamUnit: "request", UpstreamCost: 4.60, ID: "cc-kling-4.5-t-1080"},
	},
}
var ccRatios = []string{"16:9", "9:16", "1:1", "4:3", "3:4", "21:9"}
var ccSizes = map[string][]string{
	"480p":  append(goodPutWan480Sizes[:], "1120x480"),
	"720p":  append(goodPutWan720Sizes[:], "1680x720"),
	"1080p": append(goodPutWan1080Sizes[:], "2520x1080"),
	"4k":    {"3840x2160", "2160x3840", "2160x2160", "2880x2160", "2160x2880", "5040x2160"},
}

func ccCanvas(model, size string) (string, string) {
	spec, ok := ccModelSpecFor(model)
	if !ok {
		return "", ""
	}
	return spec.canvas(size)
}
func (spec ccModelSpec) canvas(size string) (string, string) {
	if size == "" {
		size = spec.defaultSize()
	}
	for _, tier := range spec.Resolutions {
		if i := slices.Index(ccSizes[tier], size); i >= 0 && slices.Contains(spec.Ratios, ccRatios[i]) {
			return tier, ccRatios[i]
		}
	}
	return "", ""
}

type CCVideoPlan struct {
	RegistryRevision, SpecSHA256, ProtocolAdapter, SpecSnapshot string
	LogicalModel, UpstreamModel, Resolution, Ratio              string
	Seconds                                                     int
	HasReferenceVideo                                           bool
	BillingUnit                                                 string
	BillingQuantity                                             int
	UnitPrice, FinalAmount                                      float64
	Currency, PriceRevision, RouteRevision                      string
	AccountID                                                   int64
}

func ValidCCReservation(j DurableVideoJob, g *Group, factor float64, accounts []VideoStudioCatalogueAccount) bool {
	p := j.CCPlan
	if !isVideoStudioModelOnly(g) || !slices.Contains(g.ModelAllowlist.Models, j.Model) || (!IsCCVideoModel(j.Model) && !IsHybridCCBackedModel(j.Model)) || j.GroupID != g.ID || j.Multiplier != factor || j.RelayOrigin != CCVideoOrigin {
		return false
	}
	idx := slices.Index(ccRatios, p.Ratio)
	if idx < 0 || len(ccSizes[j.Resolution]) <= idx {
		return false
	}
	return validCCReservationFor(currentRegistry(), j, g, factor, accounts, idx)
}
func validCCReservationFor(r *registrySnapshot, j DurableVideoJob, g *Group, factor float64, accounts []VideoStudioCatalogueAccount, idx int) bool {
	p := j.CCPlan
	t := r.priceTable(g, j.Model, factor, accounts, r.available(j.Model, true))
	d, quote := t.quote(&APIKey{UserID: j.UserID, Group: g}, ccSizes[j.Resolution][idx], j.Seconds, p.HasReferenceVideo)
	plan, ok := d.Plan, d.OK
	plan.SpecSnapshot = p.SpecSnapshot
	_, reference := ccAmount(plan.UnitPrice, plan.BillingQuantity, 1)
	return ok && quote == j.CCQuoteID && reference == j.ReferenceAmount && plan == p && plan.AccountID == j.AccountID && plan.FinalAmount == j.HoldAmount && plan.Currency == j.Currency
}

type ccOffer struct {
	SKU      ccSKU
	Accounts []int64
}

type ccTariff struct {
	registry                            *registrySnapshot
	spec                                ccModelSpec
	model, priceRevision, routeRevision string
	factor                              float64
	userPrices                          map[string]float64
	offers                              []ccOffer
}

func ccHash(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func ccPriceTable(g *Group, model string, factor float64, accounts []VideoStudioCatalogueAccount) ccTariff {
	r := currentRegistry()
	return r.priceTable(g, model, factor, accounts, r.available(model, true))
}

func ccPriceTableForSKUs(g *Group, model string, factor float64, accounts []VideoStudioCatalogueAccount, skus []ccSKU) ccTariff {
	return currentRegistry().priceTable(g, model, factor, accounts, skus)
}
func (r *registrySnapshot) priceTable(g *Group, model string, factor float64, accounts []VideoStudioCatalogueAccount, skus []ccSKU) ccTariff {
	model = r.backingID(model)
	spec, known := r.models[model]
	known = known && spec.orderable()
	t := ccTariff{model: model, factor: factor, registry: r, spec: spec}
	if !known || !finitePositiveVideoCost(factor) || g == nil {
		return t
	}
	prices := map[string]float64{}
	if target := spec.HybridTargetModel; target != "" {
		if !slices.Contains(g.ModelAllowlist.Models, target) || (spec.Status == "canary" && !g.DispatchCanary) {
			return t
		}
		for _, res := range spec.Resolutions {
			if v := LookupVideoModelPrice(g.VideoModelPrices, target, res); v != nil && finitePositiveVideoCost(*v) {
				prices[res] = *v
			}
		}
	} else {
		card := matchGroupModelPricing(g, model)
		if card == nil || card.BillingMode != BillingModeVideo || card.Currency != PricingCurrencyCNY || !slices.Equal(card.Models, []string{model}) {
			return t
		}
		for _, v := range card.Intervals {
			if spec.archivedPrice(v.TierLabel) {
				continue
			}
			if _, dupe := prices[v.TierLabel]; dupe {
				return t
			}
			if v.PerRequestPrice != nil && finitePositiveVideoCost(*v.PerRequestPrice) {
				prices[v.TierLabel] = *v.PerRequestPrice
			}
		}
		// Single-resolution models (e.g. seedance-2.0 / seedance-2.0-fast) may store
		// their per-second tariff in card.PerRequestPrice when no intervals are present.
		if len(prices) == 0 && len(spec.Resolutions) == 1 && card.PerRequestPrice != nil && finitePositiveVideoCost(*card.PerRequestPrice) {
			prices[spec.Resolutions[0]] = *card.PerRequestPrice
		}
	}
	t.userPrices = prices
	t.priceRevision = ccPriceRevision(model, prices, factor, r.id)
	for _, sku := range skus {
		if spec.HybridTargetModel != "" && sku.Status == "canary" && !g.DispatchCanary {
			continue
		}
		if sku.Status == "archived" || !slices.Contains(spec.Resolutions, sku.Resolution) {
			continue
		}
		o := ccOffer{SKU: sku}
		for i := range accounts {
			a := &accounts[i]
			if a.ID > 0 && a.HasAPIKey && a.IsSchedulable() && r.allowsSKU(&a.Account, model, sku.ID) {
				o.Accounts = append(o.Accounts, a.ID)
			}
		}
		slices.Sort(o.Accounts)
		t.offers = append(t.offers, o)
	}
	var ids []string
	for _, o := range t.offers {
		if len(o.Accounts) > 0 {
			ids = append(ids, o.SKU.ID)
		}
	}
	slices.Sort(ids)
	t.routeRevision = ccHash([]any{"cc-route-v3", spec.Origin, g.ID, ids})
	return t
}

func ccDecimal(n float64) *big.Rat {
	r, _ := new(big.Rat).SetString(strconv.FormatFloat(n, 'f', -1, 64))
	return r
}

// userSecondPrice resolves the user-facing CNY per-second rate for a resolution.
// Simple resolution tiers ("480p", "720p", "1080p") take precedence; legacy
// per-second tiers ("*:nv:second", "*:av:second", "*:all:second") remain readable
// for zero-downtime migration while never capping at legacy "*:request" values.
func (t ccTariff) userSecondPrice(res string, hasVideo bool) float64 {
	if p := t.userPrices[res]; finitePositiveVideoCost(p) {
		return p
	}
	var legacyKeys []string
	if hasVideo {
		legacyKeys = []string{res + ":av:second", res + ":all:second", res + ":nv:second"}
	} else {
		legacyKeys = []string{res + ":nv:second", res + ":all:second"}
	}
	for _, key := range legacyKeys {
		if p := t.userPrices[key]; finitePositiveVideoCost(p) {
			return p
		}
	}
	return 0
}

// Compute once at the ledger's 8-decimal precision, without a USD conversion.
func ccAmount(price float64, quantity int, factor float64) (int64, float64) {
	if !finitePositiveVideoCost(price) || !finitePositiveVideoCost(factor) || quantity <= 0 {
		return 0, 0
	}
	v := big.NewRat(int64(quantity)*100000000, 1)
	for _, n := range []float64{price, factor} {
		v.Mul(v, ccDecimal(n))
	}
	return ccRoundLedgerUnits(v)
}

func ccRoundLedgerUnits(v *big.Rat) (int64, float64) {
	v.Add(v, big.NewRat(1, 2))
	u := new(big.Int).Quo(v.Num(), v.Denom())
	if !u.IsInt64() {
		return 0, 0
	}
	return u.Int64(), float64(u.Int64()) / 1e8
}

// ccBasePlusStepReference computes base + extraSeconds*step at exact 8-decimal
// ledger precision so base+step quotes stay strictly monotonic without float drift.
func ccBasePlusStepReference(basePrice, stepPrice float64, extraSeconds int) (int64, float64) {
	if !finitePositiveVideoCost(basePrice) || !finitePositiveVideoCost(stepPrice) || extraSeconds < 0 {
		return 0, 0
	}
	total := new(big.Rat).Set(ccDecimal(basePrice))
	if extraSeconds > 0 {
		extra := new(big.Rat).Mul(ccDecimal(stepPrice), big.NewRat(int64(extraSeconds), 1))
		total.Add(total, extra)
	}
	total.Mul(total, big.NewRat(100000000, 1))
	return ccRoundLedgerUnits(total)
}

// validCCTierTariffKeys validates the configured price keys for a single active
// resolution tier. Each resolution supports three mutually well-defined shapes:
//  1. Pure per-second: only "<res>" (> 0)
//  2. Pure base+step: only "<res>:base" (> 0) and "<res>:step" (>= 0.01)
//  3. Hybrid per-second + ramp: "<res>" (> 0), "<res>:base" (> 0), and
//     "<res>:step" (>= 0.01 and < "<res>"), charged as min(per_sec*t, base+(t-min)*step).
func validCCTierTariffKeys(prices map[string]float64, res string) (hasSec, hasBaseStep, valid bool) {
	sec, secPresent := prices[res]
	base, basePresent := prices[res+":base"]
	step, stepPresent := prices[res+":step"]
	if basePresent != stepPresent {
		return false, false, false
	}
	if secPresent && !finitePositiveVideoCost(sec) {
		return false, false, false
	}
	if basePresent && (!finitePositiveVideoCost(base) || !finitePositiveVideoCost(step) || step < 0.01) {
		return false, false, false
	}
	if secPresent && basePresent && step >= sec {
		return false, false, false
	}
	if !secPresent && !basePresent {
		return false, false, false
	}
	return secPresent, basePresent, true
}

func (t ccTariff) resolveUserCharge(res string, seconds, minSeconds int, hasVideo bool) (billingUnit string, billingQty int, unitPrice, finalAmount float64, finalUnits int64, ok bool) {
	basePrice, basePresent := t.userPrices[res+":base"]
	stepPrice, stepPresent := t.userPrices[res+":step"]
	if basePresent != stepPresent {
		// Fail closed if only one half of a base+step pair is present.
		return "", 0, 0, 0, 0, false
	}
	var (
		haveBase  bool
		refAmount float64
		baseAmt   float64
		baseUnits int64
	)
	if basePresent && finitePositiveVideoCost(basePrice) && finitePositiveVideoCost(stepPrice) {
		extra := seconds - minSeconds
		if extra < 0 {
			return "", 0, 0, 0, 0, false
		}
		var refUnits int64
		refUnits, refAmount = ccBasePlusStepReference(basePrice, stepPrice, extra)
		if refUnits == 0 || !finitePositiveVideoCost(t.factor) {
			return "", 0, 0, 0, 0, false
		}
		baseUnits, baseAmt = ccRoundLedgerUnits(new(big.Rat).Mul(big.NewRat(refUnits, 1), ccDecimal(t.factor)))
		if baseUnits == 0 {
			return "", 0, 0, 0, 0, false
		}
		haveBase = true
	} else if basePresent {
		return "", 0, 0, 0, 0, false
	}

	perSec := t.userSecondPrice(res, hasVideo)
	var (
		haveSec  bool
		secAmt   float64
		secUnits int64
	)
	if finitePositiveVideoCost(perSec) {
		secUnits, secAmt = ccAmount(perSec, seconds, t.factor)
		if secUnits > 0 {
			haveSec = true
		}
	}

	// Hybrid tier: charge min(per_second_line, base_plus_ramp_line), strictly
	// monotonic and uncapped so longer videos remain profitable without extreme spikes.
	// Applied uniformly across all models regardless of model-level PricingMode so
	// runtime billing, Model Plaza, public catalog, and dispatch center stay 100% consistent.
	if haveSec && haveBase {
		if stepPrice >= perSec {
			return "", 0, 0, 0, 0, false
		}
		if secUnits <= baseUnits {
			return "second", seconds, perSec, secAmt, secUnits, true
		}
		return "request", 1, refAmount, baseAmt, baseUnits, true
	}
	if haveBase {
		return "request", 1, refAmount, baseAmt, baseUnits, true
	}
	if haveSec {
		return "second", seconds, perSec, secAmt, secUnits, true
	}
	return "", 0, 0, 0, 0, false
}

func ResolveCCVideoPlan(g *Group, model, size string, seconds int, hasVideo bool, factor float64, accounts []VideoStudioCatalogueAccount) (CCVideoPlan, bool) {
	return ccPriceTable(g, model, factor, accounts).resolve(size, seconds, hasVideo)
}

// ResolveCCVideoQuote binds a user-facing per-second price and its hidden least-cost
// upstream routing snapshot to the same catalogue revision.
func ResolveCCVideoQuote(k *APIKey, model, size string, seconds int, hasVideo bool, factor float64, accounts []VideoStudioCatalogueAccount) (CCVideoPlan, string, bool) {
	if k == nil || k.Group == nil {
		return CCVideoPlan{}, "", false
	}
	d, quote := ccPriceTable(k.Group, model, factor, accounts).quote(k, size, seconds, hasVideo)
	return d.Plan, quote, d.OK
}

func (t ccTariff) quote(k *APIKey, size string, seconds int, hasVideo bool) (ccRouteDecision, string) {
	d := t.resolveWithDecision(size, seconds, hasVideo)
	if !d.OK {
		return d, ""
	}
	for _, o := range t.offers {
		if o.SKU.ID == d.Plan.UpstreamModel {
			raw, _ := json.Marshal(struct {
				Spec      ccModelSpec `json:"model_spec"`
				SKU       ccSKU       `json:"sku"`
				Seconds   int         `json:"seconds"`
				UnitPrice float64     `json:"unit_price"`
			}{t.spec, o.SKU, seconds, d.Plan.UnitPrice})
			d.Plan.SpecSnapshot = string(raw)
			break
		}
	}
	return d, t.catalogue(k).ForReferenceVideo(hasVideo).QuoteID
}

func (t ccTariff) resolve(size string, seconds int, hasVideo bool) (CCVideoPlan, bool) {
	d := t.selectOffer(size, seconds, hasVideo)
	return d.Plan, d.OK
}

type ccRouteDecision struct {
	Plan                 CCVideoPlan
	OK                   bool
	BlockedByMarginFloor bool
	FallbackLowMargin    bool
	WorstBlockedSKU      ccSKU // cheapest eligible candidate rejected by the floor
	BlockedUpCostUnits   int64
	FinalUnits           int64
	SelectedUpCostUnits  int64
	PrimaryUpCostUnits   int64
	PrimarySKUID         string
}

func meetsCCMarginFloor(upCostUnits, finalUnits int64, minMarkup float64) bool {
	if upCostUnits <= 0 || finalUnits <= 0 || minMarkup < 0 {
		return false
	}
	// Compare the surplus to the cost without rounding a fractional ledger unit.
	switch minMarkup {
	case 0.20:
		return finalUnits >= upCostUnits && finalUnits-upCostUnits >= (upCostUnits-1)/5+1
	case 0.30:
		return finalUnits >= upCostUnits && finalUnits-upCostUnits >= upCostUnits/10*3+(upCostUnits%10*3+9)/10
	case 0.40:
		return finalUnits >= upCostUnits && finalUnits-upCostUnits >= upCostUnits/5*2+(upCostUnits%5*2+4)/5
	case 0.50:
		return finalUnits >= upCostUnits && finalUnits-upCostUnits >= (upCostUnits+1)/2
	}
	m := ccDecimal(minMarkup)
	return m != nil && big.NewRat(finalUnits-upCostUnits, upCostUnits).Cmp(m) >= 0
}

func ccMarkupAndGrossMargin(cost, final int64) (markup, grossMargin float64) {
	if cost <= 0 || final <= 0 {
		return 0, 0
	}
	return float64(final-cost) / float64(cost), float64(final-cost) / float64(final)
}

func (sku ccSKU) matchesMaterial(res string, video bool) bool {
	return sku.Resolution == res && (sku.Material != "nv" || !video) && (sku.Material != "av" || video)
}

func (sku ccSKU) matchesCanvas(res, ratio string, video bool) bool {
	return sku.matchesMaterial(res, video) && (len(sku.Ratios) == 0 || slices.Contains(sku.Ratios, ratio))
}

func (sku ccSKU) costUnits(seconds int) int64 {
	if seconds < sku.MinSeconds || sku.MaxSeconds > 0 && seconds > sku.MaxSeconds {
		return 0
	}
	if sku.UpstreamUnit == "request" {
		seconds = 1
	}
	u, _ := ccAmount(sku.UpstreamCost, seconds, 1)
	return u
}

func (t ccTariff) resolveWithDecision(size string, seconds int, hasVideo bool) (d ccRouteDecision) {
	d = t.selectOffer(size, seconds, hasVideo)
	if !d.OK && !d.BlockedByMarginFloor {
		return d
	}
	// Compare against the live catalog baseline (ignoring cooldown and account
	// filters) so routine upstream price drift on the primary SKU itself does not
	// false-alarm as a fallback route.
	res, ratio := t.spec.canvas(size)
	baselineSKUs := ccCatalogSKUs(t.model)
	if len(baselineSKUs) == 0 {
		baselineSKUs = t.registry.skus[t.model]
	}
	var primarySKU ccSKU
	for _, sku := range baselineSKUs {
		if !sku.matchesCanvas(res, ratio, hasVideo) {
			continue
		}
		cost := sku.costUnits(seconds)
		if cost <= 0 {
			continue
		}
		if d.PrimaryUpCostUnits == 0 || cost < d.PrimaryUpCostUnits ||
			(cost == d.PrimaryUpCostUnits && ((sku.UpstreamUnit == "second" && primarySKU.UpstreamUnit != "second") || (sku.UpstreamUnit == primarySKU.UpstreamUnit && sku.ID < primarySKU.ID))) {
			primarySKU = sku
			d.PrimarySKUID, d.PrimaryUpCostUnits = sku.ID, cost
		}
	}
	fallbackRouted := d.PrimarySKUID != "" && d.Plan.UpstreamModel != d.PrimarySKUID && d.SelectedUpCostUnits > d.PrimaryUpCostUnits
	d.FallbackLowMargin = d.OK && (fallbackRouted || !meetsCCMarginFloor(d.SelectedUpCostUnits, d.FinalUnits, CCVideoFallbackWarnMarkup))
	return d
}

func (t ccTariff) selectOffer(size string, seconds int, hasVideo bool) (d ccRouteDecision) {
	spec, known := t.spec, t.spec.orderable()
	res, ratio := t.spec.canvas(size)
	if !known || !slices.Contains(spec.Ratios, ratio) || res == "" || seconds < spec.MinSeconds || seconds > spec.MaxSeconds {
		return d
	}
	if hasVideo && spec.MaxReferenceVideos == 0 {
		return d
	}
	billingUnit, billingQty, unitPrice, finalAmount, units, ok := t.resolveUserCharge(res, seconds, spec.MinSeconds, hasVideo)
	if !ok {
		return d
	}
	d.FinalUnits = units
	var lowestUpstream int64
	var bestOffer *ccOffer
	for i := range t.offers {
		o := &t.offers[i]
		if len(o.Accounts) == 0 || !o.SKU.matchesCanvas(res, ratio, hasVideo) {
			continue
		}
		upCost := o.SKU.costUnits(seconds)
		if upCost == 0 {
			continue
		}
		if !meetsCCMarginFloor(upCost, units, CCVideoMinMarkupFloor) {
			if d.BlockedUpCostUnits == 0 || upCost < d.BlockedUpCostUnits {
				d.WorstBlockedSKU, d.BlockedUpCostUnits = o.SKU, upCost
			}
			continue
		}
		if lowestUpstream > 0 && (upCost > lowestUpstream || (upCost == lowestUpstream && ((bestOffer.SKU.UpstreamUnit == "second" && o.SKU.UpstreamUnit != "second") || (bestOffer.SKU.UpstreamUnit == o.SKU.UpstreamUnit && bestOffer.SKU.ID <= o.SKU.ID)))) {
			continue
		}
		lowestUpstream = upCost
		bestOffer = o
	}
	if bestOffer == nil {
		d.BlockedByMarginFloor = d.BlockedUpCostUnits > 0
		return d
	}
	d.OK, d.SelectedUpCostUnits = true, lowestUpstream
	d.Plan = CCVideoPlan{
		RegistryRevision: t.registry.id, SpecSHA256: spec.SpecSHA256, ProtocolAdapter: spec.ProtocolAdapter, LogicalModel: t.model,
		UpstreamModel:     bestOffer.SKU.ID,
		Resolution:        res,
		Ratio:             ratio,
		Seconds:           seconds,
		HasReferenceVideo: hasVideo,
		BillingUnit:       billingUnit,
		BillingQuantity:   billingQty,
		UnitPrice:         unitPrice,
		FinalAmount:       finalAmount,
		Currency:          PricingCurrencyCNY,
		PriceRevision:     t.priceRevision,
		RouteRevision:     t.routeRevision,
		AccountID:         bestOffer.Accounts[0],
	}
	return d
}

func (t ccTariff) catalogue(k *APIKey) VideoStudioModel {
	m := t.registry.studioModel(t.model)
	spec := t.spec
	m.GroupID = k.Group.ID
	m.KeyID = k.ID
	m.Currency = PricingCurrencyCNY
	m.BillingStrategy = "per_second"
	m.SizeQuotes = map[string]map[int]float64{}
	m.ReferenceVideoSizeQuotes = map[string]map[int]float64{}
	var sizes []string
	var sawBasePlusStep, sawPerSecond bool
	for _, size := range m.Sizes {
		for _, video := range []bool{false, true} {
			if video && spec.MaxReferenceVideos == 0 {
				continue
			}
			table := m.SizeQuotes
			if video {
				table = m.ReferenceVideoSizeQuotes
			}
			for sec := m.MinSeconds; sec <= m.MaxSeconds; sec++ {
				if plan, ok := t.resolve(size, sec, video); ok {
					if table[size] == nil {
						table[size] = map[int]float64{}
					}
					table[size][sec] = plan.FinalAmount
					if plan.BillingUnit == "request" {
						sawBasePlusStep = true
					} else {
						sawPerSecond = true
					}
				}
			}
		}
		if len(m.SizeQuotes[size])+len(m.ReferenceVideoSizeQuotes[size]) > 0 {
			sizes = append(sizes, size)
		}
	}
	if sawBasePlusStep && !sawPerSecond {
		m.BillingStrategy = "base_plus_second"
	}
	m.Sizes = sizes
	m.Quotes = m.SizeQuotes[t.spec.defaultSize()]
	if m.Quotes == nil && len(sizes) > 0 {
		m.Quotes = m.SizeQuotes[sizes[0]]
	}
	if m.Quotes == nil {
		m.Quotes = map[int]float64{}
	}
	m.RegistryRevisionID = t.registry.id
	m.quoteBinding = &ccQuoteBinding{k.UserID, t.userPrices, t.factor, t.routeRevision, t.spec.SpecSHA256}
	digest := func(video bool, _ map[string]map[int]float64) string { return m.quoteDigest(video, t.registry.id) }
	if len(m.SizeQuotes) > 0 {
		m.QuoteID = digest(false, m.SizeQuotes)
	}
	if len(m.ReferenceVideoSizeQuotes) > 0 {
		m.ReferenceVideoQuoteID = digest(true, m.ReferenceVideoSizeQuotes)
	} else {
		m.ReferenceVideoSizeQuotes = nil
	}
	return m
}

func (m VideoStudioModel) ForReferenceVideo(video bool) VideoStudioModel {
	if video && m.ID == GoodPutWan27R2VModel && m.MaxSeconds > goodPutWan27R2VWithVideoMaxSeconds {
		m.MaxSeconds = goodPutWan27R2VWithVideoMaxSeconds
		trim := func(row map[int]float64) map[int]float64 {
			out := maps.Clone(row)
			maps.DeleteFunc(out, func(sec int, _ float64) bool { return sec > m.MaxSeconds })
			return out
		}
		m.Quotes = trim(m.Quotes)
		m.SizeQuotes = maps.Clone(m.SizeQuotes)
		for size, row := range m.SizeQuotes {
			m.SizeQuotes[size] = trim(row)
		}
	}
	if video && (m.Provider == "cc" || IsCCVideoModel(m.ID)) {
		m.SizeQuotes = m.ReferenceVideoSizeQuotes
		m.QuoteID = m.ReferenceVideoQuoteID
		m.Quotes = m.SizeQuotes[ccDefaultSize(m.ID)]
		if m.Quotes == nil {
			for _, size := range m.Sizes {
				if row := m.SizeQuotes[size]; len(row) > 0 {
					m.Quotes = row
					break
				}
			}
		}
	}
	return m
}

// Derived marketing text is projected, not edited in the archived source spec.
func (m ccModelSpec) visibleGuide() ([]string, string) {
	tags, best := slices.Clone(m.Tags), m.BestFor
	top := ""
	for _, res := range registryResolutions {
		if slices.Contains(m.Resolutions, res) {
			top = res
		}
	}
	if top != "4k" {
		best = strings.TrimSpace(strings.ReplaceAll(best, "支持 4K 超清输出；4K 生成存在一定失败几率，失败将自动全额退费不扣款", ""))
	}
	for i, t := range tags {
		res, ok := strings.CutPrefix(t, "最高")
		if ok && slices.Contains(registryResolutions, strings.ToLower(res)) && !slices.Contains(m.Resolutions, strings.ToLower(res)) {
			tags[i] = "最高" + strings.ToUpper(top)
		}
	}
	return tags, best
}
