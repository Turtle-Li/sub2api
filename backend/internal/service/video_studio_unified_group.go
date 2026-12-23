package service

import (
	"regexp"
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
	if IsDigitalHumanVideoModel(normalized) {
		return VideoLaneDigitalHuman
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

// Shared by Go admission and PostgreSQL reservation checks. Only unknown IDs in
// recognized video model namespaces (and without non-video markers) are ignored
// so mixed LLM/image groups such as ["seedance-2.5", "kimi-k2"] are never
// misclassified as pure video groups.
const (
	VideoStudioUnknownVideoPattern   = `^((seedance|kling|happywan|vidu|veo|sora|hailuo|luma|runway|pika|pixverse|jimeng|wanx)[-_.]|(wan/|minimax/h))`
	VideoStudioNonVideoMarkerPattern = `(^$|[*]|(^|[-_/.:])(t2i|i2i|chat|embedding|tts|whisper|audio)([-_/.:]|$)|(^|[-_/.:])images?($|[-_.:]([0-9]|pro|edit|alpha|gen)))`
)

var (
	toleratedUnknownVideoModel = regexp.MustCompile(VideoStudioUnknownVideoPattern)
	nonVideoStudioMarker       = regexp.MustCompile(VideoStudioNonVideoMarkerPattern)
)

func isToleratedUnknownVideoModel(id string) bool {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" || videoStudioModelFamily(id) != "" || IsBatchImageModel(id) {
		return false
	}
	return toleratedUnknownVideoModel.MatchString(id) && !nonVideoStudioMarker.MatchString(id)
}

// Unknown future video IDs contribute neither authorization nor a family.
// Preserve legacy single-provider group constraints at their respective callers.
func onlyVideoFamily(models []string, family string) bool {
	known := false
	for _, model := range models {
		f := videoStudioModelFamily(model)
		if f == "" && isToleratedUnknownVideoModel(model) {
			continue
		}
		if f != family {
			return false
		}
		known = true
	}
	return known
}

func isVideoStudioModelOnly(group *Group) bool {
	if group == nil || group.Platform != PlatformOpenAI || group.IsSubscriptionType() ||
		!GroupAllowsImageGeneration(group) || !group.ModelAllowlist.Enabled || len(group.ModelAllowlist.Models) == 0 ||
		IsHiAPIVideoGroup(group) {
		return false
	}
	known := false
	for _, model := range group.ModelAllowlist.Models {
		if videoStudioModelFamily(model) != "" {
			known = true
		} else if !isToleratedUnknownVideoModel(model) {
			return false
		}
	}
	return known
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
		if f := videoStudioModelFamily(model); f != "" {
			families[f] = struct{}{}
		}
	}
	return len(families) >= 2
}

func isConfiguredUnifiedVideoGroup(cfg *config.Config, group *Group) bool {
	return cfg != nil && cfg.Gateway.VideoStudioUnifiedGroupID > 0 && group != nil &&
		group.ID == cfg.Gateway.VideoStudioUnifiedGroupID && isVideoStudioModelOnly(group)
}
