package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/domain"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/util/urlvalidator"
	"golang.org/x/sync/singleflight"
)

const (
	SettingKeyModelPricingLookup = "model_pricing_lookup_settings"

	ModelPricingLookupAIModeDisabled  = "disabled"
	ModelPricingLookupAIModeInternal  = "internal"
	ModelPricingLookupAIModeCustomAPI = "custom_api"

	defaultModelsDevAPIURL   = "https://models.dev/api.json"
	defaultOpenRouterAPIURL  = "https://openrouter.ai/api/v1/models"
	defaultLookupTimeoutSec  = 45
	publicCatalogCacheTTL    = 30 * time.Minute
	maxBatchLookupModels     = 20
	maxBatchLookupConcurrent = 3
)

var (
	lookupDateSuffixPattern = regexp.MustCompile(`-(?:20\d{6}|\d{4}-\d{2}-\d{2})$`)
	lookupVersionDotPattern = regexp.MustCompile(`(\d)-(\d)`)
)

// ModelPricingLookupSettings controls automatic lookup for newly discovered or
// unpriced models across public live catalogs (L1) and AI web search (L2).
type ModelPricingLookupSettings struct {
	Enabled             bool   `json:"enabled"`
	EnablePublicCatalog bool   `json:"enable_public_catalog"`
	AIMode              string `json:"ai_mode"` // disabled | internal | custom_api
	InternalAccountID   int64  `json:"internal_account_id,omitempty"`
	InternalModel       string `json:"internal_model,omitempty"`
	UseWebSearch        bool   `json:"use_web_search"`
	CustomBaseURL       string `json:"custom_base_url,omitempty"`
	CustomAPIKey        string `json:"custom_api_key,omitempty"`
	CustomAPIKeySet     bool   `json:"custom_api_key_configured"`
	CustomModel         string `json:"custom_model,omitempty"`
	ProxyID             *int64 `json:"proxy_id,omitempty"`
	TimeoutSeconds      int    `json:"timeout_seconds"`
}

func defaultModelPricingLookupSettings() *ModelPricingLookupSettings {
	return &ModelPricingLookupSettings{
		Enabled:             true,
		EnablePublicCatalog: true,
		AIMode:              ModelPricingLookupAIModeDisabled,
		UseWebSearch:        true,
		TimeoutSeconds:      defaultLookupTimeoutSec,
	}
}

// ModelPricingLookupAccountOption is a secret-free summary of an active site
// account that can be selected as the internal AI pricing lookup model.
type ModelPricingLookupAccountOption struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Platform string `json:"platform"`
	Type     string `json:"type"`
}

// ModelPricingLookupRequest queries pricing for one or more model IDs.
type ModelPricingLookupRequest struct {
	Models    []string `json:"models"`
	Platform  string   `json:"platform,omitempty"`
	Currency  string   `json:"currency,omitempty"`
	SkipLocal bool     `json:"skip_local,omitempty"`
}

// ModelPricingLookupResult is the structured result for one model lookup.
type ModelPricingLookupResult struct {
	Model             string   `json:"model"`
	Platform          string   `json:"platform,omitempty"`
	Found             bool     `json:"found"`
	Source            string   `json:"source,omitempty"` // local_catalog | models_dev | openrouter | ai_internal | ai_custom_api
	Currency          string   `json:"currency,omitempty"`
	OriginalCurrency  string   `json:"original_currency,omitempty"`
	InputPrice        *float64 `json:"input_price,omitempty"`
	OutputPrice       *float64 `json:"output_price,omitempty"`
	CacheWritePrice   *float64 `json:"cache_write_price,omitempty"`
	CacheWrite1hPrice *float64 `json:"cache_write_1h_price,omitempty"`
	CacheReadPrice    *float64 `json:"cache_read_price,omitempty"`
	ImageInputPrice   *float64 `json:"image_input_price,omitempty"`
	ImageOutputPrice  *float64 `json:"image_output_price,omitempty"`
	SourceURL         string   `json:"source_url,omitempty"`
	SourceTitle       string   `json:"source_title,omitempty"`
	Confidence        string   `json:"confidence,omitempty"` // high | medium | low
	Notes             string   `json:"notes,omitempty"`
	EvidenceURLs      []string `json:"evidence_urls,omitempty"`
	LatencyMs         int64    `json:"latency_ms,omitempty"`
	Error             string   `json:"error,omitempty"`
}

