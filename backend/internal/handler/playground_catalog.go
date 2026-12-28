package handler

import (
	"context"
	"log/slog"
	"slices"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/pkg/claude"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type playgroundCapabilities struct {
	SupportsThinking           bool     `json:"supports_thinking"`
	ThinkingMode               string   `json:"thinking_mode"`
	SupportedThinkingLevels    []string `json:"supported_thinking_levels,omitempty"`
	AllowsTemperature          bool     `json:"allows_temperature"`
	AllowsTopP                 bool     `json:"allows_top_p"`
	ForbidTempAndTopPTogether  bool     `json:"forbid_temp_and_top_p_together"`
	ForbidSamplingWhenThinking bool     `json:"forbid_sampling_when_thinking"`
	SupportsPromptCache        bool     `json:"supports_prompt_cache"`
	PromptCacheMode            string   `json:"prompt_cache_mode"`
	MinCacheTokens             int      `json:"min_cache_tokens"`
	IsCodingFeatured           bool     `json:"is_coding_featured"`
}

type playgroundCatalogModel struct {
	modelPlazaModel
	SupportedProtocols []string               `json:"supported_protocols"`
	DefaultProtocol    string                 `json:"default_protocol"`
	Capabilities       playgroundCapabilities `json:"capabilities"`
}

type playgroundCatalogGroup struct {
	modelPlazaGroup
	Models                []playgroundCatalogModel `json:"models"`
	HasActiveSubscription bool                     `json:"has_active_subscription"`
	ClaudeCodeOnly        bool                     `json:"claude_code_only"`
	HasFallbackGroup      bool                     `json:"has_fallback_group"`
}

func (h *ModelPlazaHandler) PlaygroundCatalog(subscriptions *service.SubscriptionService, cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		subject, ok := middleware.GetAuthSubjectFromContext(c)
		if !ok || subject.UserID <= 0 {
			response.Unauthorized(c, "Login required")
			return
		}
		ctx := c.Request.Context()
		user, err := h.apiKeyService.PlaygroundUser(ctx, subject.UserID)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		groups, err := h.plazaService.ListGroups(ctx)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		keys, err := h.apiKeyService.ListPlaygroundKeys(ctx, subject.UserID, service.APIKeyListFilters{})
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		activeSubs := make(map[int64]bool)
		if subscriptions != nil {
			items, err := subscriptions.ListActiveUserSubscriptions(ctx, subject.UserID)
			if err != nil {
				response.ErrorFrom(c, err)
				return
			}
			for _, sub := range items {
				activeSubs[sub.GroupID] = true
			}
		}
		subIDs := make([]int64, 0, len(activeSubs))
		allowed := make(map[int64]struct{}, len(user.AllowedGroups)+len(activeSubs))
		for _, id := range user.AllowedGroups {
			allowed[id] = struct{}{}
		}
		for id := range activeSubs {
			subIDs = append(subIDs, id)
			allowed[id] = struct{}{}
		}
		slices.Sort(subIDs)
		userRates, err := h.apiKeyService.GetUserGroupRates(ctx, subject.UserID)
		if err != nil {
			slog.Warn("playground_user_rates_failed", "error", err, "user_id", subject.UserID)
		}
		showPricing := h.settingService != nil && h.settingService.GetModelPlazaRuntime(ctx).Enabled
		catalog, keyList, availableGroups := buildPlaygroundCatalog(cfg, groups, keys, allowed, user.RestrictPublicGroups, activeSubs, userRates, showPricing, c.GetHeader("Accept-Language"))
		if strings.EqualFold(strings.TrimSpace(c.Query("scope")), "director") {
			var policy service.CanvasDirectorModelPolicy
			if h.settingService != nil {
				snap, err := h.settingService.CanvasDirectorModelPolicy(ctx)
				if err != nil {
					response.ErrorFrom(c, err)
					return
				}
				policy = snap.Policy
			}
			catalog, keyList, availableGroups = filterDirectorPlaygroundCatalog(catalog, keyList, availableGroups, policy)
		}
		if h.monitorService != nil && len(availableGroups) > 0 {
			statuses, err := h.monitorService.PlazaStatuses(ctx, availableGroups, false)
			if err == nil {
				for i := range catalog {
					catalog[i].Availability = statuses[catalog[i].ID]
				}
			}
		}
		c.Writer.Header().Add("Vary", "Accept-Language")
		response.Success(c, gin.H{
			"groups": catalog, "keys": keyList,
			"user_summary": gin.H{
				"balance": user.Balance, "concurrency": subject.Concurrency,
				"is_simple_mode": cfg != nil && cfg.RunMode == config.RunModeSimple,
				"has_any_key":    len(keyList) > 0, "active_subscription_group_ids": subIDs,
			},
			"limits": gin.H{
				"max_request_body_bytes": service.PlaygroundBodyBytes(cfg), "max_concurrent_runs": service.PlaygroundMaxConcurrentRuns,
				"rate_limit_per_minute": service.PlaygroundRatePerMinute, "default_max_tokens": service.PlaygroundDefaultMaxTokens,
			},
		})
	}
}

