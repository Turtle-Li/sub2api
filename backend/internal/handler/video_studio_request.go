package handler

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	_ "golang.org/x/image/webp"
)

const VideoStudioBodyLimit = 24 << 20
const studioRefLimit = 8 << 20
const studioImageMaxPixels = 4096 * 4096

type studioReferences []string

// Do not allocate a slice proportional to an untrusted JSON array; the directory sets a hard cap.
func (r *studioReferences) UnmarshalJSON(data []byte) error {
	d := json.NewDecoder(bytes.NewReader(data))
	if tok, err := d.Token(); err != nil || tok != json.Delim('[') {
		return errors.New("参考图须为数组")
	}
	for d.More() {
		if len(*r) >= service.CCMaxReferences {
			return errors.New("参考素材数量超限")
		}
		var image string
		if err := d.Decode(&image); err != nil {
			return err
		}
		if image == "" {
			return errors.New("参考素材不能为空")
		}
		*r = append(*r, image)
	}
	_, err := d.Token()
	return err
}

type studioSubmission struct {
	ID           string              `json:"request_id"`
	Model        string              `json:"model"`
	Quote        string              `json:"quote_id"`
	Prompt       string              `json:"prompt"`
	Seconds      int                 `json:"seconds"`
	Size         string              `json:"size,omitempty"`
	Seed         *int64              `json:"seed,omitempty"`
	First        string              `json:"first_frame,omitempty"`
	Last         string              `json:"last_frame,omitempty"`
	References   studioReferences    `json:"references,omitempty"`
	Media        service.CCMediaList `json:"media,omitempty"`
	NativeSize   string              `json:"native_size,omitempty"`
	Resolution   string              `json:"resolution,omitempty"`
	Timeout      *int                `json:"timeout,omitempty"`
	Extra        string              `json:"extra,omitempty"`
	Audio        *bool               `json:"audio,omitempty"`
	Watermark    *bool               `json:"watermark,omitempty"`
	PromptExtend *bool               `json:"prompt_extend,omitempty"`
}

func (q studioSubmission) parameters() *service.VideoStudioParameters {
	var kinds []string
	for _, v := range q.References {
		kinds = append(kinds, studioMediaKind(v))
	}
	for _, v := range q.Media {
		switch v.Type {
		case "first_frame":
			q.First = v.URL
		case "last_frame":
			q.Last = v.URL
		case "reference_voice", "reference_audio":
			kinds = append(kinds, "audio")
		default:
			kinds = append(kinds, strings.TrimPrefix(v.Type, "reference_"))
		}
	}
	mode := "text"
	switch {
	case q.Last != "":
		mode = "first_last_frame"
	case q.First != "":
		mode = "first_frame"
	case len(kinds) > 0:
		mode = "references"
	}
	p := &service.VideoStudioParameters{
		MaterialMode:   mode,
		ReferenceCount: len(kinds),
		ReferenceKinds: kinds,
		Seed:           q.Seed,
		NativeSize:     q.NativeSize,
		Resolution:     q.Resolution,
		Timeout:        q.Timeout,
		HasExtra:       q.Extra != "",
		Audio:          q.Audio,
		Watermark:      q.Watermark,
		PromptExtend:   q.PromptExtend,
	}
	if q.Model == service.MuseVideoModel {
		p.DurationMode = service.VideoStudioDurationAutomatic
	} else if service.IsStudioFrameVideoModel(q.Model) {
		p.DurationMode = service.VideoStudioDurationSelectable
	}
	return p
}

func validStudioID(id string) bool {
	u, err := uuid.Parse(id)
	return err == nil && u != uuid.Nil && u.String() == id
}
func decodeStudioSubmission(raw []byte) (studioSubmission, error) {
	return decodeStudioSubmissionMode(raw, false)
}

var errStudioSeedanceConflict = errors.New("即梦 / Seedance 官方不支持在同一次请求中混用「首尾帧」与「参考图/音频/视频」：如需严格锁定首尾画面与机位，请仅上传首帧/尾帧；如需多图/音视频角色参考，请改用纯参考模式（勿传首尾帧），可在提示词中用「图1作为开场画面」弱引导。")