func (s *SettingService) GetModelPricingLookupSettings(ctx context.Context) (*ModelPricingLookupSettings, error) {
	cfg, err := s.getModelPricingLookupSettingsRaw(ctx)
	if err != nil {
		return nil, err
	}
	masked := *cfg
	masked.CustomAPIKeySet = strings.TrimSpace(cfg.CustomAPIKey) != ""
	masked.CustomAPIKey = ""
	return &masked, nil
}

func (s *SettingService) getModelPricingLookupSettingsRaw(ctx context.Context) (*ModelPricingLookupSettings, error) {
	cfg := defaultModelPricingLookupSettings()
	if s == nil || s.settingRepo == nil {
		return cfg, nil
	}
	raw, err := s.settingRepo.GetValue(ctx, SettingKeyModelPricingLookup)
	if errors.Is(err, ErrSettingNotFound) || (err == nil && strings.TrimSpace(raw) == "") {
		return cfg, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read model pricing lookup settings: %w", err)
	}
	if err := json.Unmarshal([]byte(raw), cfg); err != nil {
		return nil, fmt.Errorf("decode model pricing lookup settings: %w", err)
	}
	if cfg.AIMode == "" {
		cfg.AIMode = ModelPricingLookupAIModeDisabled
	}
	if cfg.TimeoutSeconds <= 0 {
		cfg.TimeoutSeconds = defaultLookupTimeoutSec
	}
	return cfg, nil
}

func (s *SettingService) UpdateModelPricingLookupSettings(ctx context.Context, incoming *ModelPricingLookupSettings) (*ModelPricingLookupSettings, error) {
	if s == nil || s.settingRepo == nil {
		return nil, errors.New("setting repository unavailable")
	}
	if incoming == nil {
		return nil, infraerrors.BadRequest("INVALID_PRICING_LOOKUP_SETTINGS", "settings payload is required")
	}
	existing, _ := s.getModelPricingLookupSettingsRaw(ctx)

	next := *incoming
	next.AIMode = strings.ToLower(strings.TrimSpace(next.AIMode))
	if next.AIMode == "" {
		next.AIMode = ModelPricingLookupAIModeDisabled
	}
	switch next.AIMode {
	case ModelPricingLookupAIModeDisabled, ModelPricingLookupAIModeInternal, ModelPricingLookupAIModeCustomAPI:
	default:
		return nil, infraerrors.BadRequest("INVALID_PRICING_LOOKUP_SETTINGS", fmt.Sprintf("unsupported ai_mode: %s", next.AIMode))
	}
	if next.TimeoutSeconds == 0 {
		next.TimeoutSeconds = defaultLookupTimeoutSec
	}
	if next.TimeoutSeconds < 10 || next.TimeoutSeconds > 120 {
		return nil, infraerrors.BadRequest("INVALID_PRICING_LOOKUP_SETTINGS", "timeout_seconds must be between 10 and 120")
	}
	if next.InternalAccountID < 0 {
		return nil, infraerrors.BadRequest("INVALID_PRICING_LOOKUP_SETTINGS", "internal_account_id must be non-negative")
	}
	next.InternalModel = strings.TrimSpace(next.InternalModel)
	next.CustomBaseURL = strings.TrimSpace(next.CustomBaseURL)
	next.CustomModel = strings.TrimSpace(next.CustomModel)
	next.CustomAPIKey = strings.TrimSpace(next.CustomAPIKey)

	// Preserve saved API key when omitted from update payload unless explicitly cleared via custom_api_key_configured=false?
	// Standard convention (matches websearch_config): empty incoming key preserves existing key.
	if next.CustomAPIKey == "" && existing != nil && existing.CustomAPIKey != "" {
		next.CustomAPIKey = existing.CustomAPIKey
	}
	next.CustomAPIKeySet = false // never persist derived mask flag as truth

	if next.CustomBaseURL != "" {
		allowPrivate := s.cfg != nil && s.cfg.Security.URLAllowlist.AllowPrivateHosts
		allowInsecure := s.cfg != nil && s.cfg.Security.URLAllowlist.AllowInsecureHTTP
		if _, err := urlvalidator.ValidateHTTPURL(next.CustomBaseURL, allowInsecure, urlvalidator.ValidationOptions{
			AllowPrivate: allowPrivate,
		}); err != nil {
			return nil, infraerrors.BadRequest("INVALID_PRICING_LOOKUP_SETTINGS", fmt.Sprintf("invalid custom_base_url: %v", err))
		}
	}

	if next.Enabled && next.AIMode == ModelPricingLookupAIModeCustomAPI {
		if next.CustomBaseURL == "" {
			return nil, infraerrors.BadRequest("INVALID_PRICING_LOOKUP_SETTINGS", "custom_base_url is required when ai_mode is custom_api")
		}
		if next.CustomModel == "" {
			return nil, infraerrors.BadRequest("INVALID_PRICING_LOOKUP_SETTINGS", "custom_model is required when ai_mode is custom_api")
		}
		if next.CustomAPIKey == "" {
			return nil, infraerrors.BadRequest("INVALID_PRICING_LOOKUP_SETTINGS", "custom_api_key is required when ai_mode is custom_api")
		}
	}
	if next.ProxyID != nil && *next.ProxyID <= 0 {
		next.ProxyID = nil
	}

	data, err := json.Marshal(&next)
	if err != nil {
		return nil, fmt.Errorf("marshal model pricing lookup settings: %w", err)
	}
	if err := s.settingRepo.Set(ctx, SettingKeyModelPricingLookup, string(data)); err != nil {
		return nil, fmt.Errorf("save model pricing lookup settings: %w", err)
	}
	masked := next
	masked.CustomAPIKeySet = next.CustomAPIKey != ""
	masked.CustomAPIKey = ""
	return &masked, nil
}

