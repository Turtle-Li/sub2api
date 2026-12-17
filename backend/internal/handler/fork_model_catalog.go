package handler

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// ForkModelCatalogHandler serves the fork-isolated public standard model catalog
// at GET /api/v1/catalog.
//
// Access rules:
//   - Follows ModelPlazaRuntime.Enabled (404 when disabled).
//   - Enforces ModelPlazaRuntime.RequireAuth when enabled (401 when unauthenticated).
//   - Always serves the public standard catalog (never includes exclusive groups,
//     user-specific rate overrides, composite groups, or virtual bundles).
type ForkModelCatalogHandler struct {
	catalogService *service.ForkModelCatalogService
	settingService *service.SettingService
}

func NewForkModelCatalogHandler(
	catalogService *service.ForkModelCatalogService,
	settingService *service.SettingService,
) *ForkModelCatalogHandler {
	return &ForkModelCatalogHandler{
		catalogService: catalogService,
		settingService: settingService,
	}
}

type forkCatalogChatChannelDTO struct {
	GroupID                   int64                      `json:"group_id"`
	GroupName                 string                     `json:"group_name"`
	GroupDescription          string                     `json:"group_description,omitempty"`
	Platform                  string                     `json:"platform"`
	SubscriptionType          string                     `json:"subscription_type"`
	RateMultiplier            float64                    `json:"rate_multiplier"`
	DisplayCurrency           string                     `json:"display_currency"`
	DisplayUSDRate            float64                    `json:"display_usd_rate"`
	PeakRateEnabled           bool                       `json:"peak_rate_enabled,omitempty"`
	PeakStart                 string                     `json:"peak_start,omitempty"`
	PeakEnd                   string                     `json:"peak_end,omitempty"`
	PeakRateMultiplier        float64                    `json:"peak_rate_multiplier,omitempty"`
	LongContextPricingEnabled bool                       `json:"long_context_pricing_enabled"`
	LongContextBasis          string                     `json:"long_context_basis,omitempty"`
	EffectiveInputPerMillion  *float64                   `json:"effective_input_per_million,omitempty"`
	EffectiveOutputPerMillion *float64                   `json:"effective_output_per_million,omitempty"`
	Pricing                   *userSupportedModelPricing `json:"pricing,omitempty"`
	TimePricing               *modelPlazaTimePricing     `json:"time_pricing,omitempty"`
}

type forkCatalogChatModelDTO struct {
	ID                   string                      `json:"id"`
	Label                string                      `json:"label"`
	Vendor               string                      `json:"vendor"`
	OfficialPricing      *modelPlazaOfficialPricing  `json:"official_pricing,omitempty"`
	OfficialCurrency     string                      `json:"official_currency,omitempty"`
	BestInputPerMillion  *float64                    `json:"best_input_per_million,omitempty"`
	BestOutputPerMillion *float64                    `json:"best_output_per_million,omitempty"`
	BestCurrency         string                      `json:"best_currency,omitempty"`
	MinRateMultiplier    float64                     `json:"min_rate_multiplier"`
	HasPayg              bool                        `json:"has_payg"`
	HasSubscription      bool                        `json:"has_subscription"`
	Channels             []forkCatalogChatChannelDTO `json:"channels"`
}

type forkCatalogChatSectionDTO struct {
	Models []forkCatalogChatModelDTO `json:"models"`
}

type forkCatalogResponseDTO struct {
	Revision     string                     `json:"revision"`
	Description  string                     `json:"description,omitempty"`
	Currency     string                     `json:"currency"`
	USDToCNYRate float64                    `json:"usd_to_cny_rate"`
	Chat         forkCatalogChatSectionDTO  `json:"chat"`
	Image        service.PublicCatalogImage `json:"image"`
	Video        service.PublicCatalogVideo `json:"video"`
	TTS          service.PublicCatalogTTS   `json:"tts"`
	BGM          service.PublicCatalogBGM   `json:"bgm"`
}

