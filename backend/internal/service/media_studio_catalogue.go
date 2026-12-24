package service

import (
	"math"
	"slices"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

func (p MediaStudioPolicy) ImageCatalogue(models []BatchImagePublicModel) []BatchImagePublicModel {
	visible := make([]BatchImagePublicModel, 0, len(models))
	for _, model := range models {
		policy := p.Model(MediaStudioImage, model.ID)
		if policy.Disabled {
			continue
		}
		model.OfficialPrices = nil
		for tier, ref := range policy.OfficialPrices {
			price, ok := model.Prices[tier]
			if ok && price.Min >= 0 && price.Max >= price.Min && !math.IsInf(price.Max, 0) &&
				ref.Currency == PricingCurrencyCNY && ref.valid(MediaStudioPerImage) {
				if model.OfficialPrices == nil {
					model.OfficialPrices = make(map[string]MediaStudioOfficialPrice)
				}
				model.OfficialPrices[tier] = ref
			}
		}
		visible = append(visible, model)
	}
	return visible
}

func (p MediaStudioPolicy) VideoCatalogue(models []VideoStudioModel) []VideoStudioModel {
	visible := make([]VideoStudioModel, 0, len(models))
	for _, model := range models {
		policy := p.Model(MediaStudioVideo, model.ID)
		if policy.IsPaused() {
			continue
		}
		model.OfficialPrices = nil
		for _, size := range model.Sizes {
			tier := videoStudioOfficialTier(model.ID, size)
			ref, exists := policy.OfficialPrices[tier]
			if !exists || ref.Currency != PricingCurrencyCNY || !ref.valid(mediaStudioPriceUnit(MediaStudioVideo, model.ID, tier)) {
				continue
			}
			if _, quoted := model.QuoteFor(size, model.DefaultSeconds); !quoted {
				continue
			}
			if model.OfficialPrices == nil {
				model.OfficialPrices = make(map[string]MediaStudioVideoOfficialPrice)
			}
			comparison := MediaStudioVideoOfficialPrice{MediaStudioOfficialPrice: ref}
			if model.ID == GoodPutH3Model {
				comparison.ComparisonMaterialModes = []string{"text", "first_frame", "first_last_frame"}
			}
			model.OfficialPrices[size] = comparison
		}
		visible = append(visible, model)
	}
	return visible
}

type MediaStudioVideoOfficialPrice struct {
	MediaStudioOfficialPrice
	ComparisonMaterialModes []string `json:"comparison_material_modes,omitempty"`
}

func videoStudioOfficialTier(model, size string) string {
	if IsCCVideoModel(model) {
		res, _ := ccCanvas(model, size)
		return res
	}
	if IsGoodPutWanVideoModel(model) {
		return goodPutWanVideoResolutionForModel(model, size)
	}
	if IsDigitalHumanVideoModel(model) {
		return DigitalHumanTierForSize(model, size)
	}
	switch model {
	case GoodPutH3Model:
		if size != "" && goodPutVideoCanvasAllowed(size, false) {
			return mediaStudioH3OfficialTier
		}
	case KlingVideoModel:
		if size != "" && klingVideoCanvasAllowed(size) {
			return VideoBillingResolution720P
		}
	case MuseVideoModel:
		return "default"
	}
	return ""
}

// The admin view reports local bindings, not upstream readiness. It does not
// inspect credentials, run account tests, or grant session access to a group.
type MediaStudioAdminVideo struct {
	Enabled bool                         `json:"enabled"`
	Models  []MediaStudioAdminVideoModel `json:"models"`
}

type MediaStudioAdminVideoModel struct {
	RegistryStatus     string                      `json:"registry_status,omitempty"`
	ReplacementModel   string                      `json:"replacement_model,omitempty"`
	DelistedAt         string                      `json:"delisted_at,omitempty"`
	PlazaNoticeUntil   string                      `json:"plaza_notice_until,omitempty"`
	ID                 string                      `json:"id"`
	Label              string                      `json:"label"`
	GroupID            int64                       `json:"group_id"`
	DispatchEnabled    bool                        `json:"dispatch_enabled"`
	PriceStorage       string                      `json:"price_storage"`
	PriceTiers         []string                    `json:"price_tiers"`
	OfficialPriceTiers []string                    `json:"official_price_tiers"`
	UpstreamRouting    *MediaStudioCCRoutingStatus `json:"upstream_routing,omitempty"`
}

func MediaStudioVideoAdminConfig(cfg *config.Config) MediaStudioAdminVideo {
	var gateway config.GatewayConfig
	if cfg != nil {
		gateway = cfg.Gateway
	}
	result := MediaStudioAdminVideo{Enabled: gateway.VideoStudioEnabled}
	registry := currentRegistry()
	ids := append([]string(nil), registry.catalogue...)
	for _, spec := range registry.payload.Models {
		if spec.Status == "delisted" && spec.HybridTargetModel == "" {
			ids = append(ids, spec.ID)
		}
	}
	for _, id := range ids {
		model := MediaStudioAdminVideoModel{
			ID: id, Label: registry.studioModel(id).Label,
			PriceStorage: "model_pricing", PriceTiers: []string{VideoBillingResolution720P},
			OfficialPriceTiers: mediaStudioVideoOfficialTiers(id),
		}
		unified := gateway.VideoStudioUnifiedGroupID
		if spec, ok := registry.models[id]; ok {
			model.RegistryStatus = spec.Status
			model.ReplacementModel = spec.ReplacementModel
			if spec.DelistedAt != nil && !spec.DelistedAt.IsZero() {
				model.DelistedAt = spec.DelistedAt.UTC().Format(time.RFC3339)
			}
			if spec.PlazaNoticeUntil != nil && !spec.PlazaNoticeUntil.IsZero() {
				model.PlazaNoticeUntil = spec.PlazaNoticeUntil.UTC().Format(time.RFC3339)
			}
			model.GroupID = gateway.CCVideoGroupID
			if unified > 0 {
				model.GroupID = unified
			}
			model.DispatchEnabled = spec.orderable() && gateway.CCVideoEnabled && model.GroupID > 0
			model.PriceTiers = spec.priceTiers()
			model.UpstreamRouting = CCVideoAdminRoutingStatus(id)
		} else {
			switch id {
			case MuseVideoModel:
				model.GroupID = gateway.VideoStudioMuseGroupID
				if unified > 0 {
					model.GroupID = unified
				}
				model.DispatchEnabled = true // An eligible exclusive Muse group can also be selected per user.
			case GoodPutH3Model:
				model.GroupID = gateway.GoodPutVideoPublicGroupID
				if unified > 0 {
					model.GroupID = unified
				}
				model.DispatchEnabled = model.GroupID > 0 && (unified > 0 || gateway.VideoStudioH3GroupID == 0 || model.GroupID == gateway.VideoStudioH3GroupID)
			case KlingVideoModel:
				model.GroupID = gateway.VideoStudioKlingGroupID
				if unified > 0 {
					model.GroupID = unified
				}
				model.DispatchEnabled = model.GroupID > 0 && gateway.WorkBuddyVideoKlingEnabled && config.WorkBuddyVideoOrigin(gateway.WorkBuddyVideoBaseURL) != ""
			default:
				if spec, ok := DigitalHumanModelSpecFor(id); ok {
					model.GroupID = gateway.DigitalHumanGroupID
					if unified > 0 {
						model.GroupID = unified
					}
					model.DispatchEnabled = cfg != nil && cfg.DigitalHuman.Enabled && model.GroupID > 0
					model.PriceStorage = "video_model_prices"
					model.PriceTiers = slices.Clone(spec.PriceTiers)
				} else if _, ok := goodPutWanSpec(id); ok {
					model.GroupID = gateway.GoodPutVideoWanGroupID
					if unified > 0 {
						model.GroupID = unified
					}
					model.DispatchEnabled = model.GroupID > 0 && gateway.GoodPutVideoWanEnabled
					model.PriceStorage = "video_model_prices"
					model.PriceTiers = mediaStudioVideoOfficialTiers(id)
				}
			}
		}
		result.Models = append(result.Models, model)
	}
	return result
}