type publicCatalogEntry struct {
	ID              string
	Provider        string
	InputPerToken   float64
	OutputPerToken  float64
	CacheWriteToken float64
	CacheReadToken  float64
	Source          string
	SourceURL       string
	SourceTitle     string
}

type publicCatalogCache struct {
	mu        sync.RWMutex
	entries   map[string][]publicCatalogEntry // normalized model id -> candidates
	expiresAt time.Time
}

// ModelPricingLookupService resolves pricing for unknown or new models through
// L0 local catalog -> L1 public live catalogs (models.dev & OpenRouter) ->
// L2 configurable AI web search (internal site account or custom OpenAI-compatible API).
type ModelPricingLookupService struct {
	cfg                 *config.Config
	settingService      *SettingService
	pricingService      *PricingService
	billingService      *BillingService
	accountRepo         AccountRepository
	proxyRepo           ProxyRepository
	openAITokenProvider *OpenAITokenProvider
	claudeTokenProvider *ClaudeTokenProvider
	geminiTokenProvider *GeminiTokenProvider

	modelsDevURL  string
	openRouterURL string
	httpClient    *http.Client

	publicCache publicCatalogCache
	publicSF    singleflight.Group
}

func NewModelPricingLookupService(
	cfg *config.Config,
	settingService *SettingService,
	pricingService *PricingService,
	billingService *BillingService,
	accountRepo AccountRepository,
	proxyRepo ProxyRepository,
	openAITokenProvider *OpenAITokenProvider,
	claudeTokenProvider *ClaudeTokenProvider,
	geminiTokenProvider *GeminiTokenProvider,
) *ModelPricingLookupService {
	return &ModelPricingLookupService{
		cfg:                 cfg,
		settingService:      settingService,
		pricingService:      pricingService,
		billingService:      billingService,
		accountRepo:         accountRepo,
		proxyRepo:           proxyRepo,
		openAITokenProvider: openAITokenProvider,
		claudeTokenProvider: claudeTokenProvider,
		geminiTokenProvider: geminiTokenProvider,
		modelsDevURL:        defaultModelsDevAPIURL,
		openRouterURL:       defaultOpenRouterAPIURL,
	}
}

// ListInternalAccountOptions returns active, secret-free site accounts usable
// for internal AI pricing lookup selection in the admin settings UI.
func (s *ModelPricingLookupService) ListInternalAccountOptions(ctx context.Context) ([]ModelPricingLookupAccountOption, error) {
	if s == nil || s.accountRepo == nil {
		return []ModelPricingLookupAccountOption{}, nil
	}
	accounts, err := s.accountRepo.ListAllWithFilters(ctx, "", "", StatusActive, "", 0, "")
	if err != nil {
		return nil, err
	}
	options := make([]ModelPricingLookupAccountOption, 0, len(accounts))
	for i := range accounts {
		acc := &accounts[i]
		if !acc.IsActive() || !s.isAccountSupportedForInternalLookup(acc) {
			continue
		}
		options = append(options, ModelPricingLookupAccountOption{
			ID:       acc.ID,
			Name:     acc.Name,
			Platform: acc.Platform,
			Type:     acc.Type,
		})
	}
	sort.Slice(options, func(i, j int) bool {
		if options[i].Platform != options[j].Platform {
			return options[i].Platform < options[j].Platform
		}
		return options[i].ID < options[j].ID
	})
	return options, nil
}