func buildPlaygroundCatalog(cfg *config.Config, groups []service.PlazaGroup, keys []service.APIKey, allowed map[int64]struct{}, restrictPublic bool, activeSubs map[int64]bool, rates map[int64]float64, showPricing bool, lang string) ([]playgroundCatalogGroup, []playgroundKeySummary, []service.Group) {
	visible := filterPlazaVisibleGroups(groups, allowed, restrictPublic)
	seen := make(map[int64]bool, len(visible))
	for _, group := range visible {
		seen[group.ID] = true
	}
	byID := make(map[int64]service.PlazaGroup, len(groups))
	for _, group := range groups {
		byID[group.ID] = group
	}
	keyList := make([]playgroundKeySummary, 0, len(keys))
	for i := range keys {
		key := &keys[i]
		if service.IsStudioAgentLedgerKey(key.Key) || key.GroupID == nil || service.IsPlaygroundGroupBlocked(cfg, key.Group) {
			continue
		}
		keyList = append(keyList, summarizePlaygroundKey(key))
		if group := key.Group; key.IsActive() && !key.IsExpired() && group.IsActive() && !seen[group.ID] {
			seen[group.ID] = true
			if plaza, ok := byID[group.ID]; ok {
				visible = append(visible, plaza)
			} else {
				visible = append(visible, service.PlazaGroup{
					SourceGroup: group, ID: group.ID, Platform: group.Platform, Name: group.Name, Description: group.Description,
					I18n: group.I18n, SubscriptionType: group.SubscriptionType, RateMultiplier: group.RateMultiplier,
					PeakRateEnabled: group.PeakRateEnabled, PeakStart: group.PeakStart, PeakEnd: group.PeakEnd,
					PeakRateMultiplier: group.PeakRateMultiplier, IsExclusive: group.IsExclusive, LongContextPricingEnabled: group.LongContextPricingEnabled,
				})
			}
		}
	}
	out := make([]playgroundCatalogGroup, 0, len(visible))
	availableGroups := make([]service.Group, 0, len(visible))
	for _, group := range visible {
		g := group.SourceGroup
		if service.IsPlaygroundGroupBlocked(cfg, g) || !g.IsActive() {
			continue
		}
		modelDTOs := make([]playgroundCatalogModel, 0, len(group.Models))
		for _, model := range group.Models {
			if !service.IsPlaygroundTextModel(model) || !g.ModelAllowlist.Allows(model.Name) {
				continue
			}
			protocols, def, caps := playgroundModelMetadata(g.Platform, model)
			if len(protocols) == 0 {
				continue
			}
			dto := modelPlazaModel{Name: model.Name, Platform: model.Platform}
			if showPricing {
				dto.Pricing, dto.OfficialPricing = toUserPricing(model.Pricing), toModelPlazaOfficialPricing(model.OfficialPricing)
				dto.LongContextBasis, dto.TimePricing = string(model.LongContextBasis), toModelPlazaTimePricing(model.TimePricing)
			}
			modelDTOs = append(modelDTOs, playgroundCatalogModel{dto, protocols, def, caps})
		}
		if len(modelDTOs) == 0 {
			continue
		}
		modelNames := make([]string, len(modelDTOs))
		for i, m := range modelDTOs {
			modelNames[i] = m.Name
		}
		order := service.SortPlaygroundModelsLatestFirst(g.Platform, modelNames)
		sortedModels := make([]playgroundCatalogModel, len(modelDTOs))
		for i, idx := range order {
			sortedModels[i] = modelDTOs[idx]
		}
		modelDTOs = sortedModels
		// Don't use the ordinary plaza model DTO projection for this group.
		group.Models = nil
		dto := toModelPlazaGroupDTO(&group, rates)
		dto.Name, dto.Description = group.I18n.Localize(lang, dto.Name, dto.Description)
		out = append(out, playgroundCatalogGroup{
			modelPlazaGroup: dto, Models: modelDTOs, HasActiveSubscription: activeSubs[g.ID],
			ClaudeCodeOnly: g.ClaudeCodeOnly, HasFallbackGroup: g.FallbackGroupID != nil && *g.FallbackGroupID > 0,
		})
		availableGroups = append(availableGroups, *g)
	}
	return out, keyList, availableGroups
}

