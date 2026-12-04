package admin

import (
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// GetModelPricingLookupSettings returns automatic model pricing lookup settings
// plus available site accounts and WebSearch readiness for the admin UI.
// GET /api/v1/admin/settings/model-pricing-lookup
func (h *SettingHandler) GetModelPricingLookupSettings(c *gin.Context) {
	if h.settingService == nil {
		response.ErrorFrom(c, infraerrors.ServiceUnavailable("SETTINGS_UNAVAILABLE", "setting service unavailable"))
		return
	}
	settings, err := h.settingService.GetModelPricingLookupSettings(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	var accounts []service.ModelPricingLookupAccountOption
	if lookup := h.settingService.ModelPricingLookupService(); lookup != nil {
		if opts, optErr := lookup.ListInternalAccountOptions(c.Request.Context()); optErr == nil {
			accounts = opts
		}
	}
	if accounts == nil {
		accounts = []service.ModelPricingLookupAccountOption{}
	}
	response.Success(c, gin.H{
		"settings":           settings,
		"internal_accounts":  accounts,
		"web_search_enabled": h.settingService.IsWebSearchEmulationEnabled(c.Request.Context()),
	})
}

// UpdateModelPricingLookupSettings updates automatic model pricing lookup settings.
// PUT /api/v1/admin/settings/model-pricing-lookup
func (h *SettingHandler) UpdateModelPricingLookupSettings(c *gin.Context) {
	if h.settingService == nil {
		response.ErrorFrom(c, infraerrors.ServiceUnavailable("SETTINGS_UNAVAILABLE", "setting service unavailable"))
		return
	}
	var req service.ModelPricingLookupSettings
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorFrom(c, infraerrors.BadRequest("VALIDATION_ERROR", err.Error()))
		return
	}
	updated, err := h.settingService.UpdateModelPricingLookupSettings(c.Request.Context(), &req)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, updated)
}

// TestModelPricingLookup tests automatic pricing lookup for a single model ID.
// POST /api/v1/admin/settings/model-pricing-lookup/test
func (h *SettingHandler) TestModelPricingLookup(c *gin.Context) {
	if h.settingService == nil {
		response.ErrorFrom(c, infraerrors.ServiceUnavailable("SETTINGS_UNAVAILABLE", "setting service unavailable"))
		return
	}
	lookup := h.settingService.ModelPricingLookupService()
	if lookup == nil {
		response.ErrorFrom(c, infraerrors.ServiceUnavailable("PRICING_LOOKUP_UNAVAILABLE", "model pricing lookup service unavailable"))
		return
	}
	var req struct {
		Model     string `json:"model" binding:"required"`
		Platform  string `json:"platform"`
		Currency  string `json:"currency"`
		SkipLocal bool   `json:"skip_local"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorFrom(c, infraerrors.BadRequest("VALIDATION_ERROR", err.Error()))
		return
	}
	results, err := lookup.LookupBatch(c.Request.Context(), service.ModelPricingLookupRequest{
		Models:    []string{req.Model},
		Platform:  req.Platform,
		Currency:  req.Currency,
		SkipLocal: req.SkipLocal,
	})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if len(results) == 0 {
		response.Success(c, service.ModelPricingLookupResult{Model: strings.TrimSpace(req.Model), Found: false})
		return
	}
	response.Success(c, results[0])
}

// ListCustomModelPricingDefaults lists all saved custom global default model prices.
// GET /api/v1/admin/settings/custom-model-pricing
func (h *SettingHandler) ListCustomModelPricingDefaults(c *gin.Context) {
	if h.settingService == nil {
		response.ErrorFrom(c, infraerrors.ServiceUnavailable("SETTINGS_UNAVAILABLE", "setting service unavailable"))
		return
	}
	items, err := h.settingService.GetCustomModelPricingDefaults(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"items": items})
}

// UpsertCustomModelPricingDefaults creates or updates custom global default model prices.
// PUT /api/v1/admin/settings/custom-model-pricing
func (h *SettingHandler) UpsertCustomModelPricingDefaults(c *gin.Context) {
	if h.settingService == nil {
		response.ErrorFrom(c, infraerrors.ServiceUnavailable("SETTINGS_UNAVAILABLE", "setting service unavailable"))
		return
	}
	var req struct {
		Items []service.CustomModelPricingEntry `json:"items" binding:"required,min=1"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorFrom(c, infraerrors.BadRequest("VALIDATION_ERROR", err.Error()))
		return
	}
	items, err := h.settingService.UpsertCustomModelPricingDefaults(c.Request.Context(), req.Items)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"items": items})
}

// DeleteCustomModelPricingDefault deletes one custom global default model price.
// DELETE /api/v1/admin/settings/custom-model-pricing/:model
func (h *SettingHandler) DeleteCustomModelPricingDefault(c *gin.Context) {
	if h.settingService == nil {
		response.ErrorFrom(c, infraerrors.ServiceUnavailable("SETTINGS_UNAVAILABLE", "setting service unavailable"))
		return
	}
	model := strings.TrimSpace(strings.TrimPrefix(c.Param("model"), "/"))
	if model == "" {
		model = strings.TrimSpace(c.Query("model"))
	}
	items, err := h.settingService.DeleteCustomModelPricingDefault(c.Request.Context(), model)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"items": items})
}

// LookupModelPricing resolves default pricing for one or more unknown/new models
// using live public catalogs (models.dev / OpenRouter) and optional AI web search.
// POST /api/v1/admin/channels/model-pricing/lookup
func (h *ChannelHandler) LookupModelPricing(c *gin.Context) {
	if h.pricingService == nil || h.pricingService.ModelPricingLookupService() == nil {
		response.ErrorFrom(c, infraerrors.ServiceUnavailable("PRICING_LOOKUP_UNAVAILABLE", "model pricing lookup service unavailable"))
		return
	}
	var req service.ModelPricingLookupRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorFrom(c, infraerrors.BadRequest("VALIDATION_ERROR", err.Error()))
		return
	}
	results, err := h.pricingService.ModelPricingLookupService().LookupBatch(c.Request.Context(), req)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"results": results})
}