// LookupBatch resolves pricing for up to maxBatchLookupModels models with bounded concurrency.
func (s *ModelPricingLookupService) LookupBatch(ctx context.Context, req ModelPricingLookupRequest) ([]ModelPricingLookupResult, error) {
	if s == nil {
		return nil, infraerrors.ServiceUnavailable("PRICING_LOOKUP_UNAVAILABLE", "model pricing lookup service unavailable")
	}
	currency, err := NormalizePricingCurrency(req.Currency)
	if err != nil {
		return nil, infraerrors.BadRequest("INVALID_CURRENCY", err.Error())
	}
	models := make([]string, 0, len(req.Models))
	seen := make(map[string]bool, len(req.Models))
	for _, raw := range req.Models {
		m := strings.TrimSpace(raw)
		if m == "" {
			continue
		}
		key := strings.ToLower(m)
		if seen[key] {
			continue
		}
		seen[key] = true
		models = append(models, m)
	}
	if len(models) == 0 {
		return nil, infraerrors.BadRequest("MISSING_PARAMETER", "at least one model is required")
	}
	if len(models) > maxBatchLookupModels {
		return nil, infraerrors.BadRequest("TOO_MANY_MODELS", fmt.Sprintf("at most %d models per lookup request", maxBatchLookupModels))
	}

	settings, err := s.settingService.getModelPricingLookupSettingsRaw(ctx)
	if err != nil {
		return nil, err
	}
	if !settings.Enabled && req.SkipLocal {
		return nil, infraerrors.BadRequest("PRICING_LOOKUP_DISABLED", "automatic model pricing lookup is disabled in settings")
	}

	platform := strings.ToLower(strings.TrimSpace(req.Platform))
	results := make([]ModelPricingLookupResult, len(models))
	sem := make(chan struct{}, maxBatchLookupConcurrent)
	var wg sync.WaitGroup
	for i, model := range models {
		wg.Add(1)
		go func(idx int, modelName string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results[idx] = ModelPricingLookupResult{Model: modelName, Platform: platform, Found: false, Error: ctx.Err().Error()}
				return
			}
			results[idx] = s.lookupSingleModel(ctx, settings, modelName, platform, currency, req.SkipLocal)
		}(i, model)
	}
	wg.Wait()
	return results, nil
}

func (s *ModelPricingLookupService) lookupSingleModel(
	ctx context.Context,
	settings *ModelPricingLookupSettings,
	model string,
	platform string,
	currency string,
	skipLocal bool,
) ModelPricingLookupResult {
	start := time.Now()
	res := ModelPricingLookupResult{
		Model:    model,
		Platform: platform,
		Currency: currency,
	}

	// L0: Local deterministic catalog (LiteLLM + built-in + custom DB defaults).
	if !skipLocal && s.billingService != nil {
		if pricing, err := s.billingService.GetModelPricingForAuthoring(model, currency); err == nil && pricing != nil {
			res.Found = true
			res.Source = "local_catalog"
			res.OriginalCurrency = currency
			res.Confidence = "high"
			res.Notes = "Matched from local pricing catalog"
			applyModelPricingToLookupResult(&res, pricing)
			res.LatencyMs = time.Since(start).Milliseconds()
			return res
		}
	}

	if !settings.Enabled {
		res.Error = "automatic pricing lookup is disabled"
		res.LatencyMs = time.Since(start).Milliseconds()
		return res
	}

	timeout := time.Duration(settings.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = defaultLookupTimeoutSec * time.Second
	}
	lookupCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// L1: Public live catalogs (models.dev & OpenRouter).
	if settings.EnablePublicCatalog {
		if entry, ok := s.lookupPublicCatalogs(lookupCtx, settings, model, platform); ok {
			rate := s.currentUSDToCNYRate(lookupCtx)
			factor := 1.0
			note := fmt.Sprintf("Matched from %s live catalog (USD)", entry.Source)
			if currency == PricingCurrencyCNY {
				factor = rate
				note = fmt.Sprintf("Matched from %s live catalog (USD converted to CNY at %.4f)", entry.Source, rate)
			}
			res.Found = true
			res.Source = entry.Source
			res.OriginalCurrency = PricingCurrencyUSD
			res.SourceURL = entry.SourceURL
			res.SourceTitle = entry.SourceTitle
			res.Confidence = "high"
			res.Notes = note
			res.InputPrice = floatPtrIfPositive(entry.InputPerToken * factor)
			res.OutputPrice = floatPtrIfPositive(entry.OutputPerToken * factor)
			res.CacheWritePrice = floatPtrIfPositive(entry.CacheWriteToken * factor)
			res.CacheReadPrice = floatPtrIfPositive(entry.CacheReadToken * factor)
			res.LatencyMs = time.Since(start).Milliseconds()
			return res
		}
	}

	// L2: AI web search fallback (internal site account or custom OpenAI-compatible API).
	if settings.AIMode != ModelPricingLookupAIModeDisabled {
		aiRes := s.lookupViaAI(lookupCtx, settings, model, platform, currency)
		aiRes.LatencyMs = time.Since(start).Milliseconds()
		return aiRes
	}

	res.Notes = "Model not found in local or public live catalogs; enable AI lookup in settings to search official pricing pages automatically."
	res.LatencyMs = time.Since(start).Milliseconds()
	return res
}

