package service

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"time"
)

// Only Group comes from the shared price directory. The remaining fields are
// read from the current principal's rows in the same statement.
type VideoStudioCatalogueGroup struct {
	Group               *Group
	Restricted, Allowed bool
	UserRate            *float64
}

type VideoStudioCatalogueAccount struct {
	Account
	HasAPIKey bool
}

type videoCatalogueWallet struct {
	key    *APIKey
	factor float64
}

func (s *APIKeyService) warmVideoStudioDirectory(ctx context.Context, groupID int64) {
	if s.cfg == nil || !s.cfg.Gateway.VideoStudioEnabled {
		return
	}
	if warmer, ok := s.apiKeyRepo.(interface {
		WarmVideoStudioDirectory(context.Context, int64) error
	}); ok {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if err := warmer.WarmVideoStudioDirectory(ctx, groupID); err != nil {
			slog.Warn("video studio price cache prewarm unavailable; reads still require a current database revision", "group_id", groupID, "error", err)
		}
	}
}

// A quote or its paid recheck must not reuse a cached *effective* rate left
// over from a previous group default or private override. Non-Studio billing
// keeps its existing policy. A storage failure is not a default-price grant.
func (s *OpenAIGatewayService) freshStudioVideoRate(ctx context.Context, k *APIKey) (float64, error) {
	g := k.Group
	factor := g.RateMultiplier
	if !g.VideoRateIndependent && s.userGroupRateResolver != nil && s.userGroupRateResolver.repo != nil {
		v, err := s.userGroupRateResolver.repo.GetByUserAndGroup(ctx, k.UserID, g.ID)
		if err != nil {
			return 0, err
		}
		if v != nil {
			factor = *v
		}
	}
	return resolveVideoRateMultiplier(k, factor), nil
}

// Read-only: a projected key here carries no credentials and never goes to dispatch.
func (s *OpenAIGatewayService) VideoStudioDirectory(ctx context.Context, store VideoStudioStore, userID int64, agent *APIKey) ([]VideoStudioModel, error) {
	return s.videoStudioDirectory(ctx, store, userID, agent, nil)
}

// A delegated directory excludes web-only groups before choosing the best quote
// for each model; filtering the winning web quotes could hide a bindable route.
func (s *OpenAIGatewayService) videoStudioDirectory(ctx context.Context, store VideoStudioStore, userID int64, agent *APIKey, delegate *User) ([]VideoStudioModel, error) {
	return s.videoStudioDirectoryWithAvailability(ctx, store, userID, agent, delegate, nil)
}

func (s *OpenAIGatewayService) videoStudioDirectoryWithAvailability(ctx context.Context, store VideoStudioStore, userID int64, agent *APIKey, delegate *User, unavailable *[]CreativeUnavailableModel) ([]VideoStudioModel, error) {
	var keyID, bound int64
	if agent != nil {
		if agent.ID <= 0 || agent.GroupID == nil || *agent.GroupID <= 0 || agent.Group == nil || agent.Group.ID != *agent.GroupID || agent.UserID != userID || agent.User == nil || agent.User.ID != userID || !agent.User.IsActive() || !agent.IsActive() || agent.IsExpired() || agent.IsQuotaExhausted() {
			return []VideoStudioModel{}, nil
		}
		keyID, bound = agent.ID, *agent.GroupID
	}
	var shared []int64
	if agent == nil && delegate == nil && s.cfg != nil && s.cfg.Gateway.VideoStudioShareConfiguredGroups {
		g := s.cfg.Gateway
		shared = []int64{g.VideoStudioUnifiedGroupID, g.VideoStudioMuseGroupID, g.VideoStudioH3GroupID, g.VideoStudioKlingGroupID, g.CCVideoGroupID, g.DigitalHumanGroupID}
	}
	rows, err := store.VideoStudioCatalogueGroups(ctx, userID, bound, shared)
	if err != nil {
		return nil, err
	}
	var wallets []videoCatalogueWallet
	for _, row := range rows {
		g := row.Group
		if delegate != nil && !CanDelegateStudioGroup(s.cfg, "video", delegate, g) {
			continue
		}
		if g == nil || !g.IsActive() || g.SubscriptionType != SubscriptionTypeStandard || !GroupAllowsImageGeneration(g) || (bound != 0 && g.ID != bound) {
			continue
		}
		if !row.Allowed && (row.Restricted || (g.IsExclusive && (agent != nil || !studioSharedGroup(s.cfg, g)))) {
			continue
		}
		factor := g.RateMultiplier
		if row.UserRate != nil {
			factor = *row.UserRate
		}
		k := &APIKey{ID: keyID, UserID: userID, GroupID: &g.ID, Group: g}
		wallets = append(wallets, videoCatalogueWallet{k, resolveVideoRateMultiplier(k, factor)})
	}
	if agent == nil && s.cfg != nil && s.cfg.Gateway.VideoStudioUnifiedGroupID > 0 && len(wallets) > 1 {
		unifiedID := s.cfg.Gateway.VideoStudioUnifiedGroupID
		slices.SortStableFunc(wallets, func(a, b videoCatalogueWallet) int {
			aUnified := a.key.Group.ID == unifiedID
			bUnified := b.key.Group.ID == unifiedID
			if aUnified == bUnified {
				return 0
			}
			if aUnified {
				return -1
			}
			return 1
		})
	}
	return s.videoStudioModelsWithAvailability(ctx, wallets, unavailable)
}

func (s *OpenAIGatewayService) videoCatalogueAccounts(ctx context.Context, wallets []videoCatalogueWallet) (map[int64][]VideoStudioCatalogueAccount, error) {
	var ids []int64
	for _, w := range wallets {
		if !slices.Contains(ids, w.key.Group.ID) {
			ids = append(ids, w.key.Group.ID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	if r, ok := s.accountRepo.(interface {
		VideoStudioCatalogueAccounts(context.Context, []int64) (map[int64][]VideoStudioCatalogueAccount, error)
	}); ok {
		return r.VideoStudioCatalogueAccounts(ctx, ids)
	}
	// In-memory/non-SQL account repositories still use the same capability predicates.
	out := make(map[int64][]VideoStudioCatalogueAccount, len(ids))
	for _, id := range ids {
		accounts, err := s.accountRepo.ListSchedulableByGroupIDAndPlatform(ctx, id, PlatformOpenAI)
		if err != nil {
			return nil, err
		}
		for _, a := range accounts {
			out[id] = append(out[id], VideoStudioCatalogueAccount{a, strings.TrimSpace(a.GetCredential("api_key")) != ""})
		}
	}
	return out, nil
}
