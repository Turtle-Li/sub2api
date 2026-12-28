package service

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const canvasDirectorWalletSetting = "canvas_director_wallet"

var (
	ErrDirectorWalletConfig      = infraerrors.BadRequest("DIRECTOR_WALLET_INVALID", "Invalid AI Director wallet configuration")
	ErrDirectorWalletChanged     = infraerrors.Conflict("DIRECTOR_WALLET_CHANGED", "AI Director wallet changed; reload before saving")
	ErrDirectorWalletUnavailable = infraerrors.New(503, "DIRECTOR_WALLET_UNAVAILABLE", "AI Director internal wallet is unavailable")
	ErrDirectorModelNotSupported = infraerrors.BadRequest("DIRECTOR_MODEL_NOT_SUPPORTED", "Model is not available for AI Director")
)

// CanvasDirectorWalletConfig configures the internal, group-free AI Director
// execution channel shared by Web Creative Canvas and CLI.
//
// PricingGroupID supplies the live billing multiplier (for example group 6
// pay-as-you-go 0.3x) so rate changes stay synchronized automatically, while
// AccountIDs selects dedicated internal OpenAI API-key accounts that do not
// need to be bound to any public/Codex group.
type CanvasDirectorWalletConfig struct {
	Enabled        bool     `json:"enabled"`
	PricingGroupID int64    `json:"pricing_group_id"`
	AccountIDs     []int64  `json:"account_ids"`
	DefaultModel   string   `json:"default_model,omitempty"`
	Models         []string `json:"models,omitempty"`
}

func DefaultCanvasDirectorWallet() CanvasDirectorWalletConfig {
	return CanvasDirectorWalletConfig{
		Enabled:    false,
		AccountIDs: []int64{},
		Models:     []string{},
	}
}

func (w *CanvasDirectorWalletConfig) UnmarshalJSON(b []byte) error {
	type raw CanvasDirectorWalletConfig
	c := raw(DefaultCanvasDirectorWallet())
	if err := json.Unmarshal(b, &c); err != nil {
		return err
	}
	*w = CanvasDirectorWalletConfig(c)
	return nil
}

func (w CanvasDirectorWalletConfig) normalized() (CanvasDirectorWalletConfig, error) {
	if w.PricingGroupID < 0 || len(w.AccountIDs) > 32 || len(w.Models) > 64 {
		return w, ErrDirectorWalletConfig
	}
	if w.Enabled && (w.PricingGroupID <= 0 || len(w.AccountIDs) == 0) {
		return w, ErrDirectorWalletConfig
	}
	ids := append([]int64{}, w.AccountIDs...)
	slices.Sort(ids)
	for i, id := range ids {
		if id <= 0 || (i > 0 && id == ids[i-1]) {
			return w, ErrDirectorWalletConfig
		}
	}
	w.AccountIDs = ids

	w.DefaultModel = strings.TrimSpace(w.DefaultModel)
	if w.DefaultModel != "" && (!mediaStudioModelID.MatchString(w.DefaultModel) || !IsDirectorWalletTextModel(w.DefaultModel)) {
		return w, ErrDirectorWalletConfig
	}

	models := make([]string, 0, len(w.Models))
	seen := make(map[string]struct{}, len(w.Models))
	for _, m := range w.Models {
		name := strings.TrimSpace(m)
		if name == "" {
			continue
		}
		if !mediaStudioModelID.MatchString(name) || !IsDirectorWalletTextModel(name) {
			return w, ErrDirectorWalletConfig
		}
		key := strings.ToLower(name)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		models = append(models, name)
	}
	if w.DefaultModel != "" && len(models) > 0 {
		if _, ok := seen[strings.ToLower(w.DefaultModel)]; !ok {
			return w, ErrDirectorWalletConfig
		}
	}
	w.Models = models
	return w, nil
}

func (s *SettingService) canvasDirectorWallet(ctx context.Context) (CanvasDirectorWalletConfig, string, error) {
	w := DefaultCanvasDirectorWallet()
	if s == nil || s.settingRepo == nil {
		return w, "", nil
	}
	raw, err := s.settingRepo.GetValue(ctx, canvasDirectorWalletSetting)
	if errors.Is(err, ErrSettingNotFound) {
		return w, "", nil
	}
	if err != nil {
		return w, "", err
	}
	if err = json.Unmarshal([]byte(raw), &w); err != nil {
		return w, "", err
	}
	w, err = w.normalized()
	return w, raw, err
}

