package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const SettingKeyCustomModelPricingDefaults = "custom_model_pricing_defaults"

// SetModelPricingLookupService attaches the auto-pricing lookup service.
func (s *SettingService) SetModelPricingLookupService(lookup *ModelPricingLookupService) {
	if s != nil {
		s.modelPricingLookup = lookup
	}
}

// ModelPricingLookupService returns the attached auto-pricing lookup service.
func (s *SettingService) ModelPricingLookupService() *ModelPricingLookupService {
	if s == nil {
		return nil
	}
	return s.modelPricingLookup
}

// SetCustomModelPricingChangeHook registers a callback invoked whenever custom
// global model pricing defaults are loaded or modified.
func (s *SettingService) SetCustomModelPricingChangeHook(fn func(entries map[string]CustomModelPricingEntry, usdToCNYRate float64)) {
	if s != nil {
		s.onCustomModelPricingChange = fn
	}
}

// CustomModelPricingEntry persists an administrator-approved default token
// price card for a model (usually discovered via public catalogs or AI lookup)
// so Model Plaza, channel display sync and channel authoring autofill can all
// resolve it immediately without requiring a binary release.
type CustomModelPricingEntry struct {
	Model             string  `json:"model"`
	Platform          string  `json:"platform,omitempty"`
	Currency          string  `json:"currency"` // USD or CNY
	InputPrice        float64 `json:"input_price"`
	OutputPrice       float64 `json:"output_price"`
	CacheWritePrice   float64 `json:"cache_write_price,omitempty"`
	CacheWrite1hPrice float64 `json:"cache_write_1h_price,omitempty"`
	CacheReadPrice    float64 `json:"cache_read_price,omitempty"`
	ImageInputPrice   float64 `json:"image_input_price,omitempty"`
	ImageOutputPrice  float64 `json:"image_output_price,omitempty"`
	Source            string  `json:"source,omitempty"`
	SourceURL         string  `json:"source_url,omitempty"`
	Notes             string  `json:"notes,omitempty"`
	UpdatedAt         string  `json:"updated_at,omitempty"`
}