// filterDirectorPlaygroundCatalog narrows a built playground catalog to groups
// and text models permitted for the Creative Canvas AI Director:
//   - only pay-as-you-go (non-subscription) groups;
//   - excludes claude_code_only groups that have no fallback group;
//   - applies the admin-configured CanvasDirectorModelPolicy when Restricted;
//   - keeps only the latest two generations per model family and sorts GPT/OpenAI first.
func filterDirectorPlaygroundCatalog(
	catalog []playgroundCatalogGroup,
	keys []playgroundKeySummary,
	availableGroups []service.Group,
	policy service.CanvasDirectorModelPolicy,
) ([]playgroundCatalogGroup, []playgroundKeySummary, []service.Group) {
	eligibleByID := make(map[int64]playgroundCatalogGroup, len(catalog))
	eligibleOrder := make([]int64, 0, len(catalog))
	for _, g := range catalog {
		if g.SubscriptionType == service.SubscriptionTypeSubscription {
			continue
		}
		if g.ClaudeCodeOnly && !g.HasFallbackGroup {
			continue
		}
		if len(g.Models) == 0 {
			continue
		}
		eligibleByID[g.ID] = g
		eligibleOrder = append(eligibleOrder, g.ID)
	}

	filtered := make([]playgroundCatalogGroup, 0, len(eligibleOrder))
	if !policy.Restricted {
		for _, id := range eligibleOrder {
			filtered = append(filtered, eligibleByID[id])
		}
	} else {
		for _, rule := range policy.Groups {
			g, ok := eligibleByID[rule.GroupID]
			if !ok {
				continue
			}
			if rule.AllModels {
				filtered = append(filtered, g)
				continue
			}
			allowedModels := make(map[string]struct{}, len(rule.Models))
			for _, name := range rule.Models {
				allowedModels[strings.ToLower(strings.TrimSpace(name))] = struct{}{}
			}
			models := make([]playgroundCatalogModel, 0, len(g.Models))
			for _, m := range g.Models {
				if _, ok := allowedModels[strings.ToLower(m.Name)]; ok {
					models = append(models, m)
				}
			}
			if len(models) == 0 {
				continue
			}
			g.Models = models
			filtered = append(filtered, g)
		}
	}

	filtered = curateDirectorPlaygroundCatalogGroups(filtered)

	keptIDs := make(map[int64]struct{}, len(filtered))
	for _, g := range filtered {
		keptIDs[g.ID] = struct{}{}
	}
	filteredKeys := make([]playgroundKeySummary, 0, len(keys))
	for _, k := range keys {
		if k.GroupID != nil {
			if _, ok := keptIDs[*k.GroupID]; ok {
				filteredKeys = append(filteredKeys, k)
			}
		}
	}
	filteredAvailable := make([]service.Group, 0, len(filtered))
	for _, g := range availableGroups {
		if _, ok := keptIDs[g.ID]; ok {
			filteredAvailable = append(filteredAvailable, g)
		}
	}
	return filtered, filteredKeys, filteredAvailable
}

func curateDirectorPlaygroundCatalogGroups(groups []playgroundCatalogGroup) []playgroundCatalogGroup {
	if len(groups) == 0 {
		return groups
	}
	refs := make([]service.CanvasDirectorCatalogGroupRef, len(groups))
	for i, g := range groups {
		names := make([]string, len(g.Models))
		for j, m := range g.Models {
			names[j] = m.Name
		}
		rate := g.RateMultiplier
		if g.UserRateMultiplier != nil {
			rate = *g.UserRateMultiplier
		}
		refs[i] = service.CanvasDirectorCatalogGroupRef{
			GroupID:        g.ID,
			Name:           g.Name,
			Platform:       g.Platform,
			RateMultiplier: rate,
			Models:         names,
		}
	}
	selected := service.SelectCanvasDirectorLatestModels(refs)
	out := make([]playgroundCatalogGroup, 0, len(selected))
	for _, sel := range selected {
		g := groups[sel.GroupIndex]
		models := make([]playgroundCatalogModel, len(sel.ModelIndices))
		for i, mi := range sel.ModelIndices {
			models[i] = g.Models[mi]
		}
		g.Models = models
		out = append(out, g)
	}
	return out
}

// PlaygroundInvocationModel uses the same model representation and predicate
// as the catalog, augmenting the requested name with group/channel metadata.
func (h *ModelPlazaHandler) PlaygroundInvocationModel(ctx context.Context, group *service.Group, platform, name string) service.PlazaModel {
	if h == nil {
		return service.PlazaModel{Name: name, Platform: platform}
	}
	return h.plazaService.PlaygroundModelForGroup(ctx, group, platform, name)
}