func (s *SettingService) CanvasDirectorWalletConfig(ctx context.Context) (CanvasDirectorWalletConfig, error) {
	w, _, err := s.canvasDirectorWallet(ctx)
	return w, err
}

func (s *SettingService) SetCanvasDirectorWalletConfig(ctx context.Context, expected, w CanvasDirectorWalletConfig) (CanvasDirectorWalletConfig, error) {
	w, err := w.normalized()
	if err != nil {
		return w, err
	}
	expected, err = expected.normalized()
	if err != nil {
		return w, err
	}
	current, raw, err := s.canvasDirectorWallet(ctx)
	if err != nil {
		return w, err
	}
	if !reflect.DeepEqual(expected, current) {
		return w, ErrDirectorWalletChanged
	}
	repo, ok := s.settingRepo.(interface {
		CompareAndSet(context.Context, string, string, string) (bool, error)
	})
	if !ok {
		return w, ErrDirectorWalletUnavailable
	}
	b, err := json.Marshal(w)
	if err != nil {
		return w, err
	}
	ok, err = repo.CompareAndSet(ctx, canvasDirectorWalletSetting, raw, string(b))
	if err == nil && !ok {
		err = ErrDirectorWalletChanged
	}
	return w, err
}

// CanvasDirectorWalletModel describes a resolved text model exposed by the
// internal AI Director wallet with live pricing synchronized from PricingGroupID.
type CanvasDirectorWalletModel struct {
	ID                    string   `json:"id"`
	Label                 string   `json:"label"`
	Provider              string   `json:"provider"`
	Recommended           bool     `json:"recommended,omitempty"`
	Tags                  []string `json:"tags,omitempty"`
	BestFor               string   `json:"best_for,omitempty"`
	InputPricePer1M       float64  `json:"input_price_per_1m"`
	CachedInputPricePer1M float64  `json:"cached_input_price_per_1m"`
	OutputPricePer1M      float64  `json:"output_price_per_1m"`
	BaseInputPrice        float64  `json:"base_input_price,omitempty"`
	BaseCachedInputPrice  float64  `json:"base_cached_input_price,omitempty"`
	BaseOutputPrice       float64  `json:"base_output_price,omitempty"`
	Currency              string   `json:"currency"`
	SupportsThinking      bool     `json:"supports_thinking"`
}

// CanvasDirectorResolvedWallet is the live runtime view of the internal AI
// Director channel after resolving PricingGroupID, user rate overrides, healthy
// API-key accounts, and ranked models.
type CanvasDirectorResolvedWallet struct {
	Config                  CanvasDirectorWalletConfig
	PricingGroup            *Group
	EffectiveRateMultiplier float64
	Currency                string
	DisplayUSDRate          float64
	Accounts                []*Account
	DefaultModel            string
	Models                  []CanvasDirectorWalletModel
}

// CanvasDirectorQuote is a zero-cost preflight quote for CLI / Web AI Director.
type CanvasDirectorQuote struct {
	Model                    string  `json:"model"`
	Mode                     string  `json:"mode"`
	RateMultiplier           float64 `json:"rate_multiplier"`
	EstimatedInputTokens     int     `json:"estimated_input_tokens"`
	EstimatedMinOutputTokens int     `json:"estimated_min_output_tokens"`
	EstimatedMaxOutputTokens int     `json:"estimated_max_output_tokens"`
	EstimatedMinCost         float64 `json:"estimated_min_cost"`
	EstimatedMaxCost         float64 `json:"estimated_max_cost"`
	Currency                 string  `json:"currency"`
	FundingSource            string  `json:"funding_source"`
	BonusBalanceAllowed      bool    `json:"bonus_balance_allowed"`
	DryRun                   bool    `json:"dry_run"`
}

