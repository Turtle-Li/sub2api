package handler

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// Decode as a value (not a pointer) so JSON null cannot masquerade as omission.
type studioJSONBool struct{ value *bool }

func (b *studioJSONBool) UnmarshalJSON(data []byte) error {
	if err := json.Unmarshal(data, &b.value); err != nil {
		return err
	}
	if b.value == nil {
		return errors.New("video option must be a JSON boolean")
	}
	return nil
}

func (q studioSubmission) validateBooleanOptions(m service.VideoStudioModel) error {
	if (q.Audio != nil && !m.SupportsAudio) || (q.Watermark != nil && !m.SupportsWatermark) || (q.PromptExtend != nil && !m.SupportsPromptExtend) {
		return errors.New("此模型不支持所选音频、水印或提示词扩写参数")
	}
	return nil
}

func (q studioSubmission) validateMuseOptions(ctx context.Context, m service.VideoStudioModel) error {
	if q.NativeSize == "" && q.Resolution == "" && q.Timeout == nil && q.Extra == "" && q.VideoMode == "" {
		return nil
	}
	v := m.MuseOptions
	if v == nil || m.ID != service.MuseVideoModel || len(q.NativeSize) > v.NativeSizeMaxBytes || (q.Size != "" && q.NativeSize != "") || len(q.Resolution) > v.ResolutionMaxBytes || len(q.Extra) > v.ExtraMaxBytes || (q.Timeout != nil && (*q.Timeout < 1 || *q.Timeout > v.TimeoutMax)) {
		return errors.New("此模型不支持所选高级参数或参数超出范围")
	}
	if q.VideoMode != "" {
		if q.VideoMode != "edit" && q.VideoMode != "extend" {
			return errors.New("video_mode 仅支持 edit（编辑）或 extend（续拍）")
		}
		hasVideo := false
		for _, ref := range q.References {
			if studioReferenceKind(ctx, m.ID, ref) == "video" {
				hasVideo = true
				break
			}
		}
		if !hasVideo {
			return errors.New("视频编辑或续拍模式须先上传参考视频")
		}
	}
	return nil
}

func studioMediaKind(data string) string {
	typ, _, _ := strings.Cut(data, ",")
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case "data:image/jpeg;base64", "data:image/png;base64", "data:image/webp;base64":
		return "image"
	case "data:video/mp4;base64", "data:video/webm;base64", "data:video/quicktime;base64":
		return "video"
	case "data:audio/mpeg;base64", "data:audio/mp3;base64", "data:audio/wav;base64", "data:audio/x-wav;base64",
		"data:audio/mp4;base64", "data:audio/m4a;base64", "data:audio/x-m4a;base64", "data:audio/aac;base64",
		"data:audio/ogg;base64", "data:audio/flac;base64", "data:audio/webm;base64":
		return "audio"
	case "data:application/pdf;base64":
		return "file"
	default:
		return ""
	}
}

func studioReferenceMaxBytes(model, kind string) int {
	if model == service.MuseVideoModel && kind == "video" {
		return studioMuseVideoRefLimit
	}
	return studioRefLimit
}

func validateStudioReference(ctx context.Context, value string, kinds []string) error {
	return validateStudioReferenceForModel(ctx, "", value, kinds)
}

func validateStudioReferenceForModel(ctx context.Context, model, value string, kinds []string) error {
	kind := studioMediaKind(value)
	if kind == "image" && (len(kinds) == 0 || slices.Contains(kinds, kind)) {
		return validateStudioImage(ctx, value)
	}
	maxBytes := studioReferenceMaxBytes(model, kind)
	invalid := errors.New("参考素材格式不受支持、内容不符或超过 8 MiB")
	if maxBytes == studioMuseVideoRefLimit {
		invalid = errors.New("参考视频格式不受支持、内容不符或超过 40 MiB")
	}
	if kind == "" || !slices.Contains(kinds, kind) {
		return invalid
	}
	head, s, _ := strings.Cut(value, ",")
	if len(s) > base64.StdEncoding.EncodedLen(maxBytes) {
		return invalid
	}
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) == 0 || len(b) > maxBytes || !service.MatchesVideoStudioMediaType(b, strings.TrimSuffix(strings.TrimPrefix(head, "data:"), ";base64")) {
		return invalid
	}
	return nil
}

// Opaque URLs have no trustworthy suffix. Only accept URLs minted for this request.
type studioAssetKindsKey struct{}
type studioAssetURIsKey struct{}

func studioReferenceKind(ctx context.Context, model, value string) string {
	if (model == service.GoodPutWan27R2VModel || model == service.MuseVideoModel) && strings.HasPrefix(value, "https://") {
		kinds, _ := ctx.Value(studioAssetKindsKey{}).(map[string]string)
		switch kinds[value] {
		case "video/mp4", "video/webm", "video/quicktime":
			return "video"
		case "image/jpeg", "image/png", "image/webp":
			return "image"
		}
	}
	return studioMediaKind(value)
}