func playgroundModelMetadata(groupPlatform string, model service.PlazaModel) ([]string, string, playgroundCapabilities) {
	const chat, responses, messages, gemini = "openai_chat", "openai_responses", "anthropic_messages", "gemini_native"
	name := strings.ToLower(model.Name)
	if slash := strings.LastIndexByte(name, '/'); slash >= 0 {
		name = name[slash+1:]
	}
	platform := model.Platform
	if platform == "" {
		platform = groupPlatform
	}
	c := playgroundCapabilities{ThinkingMode: "none", PromptCacheMode: "none", AllowsTemperature: true, AllowsTopP: true}
	var protocols []string
	var def string
	switch {
	case platform == service.PlatformTypeSafe:
		// TypeSafe is System One only (not one of the mirrored text endpoints).
		return nil, "", c
	case platform == service.PlatformGemini || (platform == service.PlatformAntigravity && strings.HasPrefix(name, "gemini-")):
		protocols, def = []string{gemini, chat}, gemini
		c.PromptCacheMode, c.MinCacheTokens = "auto_observed", 1024
		c.ThinkingMode, c.SupportedThinkingLevels = service.PlaygroundGeminiThinkingSpec(model.Name)
	case platform == service.PlatformAnthropic || platform == service.PlatformAntigravity || strings.HasPrefix(name, "claude-"):
		protocols, def = []string{messages, chat, responses}, messages
		c.PromptCacheMode, c.MinCacheTokens = "anthropic_explicit", 1024
		if strings.Contains(name, "haiku") {
			c.MinCacheTokens = 2048
		}
		switch {
		case len(claude.EffortLevelsForModel(model.Name)) > 0 && !strings.Contains(name, "opus-4-5") && !strings.Contains(name, "opus-4.5"):
			c.ThinkingMode = "anthropic_adaptive"
		case strings.Contains(name, "claude-3-7"), strings.Contains(name, "sonnet-4"), strings.Contains(name, "opus-4"), strings.Contains(name, "haiku-4"), strings.Contains(name, "thinking"):
			c.ThinkingMode = "anthropic_budget"
		}
		c.ForbidTempAndTopPTogether = true
		c.ForbidSamplingWhenThinking = c.ThinkingMode != "none"
		if claude.IsSonnet55(model.Name) || claude.IsHaiku55(model.Name) || claude.IsFable52(model.Name) || claude.IsMythos52(model.Name) {
			c.AllowsTemperature, c.AllowsTopP = false, false
		}
	case domain.UsesOpenAIGateway(platform):
		protocols, def = []string{chat, responses, messages}, chat
		if strings.HasPrefix(name, "gpt-") || strings.HasPrefix(name, "o1") || strings.HasPrefix(name, "o3") || strings.HasPrefix(name, "o4") || strings.Contains(name, "codex") {
			c.PromptCacheMode, c.MinCacheTokens = "openai_key", 1024
		}
		if strings.HasPrefix(name, "gpt-5") || strings.HasPrefix(name, "gpt-6") || strings.HasPrefix(name, "o1") || strings.HasPrefix(name, "o3") || strings.HasPrefix(name, "o4") || strings.Contains(name, "codex") {
			def, c.ThinkingMode = responses, "openai_effort"
			c.AllowsTemperature, c.AllowsTopP, c.ForbidSamplingWhenThinking = false, false, true
		}
		if strings.HasPrefix(name, "deepseek-") {
			c.PromptCacheMode = "auto_observed"
			if strings.Contains(name, "reasoner") || strings.HasPrefix(name, "deepseek-r1") || strings.HasPrefix(name, "deepseek-v4") {
				c.ThinkingMode, c.ForbidSamplingWhenThinking = "deepseek_reasoner", true
			}
		}
	}
	c.SupportsThinking = c.ThinkingMode != "none"
	c.SupportsPromptCache = c.PromptCacheMode != "none"
	c.IsCodingFeatured = strings.Contains(name, "codex") || strings.Contains(name, "coder") || strings.Contains(name, "sonnet") ||
		strings.Contains(name, "opus") || strings.Contains(name, "fable") || strings.Contains(name, "mythos") ||
		strings.HasPrefix(name, "gpt-5") || strings.HasPrefix(name, "gpt-6") ||
		strings.HasPrefix(name, "gemini-3") || strings.HasPrefix(name, "gemini-4") ||
		strings.HasPrefix(name, "deepseek-v") || strings.HasPrefix(name, "grok-4")
	return protocols, def, c
}