// Get handles GET /api/v1/catalog.
func (h *ForkModelCatalogHandler) Get(c *gin.Context) {
	if h == nil || h.settingService == nil || h.catalogService == nil {
		response.NotFound(c, "Model catalog is not enabled")
		return
	}
	ctx := c.Request.Context()
	rt := h.settingService.GetModelPlazaRuntime(ctx)
	if !rt.Enabled {
		response.NotFound(c, "Model plaza is not enabled")
		return
	}
	_, authed := middleware.GetAuthSubjectFromContext(c)
	if rt.RequireAuth && !authed {
		response.Unauthorized(c, "Authentication required")
		return
	}

	catalog, err := h.catalogService.GetCatalog(ctx)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	dto := toForkCatalogResponseDTO(catalog, c.GetHeader("Accept-Language"))
	c.Writer.Header().Add("Vary", "Accept-Language")
	c.Header("Cache-Control", "public, max-age=30")
	response.Success(c, dto)
}

func toForkCatalogResponseDTO(src *service.PublicModelCatalog, acceptLang string) forkCatalogResponseDTO {
	out := forkCatalogResponseDTO{
		Chat: forkCatalogChatSectionDTO{Models: []forkCatalogChatModelDTO{}},
		Image: service.PublicCatalogImage{
			Models: []service.PublicImageModel{},
		},
		Video: service.PublicCatalogVideo{
			Models: []service.PublicVideoModel{},
		},
		TTS: service.PublicCatalogTTS{
			Models: []service.PublicTTSModel{},
		},
		BGM: service.PublicCatalogBGM{
			Models: []service.PublicBGMModel{},
		},
	}
	if src == nil {
		return out
	}
	out.Revision = src.Revision
	out.Description = src.Description
	out.Currency = src.Currency
	out.USDToCNYRate = src.USDToCNYRate
	if src.Image.Models != nil {
		out.Image = src.Image
	}
	if src.Video.Models != nil {
		out.Video = src.Video
	}
	if src.TTS.Models != nil || src.TTS.VoiceClone != nil {
		out.TTS = src.TTS
		if out.TTS.Models == nil {
			out.TTS.Models = []service.PublicTTSModel{}
		}
	}
	out.BGM = src.BGM
	if out.BGM.Models == nil {
		out.BGM.Models = []service.PublicBGMModel{}
	}

	if len(src.Chat.Models) > 0 {
		models := make([]forkCatalogChatModelDTO, 0, len(src.Chat.Models))
		for i := range src.Chat.Models {
			m := &src.Chat.Models[i]
			channels := make([]forkCatalogChatChannelDTO, 0, len(m.Channels))
			for j := range m.Channels {
				ch := &m.Channels[j]
				name, desc := ch.GroupI18n.Localize(acceptLang, ch.GroupName, ch.GroupDescription)
				channels = append(channels, forkCatalogChatChannelDTO{
					GroupID:                   ch.GroupID,
					GroupName:                 name,
					GroupDescription:          desc,
					Platform:                  ch.Platform,
					SubscriptionType:          ch.SubscriptionType,
					RateMultiplier:            ch.RateMultiplier,
					DisplayCurrency:           ch.DisplayCurrency,
					DisplayUSDRate:            ch.DisplayUSDRate,
					PeakRateEnabled:           ch.PeakRateEnabled,
					PeakStart:                 ch.PeakStart,
					PeakEnd:                   ch.PeakEnd,
					PeakRateMultiplier:        ch.PeakRateMultiplier,
					LongContextPricingEnabled: ch.LongContextPricingEnabled,
					LongContextBasis:          ch.LongContextBasis,
					EffectiveInputPerMillion:  ch.EffectiveInputPerMillion,
					EffectiveOutputPerMillion: ch.EffectiveOutputPerMillion,
					Pricing:                   toUserPricing(ch.Pricing),
					TimePricing:               toModelPlazaTimePricing(ch.TimePricing),
				})
			}
			models = append(models, forkCatalogChatModelDTO{
				ID:                   m.ID,
				Label:                m.Label,
				Vendor:               m.Vendor,
				OfficialPricing:      toModelPlazaOfficialPricing(m.OfficialPricing),
				OfficialCurrency:     m.OfficialCurrency,
				BestInputPerMillion:  m.BestInputPerMillion,
				BestOutputPerMillion: m.BestOutputPerMillion,
				BestCurrency:         m.BestCurrency,
				MinRateMultiplier:    m.MinRateMultiplier,
				HasPayg:              m.HasPayg,
				HasSubscription:      m.HasSubscription,
				Channels:             channels,
			})
		}
		out.Chat.Models = models
	}
	return out
}
