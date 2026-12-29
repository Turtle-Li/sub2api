package service

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/gemini"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
)

// Platform-level keyless Web Playground direct channel identifiers.
// Today only OpenAI GPT (API key) and Google Gemini (API key) are exposed;
// PlaygroundDirectChannelAnthropic is reserved for a future Claude Web
// (Sonnet-only) channel without changing frontend/backend contracts.
const (
	PlaygroundDirectChannelOpenAI    = "openai"
	PlaygroundDirectChannelGemini    = "gemini"
	PlaygroundDirectChannelAnthropic = "anthropic"
)

// PlaygroundDirectChannelModelFilter optionally restricts which models are
// exposed by a platform direct channel (for example, a future Claude Web
// channel limited to Sonnet models).
type PlaygroundDirectChannelModelFilter func(modelID string) bool

// PlaygroundDirectChannelResolved describes a live, schedulable platform-level
// API-key direct channel for Web Playground (keyless, permanent-balance-only).
type PlaygroundDirectChannelResolved struct {
	ChannelID               string
	Platform                string
	Name                    string
	Description             string
	PricingGroup            *Group
	EffectiveRateMultiplier float64
	Currency                string
	DisplayUSDRate          float64
	Accounts                []*Account
	DefaultModel            string
	Models                  []CanvasDirectorWalletModel
	PlazaModelsByLower      map[string]PlazaModel
}

// FindModel returns the canonical model entry when supported by this direct channel.
func (ch *PlaygroundDirectChannelResolved) FindModel(requested string) (CanvasDirectorWalletModel, bool) {
	if ch == nil || len(ch.Models) == 0 {
		return CanvasDirectorWalletModel{}, false
	}
	target := strings.TrimPrefix(strings.TrimSpace(requested), "models/")
	if target == "" {
		target = ch.DefaultModel
	}
	for _, m := range ch.Models {
		if strings.EqualFold(m.ID, target) {
			return m, true
		}
	}
	return CanvasDirectorWalletModel{}, false
}

// AccountsForModel filters the healthy API-key pool to accounts supporting model.
func (ch *PlaygroundDirectChannelResolved) AccountsForModel(model string) []*Account {
	if ch == nil || len(ch.Accounts) == 0 {
		return nil
	}
	out := make([]*Account, 0, len(ch.Accounts))
	for _, a := range ch.Accounts {
		if a != nil && a.IsSchedulable() && a.IsModelSupported(model) {
			out = append(out, a)
		}
	}
	return out
}

// ToDirectorWallet adapts a resolved OpenAI direct channel to the shared
// CanvasDirectorResolvedWallet execution view.
func (ch *PlaygroundDirectChannelResolved) ToDirectorWallet() *CanvasDirectorResolvedWallet {
	if ch == nil {
		return nil
	}
	return &CanvasDirectorResolvedWallet{
		PricingGroup:            ch.PricingGroup,
		EffectiveRateMultiplier: ch.EffectiveRateMultiplier,
		Currency:                ch.Currency,
		DisplayUSDRate:          ch.DisplayUSDRate,
		Accounts:                ch.Accounts,
		DefaultModel:            ch.DefaultModel,
		Models:                  ch.Models,
	}
}

func resolveDirectEffectiveRate(ctx context.Context, keys *APIKeyService, g *Group, user *User) float64 {
	effectiveRate := 1.0
	if g != nil && g.RateMultiplier > 0 {
		effectiveRate = g.RateMultiplier
	}
	if user != nil && user.ID > 0 && keys != nil && g != nil {
		if userRates, err := keys.GetUserGroupRates(ctx, user.ID); err == nil {
			if customRate, ok := userRates[g.ID]; ok && customRate > 0 {
				effectiveRate = customRate
			}
		}
	}
	return effectiveRate
}

func resolveDirectDisplayCurrency(billing *BillingService, g *Group) (string, float64) {
	if billing != nil && g != nil {
		policy := billing.currentCurrencyPolicy()
		currency, usdRate := plazaDisplayCurrency(policy, g)
		if currency == "" {
			currency = PricingCurrencyUSD
		}
		if usdRate <= 0 {
			usdRate = 1.0
		}
		return currency, usdRate
	}
	return PricingCurrencyUSD, 1.0
}