// IsDirectorWalletTextModel reports whether a model ID from an OpenAI API-key
// account mapping is a clean general-purpose text model eligible for AI Director.
func IsDirectorWalletTextModel(raw string) bool {
	name := strings.ToLower(strings.TrimSpace(raw))
	if name == "" {
		return false
	}
	if strings.Contains(name, "*") ||
		strings.HasPrefix(name, "gpt-image") ||
		strings.HasPrefix(name, "dall-e") ||
		strings.HasPrefix(name, "sora") ||
		strings.HasPrefix(name, "tts-") ||
		strings.HasSuffix(name, "-tts") ||
		strings.Contains(name, "-tts-") ||
		strings.HasPrefix(name, "whisper") ||
		strings.Contains(name, "transcribe") ||
		strings.Contains(name, "realtime") ||
		strings.HasPrefix(name, "gpt-live") ||
		strings.HasPrefix(name, "gpt-audio") ||
		strings.Contains(name, "-audio-") ||
		strings.HasSuffix(name, "-audio") ||
		strings.HasPrefix(name, "text-embedding") ||
		strings.Contains(name, "embedding") ||
		strings.Contains(name, "moderation") ||
		strings.Contains(name, "healthcare") ||
		strings.Contains(name, "codex") ||
		strings.Contains(name, "computer-use") ||
		strings.HasSuffix(name, "-search-api") ||
		strings.Contains(name, "-search-api-") ||
		name == "chat-latest" ||
		name == "gpt-reserve" {
		return false
	}
	return !isCanvasDirectorNoiseModel(normalizeCanvasDirectorModelName(name))
}

func directorModelProfile(id string) (label, bestFor string, tags []string, supportsThinking bool) {
	norm := strings.ToLower(strings.TrimSpace(id))
	label = id
	supportsThinking = strings.HasPrefix(norm, "gpt-6") || strings.HasPrefix(norm, "gpt-5") || strings.HasPrefix(norm, "o3") || strings.HasPrefix(norm, "o4")
	switch {
	case strings.Contains(norm, "astra"):
		bestFor = "复杂叙事分镜、长片结构规划与多角色连贯编排（旗舰推理）"
		tags = []string{"旗舰", "强叙事", "长分镜"}
	case strings.Contains(norm, "sol"):
		bestFor = "综合分镜策划、运镜改写与画布诊断（质量与速度均衡）"
		tags = []string{"均衡主力", "高性价比", "分镜推荐"}
	case strings.Contains(norm, "terra"):
		bestFor = "视觉构图理解、画面细节扩写与风格统一"
		tags = []string{"视觉擅长", "扩写优化"}
	case strings.Contains(norm, "luna") || strings.Contains(norm, "mini") || strings.Contains(norm, "nano"):
		bestFor = "快速提示词润色、轻量修改与高频低成本草稿"
		tags = []string{"极速", "低成本"}
	case strings.HasPrefix(norm, "gpt-5.5"):
		bestFor = "深度电影感分镜脚本与精细提示词创作"
		tags = []string{"高质量", "电影叙事"}
	case strings.HasPrefix(norm, "gpt-5.4"):
		bestFor = "稳定通用分镜规划、提示词扩写与创作顾问"
		tags = []string{"通用稳定", "高缓存命中"}
	default:
		bestFor = "通用分镜脚本、提示词优化与画布创作辅助"
		tags = []string{"通用文本"}
	}
	return label, bestFor, tags, supportsThinking
}