func (q studioSubmission) seedanceConflict() bool {
	return q.Media.FramesAndReferencesConflict(q.Model, q.First != "" || q.Last != "", len(q.References) > 0)
}

func decodeStudioSubmissionMode(raw []byte, quoteOnly bool) (studioSubmission, error) {
	var q studioSubmission
	bad := errors.New("视频请求字段无效或重复")
	if len(raw) > VideoStudioBodyLimit {
		return q, bad
	}
	if _, yes := requestmodel.ConflictingField("application/json", raw); yes {
		return q, bad
	}
	if !utf8.Valid(raw) {
		return q, bad
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	input := struct {
		*studioSubmission
		Seconds      json.RawMessage `json:"seconds"`
		Audio        studioJSONBool  `json:"audio"`
		Watermark    studioJSONBool  `json:"watermark"`
		PromptExtend studioJSONBool  `json:"prompt_extend"`
	}{studioSubmission: &q}
	if err := d.Decode(&input); err != nil || d.Decode(new(json.RawMessage)) != io.EOF {
		return q, bad
	}
	if q.seedanceConflict() {
		return q, errStudioSeedanceConflict
	}
	if !service.IsCCVideoModel(q.Model) && (q.Media != nil || len(q.References) > service.VideoStudioMaxReferences) {
		return q, bad
	}
	if q.Media != nil {
		// Reject even empty legacy fields alongside typed media, before fingerprinting.
		var legacy struct {
			First      json.RawMessage `json:"first_frame"`
			Last       json.RawMessage `json:"last_frame"`
			References json.RawMessage `json:"references"`
		}
		if json.Unmarshal(raw, &legacy) != nil || legacy.First != nil || legacy.Last != nil || legacy.References != nil || q.Media.ValidateForModel(q.Model) != nil {
			return q, bad
		}
	}
	q.Audio, q.Watermark, q.PromptExtend = input.Audio.value, input.Watermark.value, input.PromptExtend.value
	// Normalize an absent Muse duration before fingerprinting. Explicit historical seconds
	// keep the original fingerprint for receipt lookups; only new dispatches use today's catalogue.
	if input.Seconds == nil && q.Model == service.MuseVideoModel {
		q.Seconds = service.MuseVideoDefaultSeconds
	} else if len(input.Seconds) == 0 || json.Unmarshal(input.Seconds, &q.Seconds) != nil || q.Seconds < 1 {
		return q, errors.New("时长字段无效：Muse 由渠道决定，其他模型须提交正整数秒数")
	}
	q.Prompt = strings.TrimSpace(q.Prompt)
	if ((!quoteOnly || q.ID != "") && !validStudioID(q.ID)) || !service.ValidVideoStudioPrompt(q.Model, q.Prompt) || ((!quoteOnly || q.Quote != "") && len(q.Quote) != 64) || (!service.IsStudioFrameVideoModel(q.Model) && q.Model != service.MuseVideoModel) {
		return q, errors.New("请检查模型、提示词或任务标识并刷新报价")
	}
	return q, nil
}
func (q studioSubmission) fingerprint() string {
	b, _ := json.Marshal(q)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func validateStudioImage(ctx context.Context, s string) error {
	invalid := errors.New("请使用可解码的 PNG、JPEG 或 WebP 原图，单张不超过 8 MiB 和 1678 万像素")
	typ, data, ok := strings.Cut(s, ",")
	if !ok {
		return invalid
	}
	mime, ok := strings.CutPrefix(typ, "data:")
	if !ok {
		return invalid
	}
	mime, ok = strings.CutSuffix(mime, ";base64")
	if !ok || !slices.Contains([]string{"image/png", "image/jpeg", "image/webp"}, mime) || len(data) > base64.StdEncoding.EncodedLen(studioRefLimit) {
		return invalid
	}
	decoded, err := base64.StdEncoding.DecodeString(data)
	if err != nil || len(decoded) == 0 || len(decoded) > studioRefLimit {
		return invalid
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(decoded))
	if err != nil || "image/"+format != mime || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > studioImageMaxPixels/cfg.Height {
		return invalid
	}
	// One raster at a time; reserve decoder scratch as well as the largest pixel representation.
	n := int64(cfg.Width) * int64(cfg.Height) * 16
	if err := httputil.ReserveRequestBodyMemory(ctx, n); err != nil {
		return err
	}
	defer httputil.ReleaseRequestBodyMemory(ctx, n)
	if _, _, err := image.Decode(bytes.NewReader(decoded)); err != nil {
		return invalid
	}
	return nil
}
func formatVideoModelConstraintError(m service.VideoStudioModel, seconds int, size string) error {
	var parts []string
	if m.MinSeconds > 0 && m.MaxSeconds > 0 {
		if m.MinSeconds == m.MaxSeconds {
			parts = append(parts, fmt.Sprintf("支持固定时长 %ds", m.MinSeconds))
		} else {
			parts = append(parts, fmt.Sprintf("支持时长 %d-%ds", m.MinSeconds, m.MaxSeconds))
		}
	}
	if len(m.Sizes) > 0 {
		parts = append(parts, "支持画幅 "+strings.Join(m.Sizes, ", ")+"（可省略 size 使用默认画幅）")
	}
	var got []string
	if seconds > 0 && (seconds < m.MinSeconds || seconds > m.MaxSeconds) {
		got = append(got, fmt.Sprintf("当前时长 %ds", seconds))
	}
	if size != "" && len(m.Sizes) > 0 && !slices.Contains(m.Sizes, size) {
		got = append(got, fmt.Sprintf("当前画幅 %s", size))
	}
	if len(parts) == 0 && len(got) == 0 {
		return errors.New("此模型不支持所选时长或画幅")
	}
	detail := make([]string, 0, len(got)+len(parts))
	if m.ID != "" {
		detail = append(detail, "模型 "+m.ID)
	}
	detail = append(detail, got...)
	detail = append(detail, parts...)
	return errors.New("此模型不支持所选时长或画幅（" + strings.Join(detail, "；") + "）")
}

func (q studioSubmission) providerBody(ctx context.Context, m service.VideoStudioModel) ([]byte, error) {
	if q.seedanceConflict() {
		return nil, errStudioSeedanceConflict
	}
	if q.Model == service.MuseVideoModel && q.Seconds != service.MuseVideoDefaultSeconds {
		return nil, errors.New("成片时长由 Muse 渠道决定，不能自定义秒数")
	}
	if q.Model != m.ID || q.Seconds < m.MinSeconds || q.Seconds > m.MaxSeconds || (q.Size != "" && !slices.Contains(m.Sizes, q.Size)) {
		return nil, formatVideoModelConstraintError(m, q.Seconds, q.Size)
	}
	cc := service.IsCCVideoModel(q.Model)
	if q.Media != nil && (!cc || q.First != "" || q.Last != "" || len(q.References) != 0) {
		return nil, errors.New("media 仅适用于 CC 模型，且不可混用其他素材字段")
	}
	if len(q.References) > m.MaxReferences || q.Last != "" && q.First == "" || (q.First != "" || q.Last != "") && (!m.SupportsFrames || len(q.References) > 0 && !m.SupportsCombinedFramesAndReferences) {
		return nil, errors.New("请使用首帧和可选尾帧，或单独使用参考素材；两种模式不能混用")
	}
	if err := service.ValidateGoodPutVideoIntent(q.Model, q.Size, int64(q.Seconds), q.First != "" || len(q.References) > 0); err != nil {
		return nil, err
	}
	if q.Seed != nil && (!m.SupportsSeed || *q.Seed < 0 || *q.Seed > 2147483647) {
		return nil, errors.New("此模型不支持所选随机种子")
	}
	if err := q.validateBooleanOptions(m); err != nil {
		return nil, err
	}
	if err := q.validateMuseOptions(m); err != nil {
		return nil, err
	}
	if !cc {
		for _, v := range q.References {
			if err := validateStudioReference(ctx, v, m.ReferenceKinds); err != nil {
				return nil, err
			}
		}
		for _, v := range []string{q.First, q.Last} {
			if v != "" {
				if err := validateStudioImage(ctx, v); err != nil {
					return nil, err
				}
			}
		}
	}
	body := map[string]any{"model": q.Model, "prompt": q.Prompt}
	if cc {
		body["quote_id"] = q.Quote
	}
	if q.Model == service.MuseVideoModel {
		// Omit duration. Muse's adapter applies its own default; the wallet uses that same fixed basis.
		if q.NativeSize != "" {
			body["size"] = q.NativeSize
		}
		if q.Resolution != "" {
			body["resolution"] = q.Resolution
		}
		if q.Timeout != nil {
			body["timeout"] = *q.Timeout
		}
		if q.Extra != "" {
			body["extra"] = q.Extra
		}
		if q.Size != "" {
			body["aspect_ratio"] = q.Size
		}
		if len(q.References) > 0 {
			body["images"] = q.References
		}
	} else {
		body["seconds"] = q.Seconds
		if q.Size != "" {
			body["size"] = q.Size
		}
		if q.Seed != nil {
			body["seed"] = *q.Seed
		}
		if q.Audio != nil {
			body["audio"] = *q.Audio
		}
		if q.Watermark != nil {
			body["watermark"] = *q.Watermark
		}
		if q.PromptExtend != nil {
			body["prompt_extend"] = *q.PromptExtend
		}
		media := q.Media
		if q.First != "" {
			media = append(media, service.CCVideoMedia{Type: "first_frame", URL: q.First})
		}
		if q.Last != "" {
			media = append(media, service.CCVideoMedia{Type: "last_frame", URL: q.Last})
		}
		for _, v := range q.References {
			media = append(media, service.CCVideoMedia{Type: "reference_" + studioMediaKind(v), URL: v})
		}
		if cc {
			if q.Media == nil && media.ValidateForModel(q.Model) != nil {
				if m.MaxReferenceAudios == 0 && m.MaxReferenceVideos == 0 {
					if m.SupportsFrames && m.MaxReferenceImages == 0 {
						return nil, fmt.Errorf("请检查 %s 首尾帧图片（最多 2 张图片，不支持音频/视频参考）", m.Label)
					}
					return nil, fmt.Errorf("请检查 %s 参考图片数量（最多 %d 张图片，不支持音频/视频参考）", m.Label, m.MaxReferenceImages)
				}
				return nil, fmt.Errorf("请检查 %s 首尾帧与参考素材数量（最多 %d 图 / %d 音频 / %d 视频）", m.Label, m.MaxReferenceImages, m.MaxReferenceAudios, m.MaxReferenceVideos)
			}
			for _, v := range media {
				if strings.HasPrefix(v.URL, "data:image/") {
					if err := validateStudioImage(ctx, v.URL); err != nil {
						return nil, err
					}
				}
			}
		}
		if len(media) > 0 {
			body["media"] = media
		}
	}
	b, err := json.Marshal(body)
	if cc && len(b) > VideoStudioBodyLimit {
		return nil, errors.New("CC 视频请求不能超过 24 MiB")
	}
	if service.IsGoodPutVideoModel(q.Model) && len(b) > service.GoodPutVideoRequestMaxBytes {
		if service.IsGoodPutWanVideoModel(q.Model) {
			return nil, errors.New("万相视频的整个请求不能超过 8 MiB，请缩小图片")
		}
		return nil, errors.New("H3 的整个请求不能超过 8 MiB，请缩小图片")
	}
	if q.Model == service.KlingVideoModel && len(b) > service.WorkBuddyVideoRequestMaxBytes {
		return nil, errors.New("可灵 3.0 的整个请求不能超过 4 MiB，请缩小图片")
	}
	return b, err
}