func selectDirectPricingGroup(ctx context.Context, cfg *config.Config, keys *APIKeyService, platform string) (*Group, error) {
	if keys == nil {
		return nil, ErrDirectorWalletUnavailable
	}
	groups, err := keys.ListDirectorPricingGroups(ctx)
	if err != nil {
		return nil, err
	}
	candidates := make([]Group, 0, len(groups))
	for _, g := range groups {
		if !g.IsActive() || g.SubscriptionType != SubscriptionTypeStandard {
			continue
		}
		if g.Platform != platform {
			continue
		}
		if IsPlaygroundGroupBlocked(cfg, &g) {
			continue
		}
		candidates = append(candidates, g)
	}
	if len(candidates) == 0 {
		return nil, ErrDirectorWalletUnavailable
	}
	slices.SortFunc(candidates, func(a, b Group) int {
		// Prefer public (non-exclusive) standard pay-as-you-go groups first.
		if a.IsExclusive != b.IsExclusive {
			if !a.IsExclusive {
				return -1
			}
			return 1
		}
		if c := cmp.Compare(a.SortOrder, b.SortOrder); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	picked := candidates[0]
	return &picked, nil
}

func lookupPlazaModelsForGroup(ctx context.Context, plaza *ModelPlazaService, groupID int64, platform string) ([]PlazaModel, map[string]PlazaModel) {
	if plaza == nil || groupID <= 0 {
		return nil, nil
	}
	groups, err := plaza.ListGroups(ctx)
	if err != nil {
		return nil, nil
	}
	for _, pg := range groups {
		if pg.ID != groupID {
			continue
		}
		list := make([]PlazaModel, 0, len(pg.Models))
		byLower := make(map[string]PlazaModel, len(pg.Models))
		for _, m := range pg.Models {
			if m.Platform != "" && m.Platform != platform {
				continue
			}
			name := strings.TrimPrefix(strings.TrimSpace(m.Name), "models/")
			if name == "" {
				continue
			}
			m.Name = name
			if m.Platform == "" {
				m.Platform = platform
			}
			list = append(list, m)
			byLower[strings.ToLower(name)] = m
		}
		return list, byLower
	}
	return nil, nil
}

func foldAndRankDirectModels(platform string, rawNames []string) []string {
	if len(rawNames) == 0 {
		return nil
	}
	presentBase := make(map[string]struct{}, len(rawNames))
	for _, raw := range rawNames {
		if norm := normalizeCanvasDirectorModelName(raw); norm != "" {
			presentBase[norm] = struct{}{}
		}
	}
	folded := make([]string, 0, len(rawNames))
	for _, raw := range rawNames {
		norm := normalizeCanvasDirectorModelName(raw)
		if hasCleanerCanvasDirectorSibling(norm, presentBase) {
			continue
		}
		folded = append(folded, raw)
	}
	if len(folded) == 0 {
		folded = append(folded, rawNames...)
	}
	order := SortPlaygroundModelsLatestFirst(platform, folded)
	sorted := make([]string, len(order))
	for i, idx := range order {
		sorted[i] = folded[idx]
	}
	return sorted
}

func geminiDirectModelProfile(id string) (label, bestFor string, tags []string, supportsThinking bool) {
	norm := strings.ToLower(strings.TrimSpace(id))
	label = id
	thinkingMode, _ := PlaygroundGeminiThinkingSpec(id)
	supportsThinking = thinkingMode != "none"
	switch {
	case strings.Contains(norm, "neon"):
		bestFor = "最新旗舰多模态理解、前端原型构建与复杂推理"
		tags = []string{"旗舰", "最新一代"}
	case strings.Contains(norm, "carbon"):
		bestFor = "深度推理与高质量结构化创作"
		tags = []string{"强推理", "高质量"}
	case strings.Contains(norm, "argon"):
		bestFor = "新一代极速响应与高性价比日常试跑"
		tags = []string{"极速", "高性价比"}
	case strings.Contains(norm, "pro"):
		bestFor = "长上下文分析、方案拆解与稳健输出"
		tags = []string{"长上下文", "主力"}
	case strings.Contains(norm, "flash-lite"):
		bestFor = "超低延迟轻量润色与高频批量验证"
		tags = []string{"极速", "低成本"}
	case strings.Contains(norm, "flash"):
		bestFor = "快速原型迭代、文案生成与均衡性价比"
		tags = []string{"快速", "高性价比"}
	default:
		bestFor = "Google Gemini 原生文本与结构化生成"
		tags = []string{"Gemini"}
	}
	return label, bestFor, tags, supportsThinking
}

func buildDirectWalletModels(
	platform string,
	orderedNames []string,
	defaultModel string,
	effectiveRate float64,
	currency string,
	usdToCurrency float64,
	billing *BillingService,
	pricingGroup *Group,
	plazaByLower map[string]PlazaModel,
) []CanvasDirectorWalletModel {
	models := make([]CanvasDirectorWalletModel, 0, len(orderedNames))
	for _, id := range orderedNames {
		var label, bestFor string
		var tags []string
		var supportsThinking bool
		if platform == PlatformGemini {
			label, bestFor, tags, supportsThinking = geminiDirectModelProfile(id)
		} else {
			label, bestFor, tags, supportsThinking = directorModelProfile(id)
		}

		var baseIn, baseCache, baseOut float64
		if pm, ok := plazaByLower[strings.ToLower(id)]; ok && pm.Pricing != nil {
			if pm.Pricing.InputPrice != nil {
				baseIn = *pm.Pricing.InputPrice
			}
			if pm.Pricing.OutputPrice != nil {
				baseOut = *pm.Pricing.OutputPrice
			}
			if pm.Pricing.CacheReadPrice != nil {
				baseCache = *pm.Pricing.CacheReadPrice
			}
		}
		if baseIn <= 0 && baseOut <= 0 && pricingGroup != nil {
			if gp := matchGroupModelPricing(pricingGroup, id); gp != nil {
				if gp.InputPrice != nil {
					baseIn = *gp.InputPrice
				}
				if gp.OutputPrice != nil {
					baseOut = *gp.OutputPrice
				}
				if gp.CacheReadPrice != nil {
					baseCache = *gp.CacheReadPrice
				}
			}
		}
		if baseIn <= 0 && baseOut <= 0 && billing != nil {
			if pricing, err := billing.GetModelPricing(id); err == nil && pricing != nil {
				baseIn = pricing.InputPricePerToken
				baseOut = pricing.OutputPricePerToken
				baseCache = pricing.CacheReadPricePerToken
			}
		}
		if baseCache <= 0 && baseIn > 0 {
			baseCache = baseIn * 0.1
		}

		models = append(models, CanvasDirectorWalletModel{
			ID:                    id,
			Label:                 label,
			Provider:              platform,
			Recommended:           strings.EqualFold(id, defaultModel),
			Tags:                  tags,
			BestFor:               bestFor,
			InputPricePer1M:       roundDirectorPrice(baseIn * 1e6 * effectiveRate * usdToCurrency),
			CachedInputPricePer1M: roundDirectorPrice(baseCache * 1e6 * effectiveRate * usdToCurrency),
			OutputPricePer1M:      roundDirectorPrice(baseOut * 1e6 * effectiveRate * usdToCurrency),
			BaseInputPrice:        baseIn,
			BaseCachedInputPrice:  baseCache,
			BaseOutputPrice:       baseOut,
			Currency:              currency,
			SupportsThinking:      supportsThinking,
		})
	}
	return models
}

// ResolvePlaygroundOpenAIDirectChannel resolves the platform-level OpenAI GPT
// API-key direct channel for Web Playground.
//
// Resolution order:
//  1. Admin-configured CanvasDirectorWallet (when enabled and healthy), reusing
//     the dedicated $200 promotional OpenAI API-key pool and synced pricing group.
//  2. Automatic discovery over schedulable PlatformOpenAI + AccountTypeAPIKey
//     (non-paid-fallback) accounts paired with an active standard OpenAI pricing
//     group. Codex OAuth subscription accounts are strictly excluded.
func (s *OpenAIGatewayService) ResolvePlaygroundOpenAIDirectChannel(
	ctx context.Context,
	keys *APIKeyService,
	plaza *ModelPlazaService,
	wCfg CanvasDirectorWalletConfig,
	user *User,
) (*PlaygroundDirectChannelResolved, error) {
	if s == nil || s.accountRepo == nil || keys == nil {
		return nil, ErrDirectorWalletUnavailable
	}

	if wCfg.Enabled {
		if wallet, err := s.ResolveDirectorWallet(ctx, keys, wCfg, user); err == nil && wallet != nil && len(wallet.Models) > 0 {
			_, plazaByLower := lookupPlazaModelsForGroup(ctx, plaza, wallet.PricingGroup.ID, PlatformOpenAI)
			currency, usdRate := resolveDirectDisplayCurrency(s.billingService, wallet.PricingGroup)
			return &PlaygroundDirectChannelResolved{
				ChannelID:               PlaygroundDirectChannelOpenAI,
				Platform:                PlatformOpenAI,
				Name:                    "OpenAI GPT",
				Description:             "OpenAI API Key 网页直连 · 仅扣永久余额",
				PricingGroup:            wallet.PricingGroup,
				EffectiveRateMultiplier: wallet.EffectiveRateMultiplier,
				Currency:                currency,
				DisplayUSDRate:          usdRate,
				Accounts:                wallet.Accounts,
				DefaultModel:            wallet.DefaultModel,
				Models:                  wallet.Models,
				PlazaModelsByLower:      plazaByLower,
			}, nil
		}
	}

	pricingGroup, err := selectDirectPricingGroup(ctx, s.cfg, keys, PlatformOpenAI)
	if err != nil {
		return nil, err
	}
	allAccounts, err := s.accountRepo.ListSchedulableByPlatform(ctx, PlatformOpenAI)
	if err != nil {
		return nil, err
	}
	healthy := make([]*Account, 0, len(allAccounts))
	hasWildcardAccount := false
	for i := range allAccounts {
		a := allAccounts[i]
		// Strictly API-key accounts only — never Codex OAuth subscription accounts.
		if a.Type != AccountTypeAPIKey || a.IsPaidFallback() || !a.IsSchedulable() {
			continue
		}
		acc := a
		healthy = append(healthy, &acc)
		if len(acc.GetModelMapping()) == 0 {
			hasWildcardAccount = true
		}
	}
	if len(healthy) == 0 {
		return nil, ErrDirectorWalletUnavailable
	}
	slices.SortFunc(healthy, func(a, b *Account) int {
		if c := cmp.Compare(a.Priority, b.Priority); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})

	plazaModels, plazaByLower := lookupPlazaModelsForGroup(ctx, plaza, pricingGroup.ID, PlatformOpenAI)

	discovered := make([]string, 0, 16)
	seen := make(map[string]struct{}, 16)
	addCandidate := func(raw string) {
		name := strings.TrimSpace(raw)
		if name == "" {
			return
		}
		key := strings.ToLower(name)
		if _, dup := seen[key]; dup {
			return
		}
		if !IsDirectorWalletTextModel(name) || !pricingGroup.ModelAllowlist.Allows(name) {
			return
		}
		supported := false
		for _, a := range healthy {
			if a.IsModelSupported(name) {
				supported = true
				break
			}
		}
		if !supported {
			return
		}
		seen[key] = struct{}{}
		discovered = append(discovered, name)
	}

	for _, a := range healthy {
		for k := range a.GetModelMapping() {
			addCandidate(k)
		}
	}
	if hasWildcardAccount || len(discovered) == 0 {
		for _, pm := range plazaModels {
			addCandidate(pm.Name)
		}
		if pricingGroup.ModelAllowlistEnabled() {
			for _, m := range pricingGroup.ModelAllowlist.Models {
				addCandidate(m)
			}
		}
		for _, m := range openai.DefaultModels {
			addCandidate(m.ID)
		}
	}
	if len(discovered) == 0 {
		return nil, ErrDirectorWalletUnavailable
	}

	ordered := foldAndRankDirectModels(PlatformOpenAI, discovered)
	defaultModel := ordered[0]
	effectiveRate := resolveDirectEffectiveRate(ctx, keys, pricingGroup, user)
	currency, usdRate := resolveDirectDisplayCurrency(s.billingService, pricingGroup)
	models := buildDirectWalletModels(
		PlatformOpenAI,
		ordered,
		defaultModel,
		effectiveRate,
		currency,
		usdRate,
		s.billingService,
		pricingGroup,
		plazaByLower,
	)

	return &PlaygroundDirectChannelResolved{
		ChannelID:               PlaygroundDirectChannelOpenAI,
		Platform:                PlatformOpenAI,
		Name:                    "OpenAI GPT",
		Description:             "OpenAI API Key 网页直连 · 仅扣永久余额",
		PricingGroup:            pricingGroup,
		EffectiveRateMultiplier: effectiveRate,
		Currency:                currency,
		DisplayUSDRate:          usdRate,
		Accounts:                healthy,
		DefaultModel:            defaultModel,
		Models:                  models,
		PlazaModelsByLower:      plazaByLower,
	}, nil
}

// ResolvePlaygroundGeminiDirectChannel resolves the platform-level Google Gemini
// API-key direct channel for Web Playground.
//
// Strictly selects schedulable PlatformGemini + AccountTypeAPIKey (non-paid-fallback)
// accounts and text-only Gemini models, sorted with the latest flagship model
// (e.g. gemini-4-neon) first.
func (s *GatewayService) ResolvePlaygroundGeminiDirectChannel(
	ctx context.Context,
	keys *APIKeyService,
	plaza *ModelPlazaService,
	user *User,
) (*PlaygroundDirectChannelResolved, error) {
	if s == nil || s.accountRepo == nil || keys == nil {
		return nil, ErrDirectorWalletUnavailable
	}

	pricingGroup, err := selectDirectPricingGroup(ctx, s.cfg, keys, PlatformGemini)
	if err != nil {
		return nil, err
	}
	allAccounts, err := s.accountRepo.ListSchedulableByPlatform(ctx, PlatformGemini)
	if err != nil {
		return nil, err
	}
	healthy := make([]*Account, 0, len(allAccounts))
	hasWildcardAccount := false
	for i := range allAccounts {
		a := allAccounts[i]
		// Strictly Gemini API-key accounts only — never OAuth or Antigravity accounts.
		if a.Type != AccountTypeAPIKey || a.IsPaidFallback() || !a.IsSchedulable() {
			continue
		}
		acc := a
		healthy = append(healthy, &acc)
		if len(acc.GetModelMapping()) == 0 {
			hasWildcardAccount = true
		}
	}
	if len(healthy) == 0 {
		return nil, ErrDirectorWalletUnavailable
	}
	slices.SortFunc(healthy, func(a, b *Account) int {
		if c := cmp.Compare(a.Priority, b.Priority); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})

	plazaModels, plazaByLower := lookupPlazaModelsForGroup(ctx, plaza, pricingGroup.ID, PlatformGemini)

	discovered := make([]string, 0, 16)
	seen := make(map[string]struct{}, 16)
	addCandidate := func(raw string) {
		name := strings.TrimPrefix(strings.TrimSpace(raw), "models/")
		if name == "" || strings.Contains(name, "*") {
			return
		}
		key := strings.ToLower(name)
		if _, dup := seen[key]; dup {
			return
		}
		pm, hasPlaza := plazaByLower[key]
		if !hasPlaza {
			pm = PlazaModel{
				Name:     name,
				Platform: PlatformGemini,
				Pricing:  matchGroupModelPricing(pricingGroup, name),
			}
		}
		if !IsPlaygroundTextModel(pm) || !pricingGroup.ModelAllowlist.Allows(name) {
			return
		}
		if isCanvasDirectorNoiseModel(normalizeCanvasDirectorModelName(name)) {
			return
		}
		supported := false
		for _, a := range healthy {
			if a.IsModelSupported(name) {
				supported = true
				break
			}
		}
		if !supported {
			return
		}
		seen[key] = struct{}{}
		discovered = append(discovered, name)
	}

	for _, a := range healthy {
		for k := range a.GetModelMapping() {
			addCandidate(k)
		}
	}
	if hasWildcardAccount || len(discovered) == 0 {
		for _, pm := range plazaModels {
			addCandidate(pm.Name)
		}
		if pricingGroup.ModelAllowlistEnabled() {
			for _, m := range pricingGroup.ModelAllowlist.Models {
				addCandidate(m)
			}
		}
		if len(discovered) == 0 {
			for _, m := range gemini.DefaultModels() {
				addCandidate(m.Name)
			}
		}
	}
	if len(discovered) == 0 {
		return nil, ErrDirectorWalletUnavailable
	}

	ordered := foldAndRankDirectModels(PlatformGemini, discovered)
	defaultModel := ordered[0]
	effectiveRate := resolveDirectEffectiveRate(ctx, keys, pricingGroup, user)
	currency, usdRate := resolveDirectDisplayCurrency(s.billingService, pricingGroup)
	models := buildDirectWalletModels(
		PlatformGemini,
		ordered,
		defaultModel,
		effectiveRate,
		currency,
		usdRate,
		s.billingService,
		pricingGroup,
		plazaByLower,
	)

	return &PlaygroundDirectChannelResolved{
		ChannelID:               PlaygroundDirectChannelGemini,
		Platform:                PlatformGemini,
		Name:                    "Google Gemini",
		Description:             "Gemini API Key 网页直连 · 仅扣永久余额",
		PricingGroup:            pricingGroup,
		EffectiveRateMultiplier: effectiveRate,
		Currency:                currency,
		DisplayUSDRate:          usdRate,
		Accounts:                healthy,
		DefaultModel:            defaultModel,
		Models:                  models,
		PlazaModelsByLower:      plazaByLower,
	}, nil
}