func normalizeCustomModelPricingEntry(in CustomModelPricingEntry) (CustomModelPricingEntry, error) {
	model := strings.TrimSpace(in.Model)
	if model == "" {
		return CustomModelPricingEntry{}, infraerrors.BadRequest("INVALID_CUSTOM_MODEL_PRICING", "model name is required")
	}
	if len(model) > 200 {
		return CustomModelPricingEntry{}, infraerrors.BadRequest("INVALID_CUSTOM_MODEL_PRICING", "model name exceeds 200 characters")
	}
	currency, err := NormalizePricingCurrency(in.Currency)
	if err != nil {
		return CustomModelPricingEntry{}, infraerrors.BadRequest("INVALID_CUSTOM_MODEL_PRICING", err.Error())
	}
	for name, val := range map[string]float64{
		"input_price":          in.InputPrice,
		"output_price":         in.OutputPrice,
		"cache_write_price":    in.CacheWritePrice,
		"cache_write_1h_price": in.CacheWrite1hPrice,
		"cache_read_price":     in.CacheReadPrice,
		"image_input_price":    in.ImageInputPrice,
		"image_output_price":   in.ImageOutputPrice,
	} {
		if math.IsNaN(val) || math.IsInf(val, 0) || val < 0 {
			return CustomModelPricingEntry{}, infraerrors.BadRequest("INVALID_CUSTOM_MODEL_PRICING", fmt.Sprintf("%s must be a non-negative finite number", name))
		}
	}
	if in.InputPrice == 0 && in.OutputPrice == 0 && in.ImageInputPrice == 0 && in.ImageOutputPrice == 0 {
		return CustomModelPricingEntry{}, infraerrors.BadRequest("INVALID_CUSTOM_MODEL_PRICING", "at least one positive token or image price is required")
	}
	platform := strings.ToLower(strings.TrimSpace(in.Platform))
	if platform != "" && !domain.IsConcretePlatform(platform) {
		platform = ""
	}
	sourceURL := strings.TrimSpace(in.SourceURL)
	if len(sourceURL) > 1000 {
		sourceURL = sourceURL[:1000]
	}
	notes := strings.TrimSpace(in.Notes)
	if len(notes) > 500 {
		notes = notes[:500]
	}
	out := in
	out.Model = model
	out.Platform = platform
	out.Currency = currency
	out.Source = strings.TrimSpace(in.Source)
	out.SourceURL = sourceURL
	out.Notes = notes
	if strings.TrimSpace(out.UpdatedAt) == "" {
		out.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	return out, nil
}

func (e CustomModelPricingEntry) toLiteLLMPricing(usdToCNYRate float64) *LiteLLMModelPricing {
	factor := 1.0
	if e.Currency == PricingCurrencyCNY {
		if usdToCNYRate <= 0 {
			usdToCNYRate = DefaultPricingCurrencySettings().USDToCNYRate
		}
		factor = 1.0 / usdToCNYRate
	}
	provider := ""
	if e.Platform != "" {
		if spec, ok := domain.LookupPlatform(e.Platform); ok {
			provider = spec.LiteLLMProvider
		}
	}
	cacheWrite := e.CacheWritePrice * factor
	cacheWrite1h := e.CacheWrite1hPrice * factor
	cacheRead := e.CacheReadPrice * factor
	return &LiteLLMModelPricing{
		CacheCreationInputTokenCostExplicit: e.CacheWritePrice > 0 || e.CacheWrite1hPrice > 0,
		InputCostPerToken:                   e.InputPrice * factor,
		OutputCostPerToken:                  e.OutputPrice * factor,
		CacheCreationInputTokenCost:         cacheWrite,
		CacheCreationInputTokenCostAbove1hr: cacheWrite1h,
		CacheReadInputTokenCost:             cacheRead,
		InputCostPerImageToken:              e.ImageInputPrice * factor,
		OutputCostPerImageToken:             e.ImageOutputPrice * factor,
		LiteLLMProvider:                     provider,
		Mode:                                "chat",
		SupportsPromptCaching:               cacheWrite > 0 || cacheWrite1h > 0 || cacheRead > 0,
	}
}

func (e CustomModelPricingEntry) toNativeCNYModelPricing() *ModelPricing {
	if e.Currency != PricingCurrencyCNY {
		return nil
	}
	supportsBreakdown := e.CacheWrite1hPrice > 0
	return &ModelPricing{
		InputPricePerToken:         e.InputPrice,
		OutputPricePerToken:        e.OutputPrice,
		CacheCreationPricePerToken: e.CacheWritePrice,
		CacheCreation5mPrice:       e.CacheWritePrice,
		CacheCreation1hPrice:       e.CacheWrite1hPrice,
		CacheReadPricePerToken:     e.CacheReadPrice,
		ImageInputPricePerToken:    e.ImageInputPrice,
		ImageOutputPricePerToken:   e.ImageOutputPrice,
		SupportsCacheBreakdown:     supportsBreakdown,
	}
}

// GetCustomModelPricingDefaults reads persisted global custom model pricing defaults.
func (s *SettingService) GetCustomModelPricingDefaults(ctx context.Context) ([]CustomModelPricingEntry, error) {
	entriesMap, err := s.getCustomModelPricingMap(ctx)
	if err != nil {
		return nil, err
	}
	return sortedCustomModelPricingList(entriesMap), nil
}

func (s *SettingService) getCustomModelPricingMap(ctx context.Context) (map[string]CustomModelPricingEntry, error) {
	result := make(map[string]CustomModelPricingEntry)
	if s == nil || s.settingRepo == nil {
		return result, nil
	}
	raw, err := s.settingRepo.GetValue(ctx, SettingKeyCustomModelPricingDefaults)
	if errors.Is(err, ErrSettingNotFound) || (err == nil && strings.TrimSpace(raw) == "") {
		return result, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read custom model pricing defaults: %w", err)
	}
	var parsed map[string]CustomModelPricingEntry
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil, fmt.Errorf("decode custom model pricing defaults: %w", err)
	}
	for key, entry := range parsed {
		if strings.TrimSpace(entry.Model) == "" {
			entry.Model = key
		}
		normalizedKey := strings.ToLower(strings.TrimSpace(entry.Model))
		if normalizedKey == "" {
			continue
		}
		result[normalizedKey] = entry
	}
	return result, nil
}