func (s *ModelPricingLookupService) currentUSDToCNYRate(ctx context.Context) float64 {
	if s.settingService != nil {
		if policy, err := s.settingService.GetPricingCurrencySettings(ctx); err == nil && policy.USDToCNYRate > 0 {
			return policy.USDToCNYRate
		}
	}
	return DefaultPricingCurrencySettings().USDToCNYRate
}

func applyModelPricingToLookupResult(res *ModelPricingLookupResult, p *ModelPricing) {
	if res == nil || p == nil {
		return
	}
	res.InputPrice = floatPtrIfPositive(p.InputPricePerToken)
	res.OutputPrice = floatPtrIfPositive(p.OutputPricePerToken)
	cacheWrite := p.CacheCreationPricePerToken
	if p.SupportsCacheBreakdown && p.CacheCreation5mPrice > 0 {
		cacheWrite = p.CacheCreation5mPrice
	}
	res.CacheWritePrice = floatPtrIfPositive(cacheWrite)
	if p.SupportsCacheBreakdown && p.CacheCreation1hPrice > 0 {
		res.CacheWrite1hPrice = floatPtrIfPositive(p.CacheCreation1hPrice)
	}
	res.CacheReadPrice = floatPtrIfPositive(p.CacheReadPricePerToken)
	res.ImageInputPrice = floatPtrIfPositive(p.ImageInputPricePerToken)
	res.ImageOutputPrice = floatPtrIfPositive(p.ImageOutputPricePerToken)
}

func floatPtrIfPositive(v float64) *float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return nil
	}
	val := v
	return &val
}

// --- L1: Public Live Catalogs (models.dev + OpenRouter) ---

func (s *ModelPricingLookupService) lookupPublicCatalogs(ctx context.Context, settings *ModelPricingLookupSettings, model, platform string) (*publicCatalogEntry, bool) {
	catalog := s.getOrFetchPublicCatalog(ctx, settings)
	if len(catalog) == 0 {
		return nil, false
	}
	candidates := buildExactLookupKeys(model)
	expectedProvider := ""
	if platform != "" {
		if spec, ok := domain.LookupPlatform(platform); ok {
			expectedProvider = strings.ToLower(spec.LiteLLMProvider)
		}
	}
	for _, key := range candidates {
		entries := catalog[key]
		if len(entries) == 0 {
			continue
		}
		if best := pickBestCatalogEntry(entries, expectedProvider); best != nil {
			return best, true
		}
	}
	return nil, false
}

func pickBestCatalogEntry(entries []publicCatalogEntry, expectedProvider string) *publicCatalogEntry {
	if len(entries) == 0 {
		return nil
	}
	// Prefer provider match + models.dev over OpenRouter (models.dev directly tracks official prices).
	bestIdx := 0
	bestScore := -1
	for i, e := range entries {
		score := 0
		if e.Source == "models_dev" {
			score += 4
		} else {
			score += 2
		}
		if expectedProvider != "" && strings.Contains(strings.ToLower(e.Provider), expectedProvider) {
			score += 10
		}
		if e.CacheReadToken > 0 || e.CacheWriteToken > 0 {
			score += 1
		}
		if score > bestScore {
			bestScore = score
			bestIdx = i
		}
	}
	cp := entries[bestIdx]
	return &cp
}

