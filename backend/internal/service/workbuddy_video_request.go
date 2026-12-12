package service

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

const (
	KlingVideoModel = "kling-video-v3"

	KlingVideoCreate      GrokMediaEndpoint = "kling_video_create"
	WorkBuddyVideoStatus  GrokMediaEndpoint = "workbuddy_video_status"
	WorkBuddyVideoContent GrokMediaEndpoint = "workbuddy_video_content"

	OpenAIEndpointCapabilityWorkBuddyVideo OpenAIEndpointCapability = "workbuddy_video"
	WorkBuddyVideoRequestMaxBytes                                   = 4 << 20

	workBuddyH3NativeModel    = "cn:minimax-video-h3"
	workBuddyKlingNativeModel = "cn:kling-video-v3"
)

func (e GrokMediaEndpoint) IsWorkBuddyVideo() bool {
	return e == KlingVideoCreate || e == WorkBuddyVideoStatus || e == WorkBuddyVideoContent
}

func IsKlingVideoGroup(group *Group) bool {
	return group != nil && group.Platform == PlatformOpenAI && !group.IsSubscriptionType() &&
		group.ModelAllowlist.Enabled && len(group.ModelAllowlist.Models) == 1 && group.ModelAllowlist.Models[0] == KlingVideoModel
}

func IsStudioFrameVideoModel(model string) bool {
	return IsCCVideoModel(model) || IsGoodPutVideoModel(model) || model == KlingVideoModel
}

func workBuddyVideoNativeModel(model string) string {
	switch model {
	case GoodPutH3Model:
		return workBuddyH3NativeModel
	case KlingVideoModel:
		return workBuddyKlingNativeModel
	default:
		return ""
	}
}

func (a *Account) isWorkBuddyVideoOnly() bool {
	if a == nil || a.Platform != PlatformOpenAI || a.Type != AccountTypeAPIKey {
		return false
	}
	// Check the two reserved aliases in the raw map in O(1). Accidentally
	// adding a text mapping must not convert a video relay into a text account.
	raw, _ := a.Credentials["model_mapping"].(map[string]any)
	h3, _ := raw[GoodPutH3Model].(string)
	kling, _ := raw[KlingVideoModel].(string)
	return h3 == workBuddyH3NativeModel || kling == workBuddyKlingNativeModel
}

func (a *Account) supportsWorkBuddyVideo() bool {
	return a.supportsWorkBuddyVideoWithKey(a != nil && strings.TrimSpace(a.GetCredential("api_key")) != "")
}

func (a *Account) supportsWorkBuddyVideoWithKey(hasKey bool) bool {
	if !a.isWorkBuddyVideoOnly() || a.Platform != PlatformOpenAI || a.Type != AccountTypeAPIKey ||
		config.WorkBuddyVideoOrigin(a.GetCredential("base_url")) == "" || !hasKey {
		return false
	}
	mapping := a.GetModelMapping()
	for model, native := range mapping {
		if workBuddyVideoNativeModel(model) == "" || workBuddyVideoNativeModel(model) != native {
			return false
		}
	}
	return len(mapping) > 0
}

func ParseKlingVideoRequest(contentType string, body []byte) (*GoodPutVideoRequest, error) {
	if len(body) > WorkBuddyVideoRequestMaxBytes {
		return nil, errors.New("request for Kling 3.0 exceeds the 4 MiB limit including encoded frames")
	}
	return parseFrameVideoRequest(contentType, body, true)
}

func klingVideoCanvasAllowed(size string) bool {
	return size == "" || size == "1280x720" || size == "720x1280" || size == "720x720"
}

// WorkBuddyVideoBody maps only the common text/frame contract. Unsupported H3
// shapes, references, or oversized bodies stay on the existing GoodPut path;
// no fields are dropped in order to manufacture an equivalent request.
func (r *GoodPutVideoRequest) WorkBuddyVideoBody() ([]byte, error) {
	p := r.payload
	wire := struct {
		Model      string `json:"model"`
		Prompt     string `json:"prompt"`
		Seconds    int    `json:"seconds"`
		Resolution string `json:"resolution"`
		Aspect     string `json:"aspect_ratio,omitempty"`
		Image      string `json:"image,omitempty"`
		LastImage  string `json:"last_image,omitempty"`
		Audio      bool   `json:"enable_audio"`
		Watermark  bool   `json:"watermark"`
		Wait       bool   `json:"wait"`
	}{Model: workBuddyVideoNativeModel(p.Model), Prompt: p.Prompt, Seconds: r.info.DurationSeconds,
		Resolution: "768P", Image: p.InputReference, Audio: true, Watermark: true}
	if p.Model == KlingVideoModel {
		wire.Resolution = "720P"
	}
	switch p.Size {
	case "", "1344x768", "1280x720":
		wire.Aspect = "16:9"
	case "768x1344", "720x1280":
		wire.Aspect = "9:16"
	case "768x768", "720x720":
		wire.Aspect = "1:1"
	default:
		return nil, errors.New("video canvas is not compatible with this route")
	}
	if wire.Model == "" || p.Seed != nil {
		return nil, errors.New("video model or seed is not compatible with this route")
	}
	for _, m := range p.Media {
		switch m.Type {
		case "first_frame":
			wire.Image = m.URL
		case "last_frame":
			wire.LastImage = m.URL
		default:
			return nil, errors.New("this video route accepts only first and last frames")
		}
	}
	// The relay exposes aspect_ratio for text-to-video. Image-to-video derives
	// framing from its input; keep both images intact rather than reshaping them.
	if wire.Image != "" {
		wire.Aspect = ""
	}
	for _, frame := range []string{wire.Image, wire.LastImage} {
		if frame != "" && !strings.HasPrefix(frame, "data:image/") && !strings.HasPrefix(frame, "https://") {
			return nil, errors.New("video frames must be HTTPS URLs or inline images")
		}
	}
	if len(wire.Image)+len(wire.LastImage)+len(wire.Prompt) >= WorkBuddyVideoRequestMaxBytes {
		return nil, errors.New("video request exceeds the 4 MiB limit including encoded frames")
	}
	body, err := json.Marshal(wire)
	if err != nil {
		return nil, err
	}
	if len(body) > WorkBuddyVideoRequestMaxBytes {
		return nil, errors.New("video request exceeds the 4 MiB limit including encoded frames")
	}
	return body, nil
}