// ValidateDirectorWalletConfig checks that PricingGroupID and AccountIDs are
// valid for the internal AI Director wallet (accounts may be completely
// unbound from any public group).
func (s *OpenAIGatewayService) ValidateDirectorWalletConfig(
	ctx context.Context,
	keys *APIKeyService,
	w CanvasDirectorWalletConfig,
) (*Group, []*Account, error) {
	if s == nil || s.accountRepo == nil || keys == nil || keys.groupRepo == nil {
		return nil, nil, ErrDirectorWalletUnavailable
	}
	w, err := w.normalized()
	if err != nil {
		return nil, nil, err
	}
	if w.PricingGroupID <= 0 {
		if w.Enabled {
			return nil, nil, ErrDirectorWalletConfig
		}
		return nil, nil, nil
	}
	g, err := keys.groupRepo.GetByID(ctx, w.PricingGroupID)
	if err != nil {
		if errors.Is(err, ErrGroupNotFound) {
			return nil, nil, ErrDirectorWalletConfig
		}
		return nil, nil, err
	}
	if g == nil || !g.IsActive() || g.SubscriptionType != SubscriptionTypeStandard {
		return nil, nil, ErrDirectorWalletConfig
	}
	if len(w.AccountIDs) == 0 {
		if w.Enabled {
			return nil, nil, ErrDirectorWalletConfig
		}
		return g, nil, nil
	}
	accounts, err := s.accountRepo.GetByIDs(ctx, w.AccountIDs)
	if err != nil {
		return nil, nil, err
	}
	if len(accounts) != len(w.AccountIDs) {
		return nil, nil, ErrDirectorWalletConfig
	}
	valid := make([]*Account, 0, len(accounts))
	for _, a := range accounts {
		if a == nil || a.Platform != PlatformOpenAI || a.Type != AccountTypeAPIKey || a.IsPaidFallback() {
			return nil, nil, ErrDirectorWalletConfig
		}
		valid = append(valid, a)
	}
	slices.SortFunc(valid, func(a, b *Account) int {
		if c := cmp.Compare(a.Priority, b.Priority); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return g, valid, nil
}

// ResolveDirectorWallet resolves live pricing group rate, schedulable internal
// API-key accounts, ranked text models, and automatic newest default model.
func (s *OpenAIGatewayService) ResolveDirectorWallet(
	ctx context.Context,
	keys *APIKeyService,
	w CanvasDirectorWalletConfig,
	user *User,
) (*CanvasDirectorResolvedWallet, error) {
	if !w.Enabled {
		return nil, ErrDirectorWalletUnavailable
	}
	g, accounts, err := s.ValidateDirectorWalletConfig(ctx, keys, w)
	if err != nil {
		return nil, err
	}
	if g == nil {
		return nil, ErrDirectorWalletUnavailable
	}
	healthy := make([]*Account, 0, len(accounts))
	for _, a := range accounts {
		if a != nil && a.IsSchedulable() {
			healthy = append(healthy, a)
		}
	}
	if len(healthy) == 0 {
		return nil, ErrDirectorWalletUnavailable
	}

	effectiveRate := g.RateMultiplier
	if effectiveRate <= 0 {
		effectiveRate = 1.0
	}
	if user != nil && user.ID > 0 && keys != nil {
		if userRates, rErr := keys.GetUserGroupRates(ctx, user.ID); rErr == nil {
			if customRate, ok := userRates[g.ID]; ok && customRate > 0 {
				effectiveRate = customRate
			}
		}
	}

	currency := "USD"
	usdToCurrency := 1.0
	if s.billingService != nil {
		policy := s.billingService.currentCurrencyPolicy()
		if policy.SettlementCurrency == PricingCurrencyCNY && policy.USDToCNYRate > 0 {
			currency = PricingCurrencyCNY
			usdToCurrency = policy.USDToCNYRate
		}
	}

	// Collect unique models supported by at least one healthy account in the pool.
	discovered := make([]string, 0, 16)
	seen := make(map[string]struct{}, 16)
	explicitSet := make(map[string]string, len(w.Models))
	for _, m := range w.Models {
		explicitSet[strings.ToLower(m)] = m
	}

	addCandidate := func(modelID string) {
		trimmed := strings.TrimSpace(modelID)
		if trimmed == "" {
			return
		}
		key := strings.ToLower(trimmed)
		if _, dup := seen[key]; dup {
			return
		}
		if len(explicitSet) > 0 {
			canonical, ok := explicitSet[key]
			if !ok {
				return
			}
			trimmed = canonical
		} else if !IsDirectorWalletTextModel(trimmed) {
			return
		}
		seen[key] = struct{}{}
		discovered = append(discovered, trimmed)
	}

	for _, a := range healthy {
		mapping := a.GetModelMapping()
		if len(mapping) == 0 {
			for _, m := range w.Models {
				addCandidate(m)
			}
			continue
		}
		for k := range mapping {
			addCandidate(k)
		}
	}
	// If explicit models were configured and some accounts have empty mappings,
	// ensure configured models supported by any healthy account are included.
	if len(explicitSet) > 0 {
		for _, m := range w.Models {
			for _, a := range healthy {
				if a.IsModelSupported(m) {
					addCandidate(m)
					break
				}
			}
		}
	}
	if len(discovered) == 0 {
		return nil, ErrDirectorWalletUnavailable
	}

	// Fold dated/preview aliases when clean base models exist in the pool,
	// then rank newest generation flagship models first.
	presentBase := make(map[string]struct{}, len(discovered))
	for _, raw := range discovered {
		if norm := normalizeCanvasDirectorModelName(raw); norm != "" {
			presentBase[norm] = struct{}{}
		}
	}
	type rankedModel struct {
		id   string
		info canvasDirectorModelInfo
	}
	ranked := make([]rankedModel, 0, len(discovered))
	for _, raw := range discovered {
		norm := normalizeCanvasDirectorModelName(raw)
		if len(explicitSet) == 0 && hasCleanerCanvasDirectorSibling(norm, presentBase) {
			continue
		}
		ranked = append(ranked, rankedModel{
			id:   raw,
			info: parseCanvasDirectorModelInfo(raw, PlatformOpenAI),
		})
	}
	if len(ranked) == 0 {
		for _, raw := range discovered {
			ranked = append(ranked, rankedModel{
				id:   raw,
				info: parseCanvasDirectorModelInfo(raw, PlatformOpenAI),
			})
		}
	}
	slices.SortFunc(ranked, func(a, b rankedModel) int {
		if c := cmp.Compare(a.info.familyPriority, b.info.familyPriority); c != 0 {
			return c
		}
		if c := compareCanvasDirectorGenerationDesc(a.info.generation, b.info.generation); c != 0 {
			return c
		}
		if c := cmp.Compare(a.info.variantRank, b.info.variantRank); c != 0 {
			return c
		}
		return strings.Compare(a.info.normalized, b.info.normalized)
	})

	defaultModel := ranked[0].id
	if w.DefaultModel != "" {
		for _, rm := range ranked {
			if strings.EqualFold(rm.id, w.DefaultModel) {
				defaultModel = rm.id
				break
			}
		}
	}

	models := make([]CanvasDirectorWalletModel, 0, len(ranked))
	for _, rm := range ranked {
		label, bestFor, tags, supportsThinking := directorModelProfile(rm.id)
		var in1M, cache1M, out1M float64
		var baseIn, baseCache, baseOut float64
		if s.billingService != nil {
			if pricing, pErr := s.billingService.GetModelPricing(rm.id); pErr == nil && pricing != nil {
				baseIn = pricing.InputPricePerToken
				cacheRate := pricing.CacheReadPricePerToken
				if cacheRate <= 0 {
					cacheRate = pricing.InputPricePerToken * 0.1
				}
				baseCache = cacheRate
				baseOut = pricing.OutputPricePerToken
				in1M = roundDirectorPrice(pricing.InputPricePerToken * 1e6 * effectiveRate * usdToCurrency)
				cache1M = roundDirectorPrice(cacheRate * 1e6 * effectiveRate * usdToCurrency)
				out1M = roundDirectorPrice(pricing.OutputPricePerToken * 1e6 * effectiveRate * usdToCurrency)
			}
		}
		models = append(models, CanvasDirectorWalletModel{
			ID:                    rm.id,
			Label:                 label,
			Provider:              PlatformOpenAI,
			Recommended:           strings.EqualFold(rm.id, defaultModel),
			Tags:                  tags,
			BestFor:               bestFor,
			InputPricePer1M:       in1M,
			CachedInputPricePer1M: cache1M,
			OutputPricePer1M:      out1M,
			BaseInputPrice:        baseIn,
			BaseCachedInputPrice:  baseCache,
			BaseOutputPrice:       baseOut,
			Currency:              currency,
			SupportsThinking:      supportsThinking,
		})
	}

	return &CanvasDirectorResolvedWallet{
		Config:                  w,
		PricingGroup:            g,
		EffectiveRateMultiplier: effectiveRate,
		Currency:                currency,
		DisplayUSDRate:          usdToCurrency,
		Accounts:                healthy,
		DefaultModel:            defaultModel,
		Models:                  models,
	}, nil
}

func roundDirectorPrice(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return 0
	}
	return math.Round(v*1e4) / 1e4
}

// FindModel returns the canonical model entry when supported by this resolved wallet.
func (w *CanvasDirectorResolvedWallet) FindModel(requested string) (CanvasDirectorWalletModel, bool) {
	if w == nil || len(w.Models) == 0 {
		return CanvasDirectorWalletModel{}, false
	}
	target := strings.TrimSpace(requested)
	if target == "" {
		target = w.DefaultModel
	}
	for _, m := range w.Models {
		if strings.EqualFold(m.ID, target) {
			return m, true
		}
	}
	return CanvasDirectorWalletModel{}, false
}

// AccountsForModel filters the healthy internal pool to accounts supporting model.
func (w *CanvasDirectorResolvedWallet) AccountsForModel(model string) []*Account {
	if w == nil || len(w.Accounts) == 0 {
		return nil
	}
	out := make([]*Account, 0, len(w.Accounts))
	for _, a := range w.Accounts {
		if a != nil && a.IsSchedulable() && a.IsModelSupported(model) {
			out = append(out, a)
		}
	}
	return out
}

// EstimateDirectorQuote produces a conservative zero-cost preflight quote using
// the live synchronized rate multiplier from PricingGroupID.
func (s *OpenAIGatewayService) EstimateDirectorQuote(
	wallet *CanvasDirectorResolvedWallet,
	modelID, mode, systemPrompt, userPrompt string,
	maxOutputTokens int,
) (CanvasDirectorQuote, error) {
	if wallet == nil {
		return CanvasDirectorQuote{}, ErrDirectorWalletUnavailable
	}
	m, ok := wallet.FindModel(modelID)
	if !ok {
		return CanvasDirectorQuote{}, ErrDirectorModelNotSupported
	}
	if maxOutputTokens <= 0 {
		maxOutputTokens = DirectorMaxOutputTokensForMode(mode)
	}
	// Conservative token estimate (~1.5 runes per token for mixed CJK/English).
	runes := utf8.RuneCountInString(systemPrompt) + utf8.RuneCountInString(userPrompt)
	estIn := int(math.Ceil(float64(runes)/1.5)) + 128
	if estIn < 256 {
		estIn = 256
	}
	estMinOut := min(maxOutputTokens, 600)
	if mode == CanvasDirectorModeOptimize {
		estMinOut = min(maxOutputTokens, 250)
	}
	minCost := (float64(estIn)/1e6)*m.CachedInputPricePer1M + (float64(estMinOut)/1e6)*m.OutputPricePer1M
	maxCost := (float64(estIn)/1e6)*m.InputPricePer1M + (float64(maxOutputTokens)/1e6)*m.OutputPricePer1M
	minCost = math.Round(minCost*1e6) / 1e6
	maxCost = math.Round(maxCost*1e6) / 1e6
	if maxCost < minCost {
		maxCost = minCost
	}
	return CanvasDirectorQuote{
		Model:                    m.ID,
		Mode:                     mode,
		RateMultiplier:           wallet.EffectiveRateMultiplier,
		EstimatedInputTokens:     estIn,
		EstimatedMinOutputTokens: estMinOut,
		EstimatedMaxOutputTokens: maxOutputTokens,
		EstimatedMinCost:         minCost,
		EstimatedMaxCost:         maxCost,
		Currency:                 wallet.Currency,
		FundingSource:            "permanent_balance_only",
		BonusBalanceAllowed:      false,
		DryRun:                   true,
	}, nil
}

// ListDirectorWalletCandidateAccounts returns all active OpenAI API-key accounts
// (including accounts not bound to any public group) so administrators can
// select internal AI Director accounts without creating public groups.
func (s *OpenAIGatewayService) ListDirectorWalletCandidateAccounts(ctx context.Context) ([]Account, error) {
	if s == nil || s.accountRepo == nil {
		return nil, ErrDirectorWalletUnavailable
	}
	accounts, err := s.accountRepo.ListSchedulableByPlatform(ctx, PlatformOpenAI)
	if err != nil {
		return nil, fmt.Errorf("list openai accounts for director wallet: %w", err)
	}
	out := make([]Account, 0, len(accounts))
	for _, a := range accounts {
		if a.Type == AccountTypeAPIKey && !a.IsPaidFallback() {
			out = append(out, a)
		}
	}
	slices.SortFunc(out, func(a, b Account) int {
		if c := cmp.Compare(a.Priority, b.Priority); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return out, nil
}
