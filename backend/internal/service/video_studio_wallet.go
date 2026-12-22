package service

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

// Zero is a per-user/per-group ledger namespace, not a bearer credential or a database API key.
const VideoStudioWalletSlot int64 = 0

func (s *APIKeyService) VideoStudioWalletGrants(ctx context.Context, userID int64, groups []int64) ([]*APIKey, error) {
	return s.videoStudioWalletGrants(ctx, userID, groups, nil)
}

// ccHistory is derived exclusively from owned, stored jobs. A retired model
// needs no current sales grant, but revoking membership/sharing still wins.
func (s *APIKeyService) VideoStudioReadWalletGrants(ctx context.Context, userID int64, groups []int64, ccHistory map[int64]bool) ([]*APIKey, error) {
	return s.videoStudioWalletGrants(ctx, userID, groups, ccHistory)
}

func (s *APIKeyService) videoStudioWalletGrants(ctx context.Context, userID int64, groups []int64, ccHistory map[int64]bool) ([]*APIKey, error) {
	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if user == nil || user.ID != userID || !user.IsActive() {
		return nil, nil
	}
	grants := make([]*APIKey, 0, len(groups))
	for _, id := range groups {
		g, err := s.groupRepo.GetByIDLite(ctx, id)
		if errors.Is(err, ErrGroupNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if g == nil || g.ID != id || !g.IsActive() || g.SubscriptionType != SubscriptionTypeStandard || !GroupAllowsImageGeneration(g) {
			continue
		}
		videoGroup := configuredCCGroup(s.cfg, g) || isConfiguredUnifiedVideoGroup(s.cfg, g) || isConfiguredDigitalHumanGroup(s.cfg, g) || g.IsMuseMediaOnly() || IsGoodPutVideoGroup(g) || (IsKlingVideoGroup(g) && (g.IsExclusive || isConfiguredKlingVideoGroup(s.cfg, g)))
		allowed := videoGroup && studioWalletAccess(s.cfg, user, g)
		if ccHistory[id] && g.Platform == PlatformOpenAI {
			shared := s.cfg != nil && s.cfg.Gateway.VideoStudioShareConfiguredGroups && !user.RestrictPublicGroups &&
				(id == s.cfg.Gateway.CCVideoGroupID || id == s.cfg.Gateway.VideoStudioUnifiedGroupID)
			allowed = allowed || user.CanBindGroup(id, g.IsExclusive) || shared
		}
		if !allowed {
			continue
		}
		grants = append(grants, &APIKey{ID: VideoStudioWalletSlot, UserID: user.ID, User: user, GroupID: &g.ID, Group: g, Status: StatusActive})
	}
	return grants, nil
}

func (s *OpenAIGatewayService) StudioModelGroup(g *Group, model string) bool {
	if g == nil || !slices.Contains(g.ModelAllowlist.Models, model) {
		return false
	}
	if IsCCVideoModel(model) {
		return s != nil && configuredCCGroup(s.cfg, g) && s.cfg.Gateway.CCVideoEnabled
	}
	if IsDigitalHumanVideoModel(model) {
		return s != nil && s.CanSubmitDigitalHumanVideo(g, model)
	}
	if s != nil && isConfiguredUnifiedVideoGroup(s.cfg, g) {
		if IsGoodPutWanVideoModel(model) {
			return s.cfg != nil && s.cfg.Gateway.GoodPutVideoWanEnabled
		}
		switch model {
		case MuseVideoModel:
			return true
		case KlingVideoModel:
			return s.CanSubmitKlingVideo(g)
		case GoodPutH3Model:
			return true
		default:
			return false
		}
	}
	if model == MuseVideoModel {
		if !g.IsMuseMediaOnly() {
			return false
		}
		if s.cfg != nil && s.cfg.Gateway.VideoStudioMuseGroupID > 0 {
			return s.cfg.Gateway.VideoStudioMuseGroupID == g.ID
		}
		return g.IsExclusive
	}
	if model == KlingVideoModel {
		return (IsKlingVideoGroup(g) && g.IsExclusive) || (s != nil && isConfiguredKlingVideoGroup(s.cfg, g))
	}
	if IsGoodPutWanVideoModel(model) {
		return s != nil && isConfiguredGoodPutWanVideoGroup(s.cfg, g)
	}
	if !IsGoodPutVideoModel(model) || !IsGoodPutVideoGroup(g) || !s.goodPutPublicGroup(g) {
		return false
	}
	pinned := s.cfg.Gateway.VideoStudioH3GroupID
	return pinned == 0 || pinned == g.ID
}

// StudioModelGroupForRead authorizes status polling and result download for an
// already-recorded Video Studio job, even after new WorkBuddy Kling submissions
// have been retired via WorkBuddyVideoKlingEnabled=false.
func (s *OpenAIGatewayService) StudioModelGroupForRead(g *Group, model string) bool {
	if s.StudioModelGroup(g, model) {
		return true
	}
	if IsDigitalHumanVideoModel(model) && s != nil && g != nil &&
		slices.Contains(g.ModelAllowlist.Models, model) &&
		(isConfiguredUnifiedVideoGroup(s.cfg, g) || (s.cfg != nil && s.cfg.Gateway.DigitalHumanGroupID == g.ID) || IsDigitalHumanVideoGroup(g)) {
		return true
	}
	return model == KlingVideoModel && s != nil && g != nil &&
		slices.Contains(g.ModelAllowlist.Models, model) &&
		isConfiguredKlingVideoGroup(s.cfg, g)
}

func studioWalletAccess(cfg *config.Config, user *User, g *Group) bool {
	return user.CanBindGroup(g.ID, g.IsExclusive) || (!user.RestrictPublicGroups && studioSharedGroup(cfg, g))
}

// Routing affinity only, never authorization. The caller first resolves the durable receipt to an account.
func StudioBoundVideoHash(receipt string, k *APIKey) string {
	if k.ID != VideoStudioWalletSlot {
		return GrokMediaVideoRequestSessionHash(receipt, k.UserID, k.ID)
	}
	if k.UserID <= 0 || k.GroupID == nil || *k.GroupID <= 0 || receipt == "" {
		return ""
	}
	return "video-studio-wallet:" + DeriveSessionHashFromSeed(fmt.Sprintf("%d:%d:%s", k.UserID, *k.GroupID, receipt))
}

// Naming a routing group is not a permission change. Only explicit sharing of an
// exact, correctly typed channel enables the session-only Image Studio-style grant.
func studioSharedGroup(cfg *config.Config, g *Group) bool {
	if cfg == nil || g == nil || g.ID <= 0 || !cfg.Gateway.VideoStudioShareConfiguredGroups {
		return false
	}
	return configuredCCGroup(cfg, g) || isConfiguredUnifiedVideoGroup(cfg, g) ||
		(cfg.Gateway.DigitalHumanGroupID == g.ID && cfg.DigitalHuman.Enabled && isVideoStudioModelOnly(g)) ||
		(cfg.Gateway.VideoStudioMuseGroupID == g.ID && g.IsMuseMediaOnly()) ||
		(cfg.Gateway.VideoStudioH3GroupID == g.ID && cfg.Gateway.GoodPutVideoPublicGroupID == g.ID && IsGoodPutVideoGroup(g)) ||
		(cfg.Gateway.VideoStudioKlingGroupID == g.ID && IsKlingVideoGroup(g) && g.IsExclusive)
}