// UpsertCustomModelPricingDefaults validates, persists and hot-applies one or
// more custom global default model prices.
func (s *SettingService) UpsertCustomModelPricingDefaults(ctx context.Context, incoming []CustomModelPricingEntry) ([]CustomModelPricingEntry, error) {
	if s == nil || s.settingRepo == nil {
		return nil, errors.New("setting repository unavailable")
	}
	if len(incoming) == 0 {
		return nil, infraerrors.BadRequest("INVALID_CUSTOM_MODEL_PRICING", "at least one model pricing entry is required")
	}
	if len(incoming) > 100 {
		return nil, infraerrors.BadRequest("INVALID_CUSTOM_MODEL_PRICING", "at most 100 entries per request")
	}
	current, err := s.getCustomModelPricingMap(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	for _, rawEntry := range incoming {
		rawEntry.UpdatedAt = now
		entry, err := normalizeCustomModelPricingEntry(rawEntry)
		if err != nil {
			return nil, err
		}
		current[strings.ToLower(entry.Model)] = entry
	}
	if err := s.saveCustomModelPricingMap(ctx, current); err != nil {
		return nil, err
	}
	return sortedCustomModelPricingList(current), nil
}

// DeleteCustomModelPricingDefault removes a custom global default model price
// and hot-refreshes PricingService.
func (s *SettingService) DeleteCustomModelPricingDefault(ctx context.Context, model string) ([]CustomModelPricingEntry, error) {
	if s == nil || s.settingRepo == nil {
		return nil, errors.New("setting repository unavailable")
	}
	key := strings.ToLower(strings.TrimSpace(model))
	if key == "" {
		return nil, infraerrors.BadRequest("INVALID_CUSTOM_MODEL_PRICING", "model name is required")
	}
	current, err := s.getCustomModelPricingMap(ctx)
	if err != nil {
		return nil, err
	}
	delete(current, key)
	if err := s.saveCustomModelPricingMap(ctx, current); err != nil {
		return nil, err
	}
	return sortedCustomModelPricingList(current), nil
}

func (s *SettingService) saveCustomModelPricingMap(ctx context.Context, entries map[string]CustomModelPricingEntry) error {
	data, err := json.Marshal(entries)
	if err != nil {
		return fmt.Errorf("marshal custom model pricing defaults: %w", err)
	}
	if err := s.settingRepo.Set(ctx, SettingKeyCustomModelPricingDefaults, string(data)); err != nil {
		return fmt.Errorf("save custom model pricing defaults: %w", err)
	}
	s.applyCustomModelPricingToPricingService(ctx, entries)
	if s.broadcastPricing != nil {
		s.broadcastPricing(ctx)
	}
	return nil
}

func (s *SettingService) applyCustomModelPricingToPricingService(ctx context.Context, entries map[string]CustomModelPricingEntry) {
	if s == nil || s.onCustomModelPricingChange == nil {
		return
	}
	rate := DefaultPricingCurrencySettings().USDToCNYRate
	if policy, err := s.GetPricingCurrencySettings(ctx); err == nil && policy.USDToCNYRate > 0 {
		rate = policy.USDToCNYRate
	}
	s.onCustomModelPricingChange(entries, rate)
}

// SyncCustomModelPricingToPricingService loads persisted custom pricing defaults
// from the database and pushes them into the runtime PricingService overlay.
func (s *SettingService) SyncCustomModelPricingToPricingService(ctx context.Context) error {
	entries, err := s.getCustomModelPricingMap(ctx)
	if err != nil {
		return err
	}
	s.applyCustomModelPricingToPricingService(ctx, entries)
	return nil
}

func sortedCustomModelPricingList(entries map[string]CustomModelPricingEntry) []CustomModelPricingEntry {
	out := make([]CustomModelPricingEntry, 0, len(entries))
	for _, entry := range entries {
		out = append(out, entry)
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Model) < strings.ToLower(out[j].Model)
	})
	return out
}
