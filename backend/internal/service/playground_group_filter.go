package service

import (
	"context"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
)

const (
	PlaygroundMaxBodyBytes      int64 = 2 << 20
	PlaygroundBodyBudgetBytes   int64 = 32 << 20
	PlaygroundMaxConcurrentRuns       = 2
	PlaygroundRatePerMinute           = 30
	PlaygroundDefaultMaxTokens        = 4096
)

func PlaygroundBodyBytes(cfg *config.Config) int64 {
	limit := PlaygroundMaxBodyBytes
	if cfg != nil {
		for _, other := range []int64{cfg.Gateway.TextMaxBodySize, cfg.Gateway.MaxBodySize, cfg.Server.MaxRequestBodySize} {
			if other > 0 {
				limit = min(limit, other)
			}
		}
	}
	return limit
}

// IsPlaygroundGroupBlocked is shared by catalog, key creation and invocation.
// Mixed text/image groups remain eligible; enabling image generation alone
// does not make an otherwise text-capable group image-only.
func IsPlaygroundGroupBlocked(cfg *config.Config, group *Group) bool {
	if group == nil || group.IsMuseMediaOnly() || IsUnifiedVideoGroup(group) || IsKlingVideoGroup(group) || IsCCVideoGroup(group) ||
		IsGoodPutVideoGroup(group) || IsGoodPutWanVideoGroup(group) || IsHiAPIVideoGroup(group) {
		return true
	}
	if cfg != nil && group.ID > 0 {
		g := cfg.Gateway
		if group.ID == g.VideoStudioUnifiedGroupID || group.ID == g.VideoStudioMuseGroupID || group.ID == g.VideoStudioKlingGroupID ||
			group.ID == g.VideoStudioH3GroupID || group.ID == g.GoodPutVideoPublicGroupID || group.ID == g.GoodPutVideoWanGroupID || group.ID == g.CCVideoGroupID {
			return true
		}
	}
	if group.Platform == PlatformAntigravity && len(group.SupportedModelScopes) == 1 && group.SupportedModelScopes[0] == "gemini_image" {
		return true
	}
	if group.ModelAllowlistEnabled() && len(group.ModelAllowlist.Models) > 0 {
		for _, model := range group.ModelAllowlist.Models {
			if IsPlaygroundTextModel(PlazaModel{Name: model, Pricing: matchGroupModelPricing(group, model)}) {
				return false
			}
		}
		return true
	}
	return false
}

// IsPlaygroundTextModel applies the same classification to catalog entries and
// requested/routed models. It does not reject text models with vision input.
func IsPlaygroundTextModel(m PlazaModel) bool {
	if m.GPTImage || m.UnitPricing != nil || (m.Pricing != nil &&
		(m.Pricing.BillingMode == BillingModeImage || m.Pricing.BillingMode == BillingModeVideo)) {
		return false
	}
	name := strings.ToLower(strings.TrimSpace(m.Name))
	if name == "" || name == legacyMuseTextModel || IsMuseMediaModel(name) ||
		IsGPTImageGenerationModel(name) || IsGeminiImageModel(name) || IsBatchImageModel(name) || videoStudioModelFamily(name) != "" {
		return false
	}
	for _, token := range strings.FieldsFunc(name, func(r rune) bool {
		return strings.ContainsRune("-_/.:*", r)
	}) {
		switch token {
		case "image", "images", "imagen", "dall", "ideogram", "flux", "recraft", "seedream", "banana", "midjourney", "sdxl",
			"video", "veo", "sora", "seedance", "kling", "pixverse",
			"audio", "speech", "tts", "stt", "transcribe", "transcription", "whisper", "realtime", "live", "music", "lyria",
			"embed", "embedding", "embeddings", "rerank", "reranker", "bge", "e5", "moderation":
			return false
		}
	}
	return true
}

// PlaygroundGeminiThinkingSpec derives the exact Gemini thinking mode and supported
// thinkingLevel values from the same compat rules used by applyGeminiCompatThinkingConfig.
func PlaygroundGeminiThinkingSpec(model string) (mode string, levels []string) {
	if geminiModelNameCarriesThinkingTier(model) {
		return "none", nil
	}
	switch geminiThinkingParamForModel(model) {
	case geminiThinkingParamLevel:
		name := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(model)), "models/")
		isFlash := strings.Contains(name, "flash")
		if isFlash || strings.HasPrefix(name, "gemini-3.1-pro") || name == "gemini-4-carbon" {
			return "gemini_level", []string{"low", "medium", "high"}
		}
		return "gemini_level", []string{"low", "high"}
	case geminiThinkingParamBudget:
		return "gemini_budget", nil
	default:
		return "none", nil
	}
}

// PlaygroundModelForGroup resolves configured pricing and channel mappings
// through the existing channel cache, without enumerating the public catalog on
// the execution hot path.
func (s *ModelPlazaService) PlaygroundModelForGroup(ctx context.Context, group *Group, platform, name string) PlazaModel {
	model := PlazaModel{Name: name, Platform: platform}
	if group == nil {
		return model
	}
	model.Pricing = matchGroupModelPricing(group, name)
	if s == nil || s.resolver == nil || s.resolver.channelService == nil {
		return model
	}
	channels := s.resolver.channelService
	if model.Pricing == nil {
		model.Pricing = channels.GetChannelModelPricing(ctx, group.ID, name)
	}
	mapping := channels.ResolveChannelMapping(ctx, group.ID, name)
	if mapping.Mapped {
		mapped := PlazaModel{Name: mapping.MappedModel, Platform: platform, Pricing: matchGroupModelPricing(group, mapping.MappedModel)}
		if mapped.Pricing == nil {
			mapped.Pricing = channels.GetChannelModelPricing(ctx, group.ID, mapped.Name)
		}
		if !IsPlaygroundTextModel(mapped) {
			return mapped
		}
	}
	return model
}

func (s *APIKeyService) PlaygroundUser(ctx context.Context, userID int64) (*User, error) {
	return s.userRepo.GetByID(ctx, userID)
}

func (s *APIKeyService) PlaygroundBindableGroup(ctx context.Context, userID, groupID int64) (*Group, error) {
	group, err := s.groupRepo.GetByIDLite(ctx, groupID)
	if err != nil {
		return nil, err
	}
	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if !group.IsActive() || !user.IsActive() || !s.canUserBindGroup(ctx, user, group) {
		return nil, ErrGroupNotAllowed
	}
	return group, nil
}

// ListPlaygroundKeys reads only the caller's keys without runtime concurrency
// enrichment. The panel handler projects only the masked selection fields.
func (s *APIKeyService) ListPlaygroundKeys(ctx context.Context, userID int64, filters APIKeyListFilters) ([]APIKey, error) {
	var result []APIKey
	for page := 1; ; page++ {
		items, info, err := s.apiKeyRepo.ListByUserID(ctx, userID, pagination.PaginationParams{Page: page, PageSize: 100, SortBy: "id", SortOrder: "asc"}, filters)
		if err != nil {
			return nil, err
		}
		result = append(result, items...)
		if len(items) == 0 || info == nil || int64(len(result)) >= info.Total {
			return result, nil
		}
	}
}
