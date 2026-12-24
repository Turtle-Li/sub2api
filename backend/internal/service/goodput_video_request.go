package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/url"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/util/urlvalidator"
)

const (
	GoodPutH3Model     = "minimax/h3"
	GoodPutH3FastModel = "minimax/h3-fast"

	GoodPutVideoCreate  GrokMediaEndpoint = "goodput_video_create"
	GoodPutVideoStatus  GrokMediaEndpoint = "goodput_video_status"
	GoodPutVideoContent GrokMediaEndpoint = "goodput_video_content"

	OpenAIEndpointCapabilityGoodPutVideo OpenAIEndpointCapability = "goodput_video"
	GoodPutVideoRequestMaxBytes                                   = 8 << 20
	goodPutVideoOrigin                                            = "https://api.goodputai.cn"
)

func (e GrokMediaEndpoint) IsGoodPutVideo() bool {
	return e == GoodPutVideoCreate || e == GoodPutVideoStatus || e == GoodPutVideoContent
}

func IsGoodPutVideoModel(model string) bool {
	return IsGoodPutWanVideoModel(model) || isGoodPutH3VideoModel(model)
}

func isGoodPutH3VideoModel(model string) bool {
	return model == GoodPutH3Model || model == GoodPutH3FastModel
}

func isGoodPutWalletGroup(group *Group) bool {
	return group != nil && group.Platform == PlatformOpenAI && !group.IsSubscriptionType() &&
		group.ModelAllowlist.Enabled && len(group.ModelAllowlist.Models) > 0
}

func IsGoodPutVideoGroup(group *Group) bool {
	if IsGoodPutWanVideoGroup(group) {
		return true
	}
	if !isGoodPutWalletGroup(group) {
		return false
	}
	return onlyVideoFamily(group.ModelAllowlist.Models, "h3")
}

func (a *Account) supportsGoodPutVideo() bool {
	if a.Platform != PlatformOpenAI || a.Type != AccountTypeAPIKey {
		return false
	}
	if !isGoodPutOriginURL(a.GetCredential("base_url")) {
		return false
	}
	mapping := a.GetModelMapping()
	hasVideo := false
	for model, target := range mapping {
		if IsGoodPutVideoModel(model) && target == model {
			hasVideo = true
			continue
		}
		if isGoodPutWanImageMapping(model, target) {
			continue
		}
		return false
	}
	return hasVideo
}

type goodPutVideoMedia struct {
	Type string `json:"type"`
	URL  string `json:"url"`
}

type GoodPutVideoRequest struct {
	payload goodPutVideoPayload
	info    GrokMediaRequestInfo
}

type goodPutVideoPayload struct {
	Model          string              `json:"model"`
	Prompt         string              `json:"prompt"`
	Seconds        json.Number         `json:"seconds"`
	Size           string              `json:"size,omitempty"`
	Seed           *int64              `json:"seed,omitempty"`
	InputReference string              `json:"input_reference,omitempty"`
	Media          []goodPutVideoMedia `json:"media,omitempty"`
	Audio          *bool               `json:"audio,omitempty"`
	Watermark      *bool               `json:"watermark,omitempty"`
	PromptExtend   *bool               `json:"prompt_extend,omitempty"`
}

func (r *GoodPutVideoRequest) Info() GrokMediaRequestInfo { return r.info }

// ValidateGoodPutVideoIntent restricts new submissions, not historical receipts or billing.
// The standard four-second landscape text order was rejected twice by the provider;
// neither other canvases nor reference-backed orders were shown to be affected.
func ValidateGoodPutVideoIntent(model, size string, seconds int64, hasMedia bool) error {
	return ValidateGoodPutVideoIntentWithMedia(model, size, seconds, hasMedia, false)
}
func ValidateGoodPutVideoIntentWithMedia(model, size string, seconds int64, hasMedia, hasVideo bool) error {
	if model == GoodPutWan27R2VModel && hasVideo && seconds > goodPutWan27R2VWithVideoMaxSeconds {
		return errors.New("万相 2.7 参考生视频包含参考视频时，生成时长上限为 10 秒（仅参考图片时最高 15 秒）")
	}
	if model == GoodPutH3Model && size == "1344x768" && seconds == 4 && !hasMedia {
		return errors.New("标准 H3 暂不支持 1344×768 的 4 秒纯文字请求；请选择 5 秒或更长时长后重新确认报价")
	}
	if spec, ok := goodPutWanSpec(model); ok {
		if spec.requireFirstFrame && !hasMedia {
			return errors.New("万相 2.7 图生视频必须上传首帧图片")
		}
		if spec.requireReferences && !hasMedia {
			return errors.New("万相 2.7 参考生视频必须上传至少一个参考素材")
		}
	}
	return nil
}

func ParseGoodPutVideoRequest(contentType string, body []byte) (*GoodPutVideoRequest, error) {
	return parseFrameVideoRequest(contentType, body, false)
}

