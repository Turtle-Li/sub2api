package service

import (
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

func videoStudioModelFamily(model string) string {
	normalized := strings.ToLower(strings.TrimSpace(model))
	if IsCCVideoModel(normalized) {
		return "cc"
	}
	if IsGoodPutWanVideoModel(normalized) {
		return "wan"
	}
	switch normalized {
	case MuseVideoModel:
		return "muse"
	case GoodPutH3Model, GoodPutH3FastModel:
		return "h3"
	case KlingVideoModel:
		return "kling"
	default:
		return ""
	}
}

// isVideoStudioModelOnly reports whether group is an active-style standard OpenAI
// media group whose explicit allowlist contains only supported Video Studio models.
func isVideoStudioModelOnly(group *Group) bool {
	if group == nil || group.Platform != PlatformOpenAI || group.IsSubscriptionType() ||
		!GroupAllowsImageGeneration(group) || !group.ModelAllowlist.Enabled || len(group.ModelAllowlist.Models) == 0 ||
		IsHiAPIVideoGroup(group) {
		return false
	}
	for _, model := range group.ModelAllowlist.Models {
		if videoStudioModelFamily(model) == "" {
			return false
		}
	}
	return true
}

// IsUnifiedVideoGroup identifies a pure multi-provider video group whose explicit
// allowlist combines at least two supported video model families (Muse / H3 / Wan / Kling)
// and contains no chat or non-video models.
func IsUnifiedVideoGroup(group *Group) bool {
	if !isVideoStudioModelOnly(group) {
		return false
	}
	families := make(map[string]struct{}, 4)
	for _, model := range group.ModelAllowlist.Models {
		families[videoStudioModelFamily(model)] = struct{}{}
	}
	return len(families) >= 2
}

func isConfiguredUnifiedVideoGroup(cfg *config.Config, group *Group) bool {
	return cfg != nil && cfg.Gateway.VideoStudioUnifiedGroupID > 0 && group != nil &&
		group.ID == cfg.Gateway.VideoStudioUnifiedGroupID && isVideoStudioModelOnly(group)
}