func buildExactLookupKeys(model string) []string {
	raw := strings.ToLower(strings.TrimSpace(model))
	if raw == "" {
		return nil
	}
	out := make([]string, 0, 8)
	seen := make(map[string]bool, 8)
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	add(raw)
	// Strip single vendor prefix (e.g. "anthropic/claude-opus-4-6" or "cline-pass/kimi-k3.1-pro").
	bare := raw
	if idx := strings.LastIndex(raw, "/"); idx >= 0 && idx+1 < len(raw) {
		bare = raw[idx+1:]
		add(bare)
	}
	if strings.HasPrefix(bare, "models/") {
		bare = strings.TrimPrefix(bare, "models/")
		add(bare)
	}
	// Dot/hyphen normalization for exact version numbers (e.g. claude-opus-4-6 <-> claude-opus-4.6).
	for _, base := range []string{raw, bare} {
		add(lookupVersionDotPattern.ReplaceAllString(base, "$1.$2"))
		add(strings.ReplaceAll(base, ".", "-"))
		if stripped := lookupDateSuffixPattern.ReplaceAllString(base, ""); stripped != base {
			add(stripped)
			add(lookupVersionDotPattern.ReplaceAllString(stripped, "$1.$2"))
		}
	}
	return out
}

func (s *ModelPricingLookupService) getOrFetchPublicCatalog(ctx context.Context, settings *ModelPricingLookupSettings) map[string][]publicCatalogEntry {
	now := time.Now()
	s.publicCache.mu.RLock()
	if len(s.publicCache.entries) > 0 && now.Before(s.publicCache.expiresAt) {
		entries := s.publicCache.entries
		s.publicCache.mu.RUnlock()
		return entries
	}
	s.publicCache.mu.RUnlock()

	val, _, _ := s.publicSF.Do("public_catalog", func() (any, error) {
		client := s.buildOutboundHTTPClient(ctx, settings.ProxyID, 15*time.Second)
		merged := make(map[string][]publicCatalogEntry, 1024)
		addEntry := func(e publicCatalogEntry) {
			if e.InputPerToken <= 0 && e.OutputPerToken <= 0 {
				return
			}
			for _, key := range buildExactLookupKeys(e.ID) {
				merged[key] = append(merged[key], e)
			}
		}

		// Fetch models.dev and OpenRouter in parallel; either succeeding is useful.
		var mu sync.Mutex
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			if entries, err := s.fetchModelsDevCatalog(ctx, client); err == nil {
				mu.Lock()
				for _, e := range entries {
					addEntry(e)
				}
				mu.Unlock()
			}
		}()
		go func() {
			defer wg.Done()
			if entries, err := s.fetchOpenRouterCatalog(ctx, client); err == nil {
				mu.Lock()
				for _, e := range entries {
					addEntry(e)
				}
				mu.Unlock()
			}
		}()
		wg.Wait()

		if len(merged) > 0 {
			s.publicCache.mu.Lock()
			s.publicCache.entries = merged
			s.publicCache.expiresAt = time.Now().Add(publicCatalogCacheTTL)
			s.publicCache.mu.Unlock()
		}
		return merged, nil
	})
	if m, ok := val.(map[string][]publicCatalogEntry); ok {
		return m
	}
	return nil
}