func parseFrameVideoRequest(contentType string, body []byte, kling bool) (*GoodPutVideoRequest, error) {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil || mediaType != "application/json" {
		return nil, errors.New("video requests require application/json; use media URLs or inline data URLs for references")
	}
	if len(body) > GoodPutVideoRequestMaxBytes {
		return nil, errors.New("video request exceeds the media size limit")
	}
	var req goodPutVideoPayload
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
		return nil, errors.New("invalid video request fields")
	}
	if kling && req.Model != KlingVideoModel {
		return nil, errors.New("model must be kling-video-v3")
	}
	if !kling && !IsGoodPutVideoModel(req.Model) {
		return nil, errors.New("请选择支持的视频模型")
	}
	req.Prompt = strings.TrimSpace(req.Prompt)
	if req.Prompt == "" {
		return nil, errors.New("prompt is required")
	}
	if req.Seconds == "" {
		req.Seconds = "5"
		if spec, ok := goodPutWanSpec(req.Model); ok {
			req.Seconds = json.Number(strconv.Itoa(spec.defaultSeconds))
		}
	}
	if IsGoodPutWanVideoModel(req.Model) {
		return parseGoodPutWanVideo(req)
	}
	if req.Audio != nil || req.Watermark != nil || req.PromptExtend != nil {
		return nil, errors.New("audio, watermark, and prompt_extend are supported only by Wan video models")
	}
	seconds, err := req.Seconds.Int64()
	fast := req.Model == GoodPutH3FastModel
	minimum := int64(4)
	if fast || kling {
		minimum = 5
	}
	if err != nil || seconds < minimum || seconds > 15 {
		if kling {
			return nil, errors.New("seconds for Kling 3.0 must be an integer from 5 to 15")
		}
		if fast {
			return nil, errors.New("H3 Fast seconds must be an integer from 5 to 15")
		}
		return nil, errors.New("H3 seconds must be an integer from 4 to 15")
	}
	if fast && seconds == 15 {
		// Ask for the documented billable duration directly rather than relying on automatic clamping.
		req.Seconds = "14"
		seconds = 14
	}
	if req.Seed != nil {
		if !fast {
			return nil, errors.New("seed is supported only by H3 Fast")
		}
		if *req.Seed < 0 || *req.Seed > 1<<31-1 {
			return nil, errors.New("H3 Fast seed must be an integer from 0 to 2147483647")
		}
	}
	if kling && !klingVideoCanvasAllowed(req.Size) {
		return nil, errors.New("size does not match a supported Kling 3.0 canvas")
	}
	if !kling && !goodPutVideoCanvasAllowed(req.Size, fast) {
		return nil, errors.New("当前模型不支持此画面尺寸")
	}
	images, err := goodPutVideoReferenceImages(req)
	if err != nil {
		return nil, err
	}
	if err := ValidateGoodPutVideoIntent(req.Model, req.Size, seconds, req.InputReference != "" || len(req.Media) > 0); err != nil {
		return nil, err
	}
	parsed := &GoodPutVideoRequest{payload: req, info: GrokMediaRequestInfo{
		Model: req.Model, Prompt: req.Prompt, Size: req.Size, N: 1, InputImageURLs: images,
		Resolution: VideoBillingResolution720P, DurationSeconds: int(seconds),
	}}
	if kling {
		if _, err := parsed.WorkBuddyVideoBody(); err != nil {
			return nil, err
		}
	}
	return parsed, nil
}

func goodPutVideoCanvasAllowed(size string, fast bool) bool {
	switch size {
	case "", "1344x768", "768x1344":
		return true
	case "1536x672", "1024x768", "768x768", "768x1024":
		return !fast
	default:
		return false
	}
}

func goodPutVideoReferenceImages(req goodPutVideoPayload) ([]string, error) {
	var images []string
	var first, last, references int
	if req.InputReference != "" {
		if !goodPutVideoMediaURL(req.InputReference, "image") {
			return nil, errors.New("input_reference must be a public URL or an inline image data URL")
		}
		first++
		images = append(images, req.InputReference)
	}
	for _, media := range req.Media {
		kind := "image"
		switch media.Type {
		case "first_frame":
			first++
		case "last_frame":
			last++
		case "reference_image", "reference_audio", "reference_video":
			kind = strings.TrimPrefix(media.Type, "reference_")
			references++
		default:
			return nil, errors.New("不支持此参考素材类型")
		}
		if !goodPutVideoMediaURL(media.URL, kind) {
			return nil, errors.New("media requires a public URL or a matching inline data URL")
		}
		if kind == "image" {
			images = append(images, media.URL)
		}
	}
	if first > 1 || last > 1 || (last > 0 && first == 0) || (references > 0 && first+last > 0) {
		return nil, errors.New("provide a first frame and optional last frame, or reference assets, but do not mix them")
	}
	return images, nil
}

func goodPutVideoMediaURL(value, kind string) bool {
	if strings.HasPrefix(value, "data:"+kind+"/") {
		before, data, found := strings.Cut(value, ",")
		return found && strings.HasSuffix(before, ";base64") && data != ""
	}
	u, err := url.Parse(value)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && !urlvalidator.IsBlockedHost(u.Hostname()) && u.User == nil && u.Fragment == ""
}