func (s *ModelPricingLookupService) fetchModelsDevCatalog(ctx context.Context, client *http.Client) ([]publicCatalogEntry, error) {
	if strings.TrimSpace(s.modelsDevURL) == "" {
		return nil, errors.New("models.dev url empty")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.modelsDevURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Sub2API-PricingLookup/1.0")
	resp, err := client.Do(req) //nolint:gosec // G704: modelsDevURL is a fixed built-in HTTPS catalog URL (overridden only in tests) and redirects are disabled.
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("models.dev status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
	if err != nil {
		return nil, err
	}
	var providers map[string]struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Doc    string `json:"doc"`
		Models map[string]struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			Cost *struct {
				Input      float64 `json:"input"`       // USD per 1M tokens
				Output     float64 `json:"output"`      // USD per 1M tokens
				CacheRead  float64 `json:"cache_read"`  // USD per 1M tokens
				CacheWrite float64 `json:"cache_write"` // USD per 1M tokens
			} `json:"cost"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &providers); err != nil {
		return nil, err
	}
	entries := make([]publicCatalogEntry, 0, 512)
	for provKey, prov := range providers {
		provID := prov.ID
		if provID == "" {
			provID = provKey
		}
		for modelKey, m := range prov.Models {
			if m.Cost == nil {
				continue
			}
			if m.Cost.Input < 0 || m.Cost.Output < 0 || (m.Cost.Input == 0 && m.Cost.Output == 0) {
				continue
			}
			modelID := strings.TrimSpace(m.ID)
			if modelID == "" {
				modelID = modelKey
			}
			sourceURL := strings.TrimSpace(prov.Doc)
			if sourceURL == "" {
				sourceURL = "https://models.dev"
			}
			title := strings.TrimSpace(m.Name)
			if title == "" {
				title = modelID
			}
			entries = append(entries, publicCatalogEntry{
				ID:              modelID,
				Provider:        provID,
				InputPerToken:   m.Cost.Input / 1e6,
				OutputPerToken:  m.Cost.Output / 1e6,
				CacheReadToken:  math.Max(0, m.Cost.CacheRead) / 1e6,
				CacheWriteToken: math.Max(0, m.Cost.CacheWrite) / 1e6,
				Source:          "models_dev",
				SourceURL:       sourceURL,
				SourceTitle:     fmt.Sprintf("models.dev (%s / %s)", provID, title),
			})
		}
	}
	return entries, nil
}

func (s *ModelPricingLookupService) fetchOpenRouterCatalog(ctx context.Context, client *http.Client) ([]publicCatalogEntry, error) {
	if strings.TrimSpace(s.openRouterURL) == "" {
		return nil, errors.New("openrouter url empty")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.openRouterURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Sub2API-PricingLookup/1.0")
	resp, err := client.Do(req) //nolint:gosec // G704: openRouterURL is a fixed built-in HTTPS catalog URL (overridden only in tests) and redirects are disabled.
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("openrouter status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
	if err != nil {
		return nil, err
	}
	var payload struct {
		Data []struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			Pricing struct {
				Prompt          string `json:"prompt"`
				Completion      string `json:"completion"`
				InputCacheRead  string `json:"input_cache_read"`
				InputCacheWrite string `json:"input_cache_write"`
			} `json:"pricing"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	entries := make([]publicCatalogEntry, 0, len(payload.Data))
	for _, item := range payload.Data {
		id := strings.TrimSpace(item.ID)
		if id == "" || strings.HasSuffix(id, ":free") {
			continue
		}
		inPrice := parsePositivePricingFloat(item.Pricing.Prompt)
		outPrice := parsePositivePricingFloat(item.Pricing.Completion)
		if inPrice <= 0 && outPrice <= 0 {
			continue
		}
		provider := ""
		if idx := strings.Index(id, "/"); idx > 0 {
			provider = id[:idx]
		}
		entries = append(entries, publicCatalogEntry{
			ID:              id,
			Provider:        provider,
			InputPerToken:   inPrice,
			OutputPerToken:  outPrice,
			CacheReadToken:  parsePositivePricingFloat(item.Pricing.InputCacheRead),
			CacheWriteToken: parsePositivePricingFloat(item.Pricing.InputCacheWrite),
			Source:          "openrouter",
			SourceURL:       "https://openrouter.ai/models/" + id,
			SourceTitle:     fmt.Sprintf("OpenRouter (%s)", item.Name),
		})
	}
	return entries, nil
}

func parsePositivePricingFloat(raw string) float64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return 0
	}
	return v
}

func (s *ModelPricingLookupService) buildOutboundHTTPClient(ctx context.Context, proxyID *int64, timeout time.Duration) *http.Client {
	if s.httpClient != nil {
		return s.httpClient
	}
	var transport *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		transport = base.Clone()
	} else {
		transport = &http.Transport{}
	}
	if proxyID != nil && *proxyID > 0 && s.proxyRepo != nil {
		if proxy, err := s.proxyRepo.GetByID(ctx, *proxyID); err == nil && proxy != nil {
			if rawProxy := strings.TrimSpace(proxy.URL()); rawProxy != "" {
				if parsed, err := url.Parse(rawProxy); err == nil {
					transport.Proxy = http.ProxyURL(parsed)
				}
			}
		}
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}
