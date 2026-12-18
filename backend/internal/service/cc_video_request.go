package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/util/urlvalidator"
)

// Consume exact field names, rejecting leftovers (including fields in the wrong
// envelope). The caller has already checked duplicate keys at every depth.
type ccFields map[string]json.RawMessage

func ccObject(raw []byte, limit int) (ccFields, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return nil, errCCInvalid
	}
	f := ccFields{}
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		var value json.RawMessage
		if err != nil || !ok || len(f) >= limit || d.Decode(&value) != nil || bytes.Equal(value, []byte("null")) {
			return nil, errCCInvalid
		}
		f[name] = value
	}
	if _, err := d.Token(); err != nil || d.Decode(new(json.RawMessage)) != io.EOF {
		return nil, errCCInvalid
	}
	return f, nil
}

func (f ccFields) take(key string) json.RawMessage {
	v := f[key]
	delete(f, key)
	return v
}

// A scalar alias may confirm a value, never silently replace it.
func ccScalar[T comparable](f ccFields, dst *T, names ...string) bool {
	seen := false
	for _, name := range names {
		if raw := f.take(name); raw != nil {
			var v T
			if json.Unmarshal(raw, &v) != nil || seen && v != *dst {
				return false
			}
			*dst, seen = v, true
		}
	}
	return true
}

func parseCCFields(body []byte) (*CCVideoRequest, error) {
	f, err := ccObject(body, 16)
	r := &CCVideoRequest{}
	if err != nil || !ccScalar(f, &r.Model, "model") || !IsCCVideoModel(r.Model) || !ccScalar(f, &r.QuoteID, "quote_id") {
		return nil, errCCInvalid
	}
	input, params := f, f
	if f["input"] != nil || f["parameters"] != nil {
		input, err = ccObject(f.take("input"), 2)
		if err != nil {
			return nil, err
		}
		params, err = ccObject(f.take("parameters"), 6)
		if err != nil || len(f) != 0 {
			return nil, errCCInvalid
		}
	} else if f["media"] == nil {
		if err := r.readMediaAliases(f); err != nil {
			return nil, err
		}
	}
	if !ccScalar(input, &r.Prompt, "prompt") || !ccScalar(params, &r.Seconds, "seconds", "duration") {
		return nil, errCCInvalid
	}
	if raw := input.take("media"); raw != nil && json.Unmarshal(raw, &r.Media) != nil {
		return nil, errCCInvalid
	}
	resolution, ratio := ccDefaultResolution(r.Model), "16:9"
	hasRes, hasRatio := params["resolution"] != nil, params["ratio"] != nil || params["aspect_ratio"] != nil
	if !ccScalar(params, &r.Size, "size") || !ccScalar(params, &resolution, "resolution") || !ccScalar(params, &ratio, "ratio", "aspect_ratio") || len(input) != 0 || len(params) != 0 {
		return nil, errCCInvalid
	}
	if r.Size == "" {
		i := slices.Index(ccRatios, ratio)
		if i < 0 || i >= len(ccSizes[resolution]) {
			return nil, errCCInvalid
		}
		r.Size = ccSizes[resolution][i]
	}
	res, aspect := ccCanvas(r.Model, r.Size)
	if res == "" || hasRes && res != resolution || hasRatio && aspect != ratio {
		return nil, errCCInvalid
	}
	return r, nil
}

var ccMediaAliases = []struct {
	role  string
	limit int
	names []string
}{
	{"first_frame", 1, []string{"first_frame", "first_frame_image", "first_frame_url"}},
	{"last_frame", 1, []string{"last_frame", "last_frame_image", "last_frame_url", "end_frame_url"}},
	{"reference_image", CCMaxReferenceImages, []string{"images", "image", "images_url", "image_urls", "imageUrls", "referenceImages", "reference_image", "reference_images", "reference_image_url", "reference_images_url"}},
	{"reference_voice", CCMaxReferenceAudios, []string{"audios", "audio", "audio_url", "audio_urls", "audioUrls", "referenceAudios", "reference_audio", "reference_audios", "reference_audio_url", "reference_audios_url", "reference_voice", "reference_voices"}},
	{"reference_video", CCMaxReferenceVideos, []string{"videos", "video", "video_url", "video_urls", "videoUrls", "referenceVideos", "reference_video", "reference_videos", "reference_video_url", "reference_videos_url"}},
}

func (r *CCVideoRequest) readMediaAliases(f ccFields) error {
	for _, group := range ccMediaAliases {
		for _, key := range group.names {
			raw := f.take(key)
			if raw == nil {
				continue
			}
			var urls []string
			if raw[0] == '[' && group.limit > 1 {
				if err := ccArray(raw, group.limit, &urls); err != nil {
					return err
				}
			} else {
				var u string
				if json.Unmarshal(raw, &u) != nil {
					return errCCInvalid
				}
				urls = []string{u}
			}
			for _, u := range urls {
				r.Media = append(r.Media, CCVideoMedia{Type: group.role, URL: u})
			}
			break // Any second spelling remains an unknown field.
		}
	}
	return nil
}

// Limit allocations before decoding large, potentially hostile arrays.
func ccArray[T any](raw []byte, limit int, dst *[]T) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if tok, err := d.Token(); err != nil || tok != json.Delim('[') {
		return errCCInvalid
	}
	*dst = []T{}
	for d.More() {
		var v T
		if len(*dst) >= limit || d.Decode(&v) != nil {
			return errCCInvalid
		}
		*dst = append(*dst, v)
	}
	_, err := d.Token()
	return err
}

type CCVideoMedia goodPutVideoMedia
type CCMediaList []CCVideoMedia

func (m *CCVideoMedia) UnmarshalJSON(raw []byte) error {
	f, err := ccObject(raw, 2)
	if err != nil || !ccScalar(f, &m.Type, "type") || !ccScalar(f, &m.URL, "url") || len(f) != 0 {
		return errCCInvalid
	}
	return nil
}

func (media CCMediaList) HasVideo() bool {
	return slices.ContainsFunc(media, func(m CCVideoMedia) bool { return m.Type == "reference_video" })
}

func (media *CCMediaList) UnmarshalJSON(raw []byte) error {
	return ccArray(raw, CCMaxReferences+2, (*[]CCVideoMedia)(media))
}

var ErrCCFramesAndReferencesConflict = errors.New("first_frame/last_frame cannot be combined with reference_image/reference_voice/reference_video (including reference_audio) on Seedance; use frames only to lock the opening and ending, or references only and suggest the opening in the prompt, e.g. 图1作为开场画面")

// Check roles before decoding media or reserving funds, including Studio's legacy fields.
func (media CCMediaList) FramesAndReferencesConflict(model string, hasFrames, hasRefs bool) bool {
	spec, ok := ccModelSpecFor(model)
	if !ok || spec.SupportsCombinedFramesAndReferences || !strings.HasPrefix(model, "seedance-") {
		return false
	}
	for _, m := range media {
		switch m.Type {
		case "first_frame", "last_frame":
			hasFrames = true
		case "reference_image", "reference_voice", "reference_audio", "reference_video":
			hasRefs = true
		}
	}
	return hasFrames && hasRefs
}

// Normalise audio before counting: the two spellings share one allowance.
func (media CCMediaList) Validate() error {
	return media.ValidateForModel(CCVideoModel)
}

func (media CCMediaList) ValidateForModel(model string) error {
	if media.FramesAndReferencesConflict(model, false, false) {
		return ErrCCFramesAndReferencesConflict
	}
	supportsFrames, supportsCombined := true, true
	maxImages, maxAudios, maxVideos := CCMaxReferenceImages, CCMaxReferenceAudios, CCMaxReferenceVideos
	if spec, ok := ccModelSpecFor(model); ok {
		supportsFrames = spec.SupportsFrames
		supportsCombined = spec.SupportsCombinedFramesAndReferences
		maxImages, maxAudios, maxVideos = spec.MaxReferenceImages, spec.MaxReferenceAudios, spec.MaxReferenceVideos
	}
	// Upstream cc-kling-4.5-* documents passing first/last frames as 1-2 reference_image items;
	// accept that direct API spelling on kling-4.5 while strictly capping total images at 2
	// and forbidding mixed frames + references.
	if model == CCVideoKling45Model {
		maxImages = 2
	}
	counts := map[string]int{}
	for i, m := range media {
		kind, limit := "image", 1
		switch m.Type {
		case "first_frame", "last_frame":
			if !supportsFrames {
				return errCCInvalid
			}
		case "reference_video":
			kind, limit = "video", maxVideos
		case "reference_audio", "reference_voice":
			kind, limit = "audio", maxAudios
			media[i].Type = "reference_voice"
		case "reference_image":
			limit = maxImages
		default:
			return errCCInvalid
		}
		counts[media[i].Type]++
		if counts[media[i].Type] > limit || !goodPutVideoMediaURL(m.URL, kind) {
			return errCCInvalid
		}
		if strings.HasPrefix(m.URL, "data:") {
			if _, _, err := decodeCCMedia(m.URL); err != nil {
				return err
			}
		} else if !ccPublicURL(m.URL) {
			return errCCInvalid
		}
	}
	if counts["last_frame"] > counts["first_frame"] {
		return errCCInvalid
	}
	frameCount := counts["first_frame"] + counts["last_frame"]
	refCount := counts["reference_image"] + counts["reference_voice"] + counts["reference_video"]
	if !supportsCombined && frameCount > 0 && refCount > 0 {
		return errCCInvalid
	}
	return nil
}

// Reject alternate numeric address spellings interpreted as IPs by URL clients,
// and recheck the canonical host without the DNS root dot. Never fetch input URLs.
var ccNumericHost = regexp.MustCompile(`(?i)^(0x[0-9a-f]+|[0-9]+)(\.(0x[0-9a-f]+|[0-9]+))*$`)

func ccPublicURL(value string) bool {
	u, err := url.Parse(value)
	if err != nil || strings.ContainsAny(value, "\\ \t\r\n") {
		return false
	}
	host := strings.TrimRight(u.Hostname(), ".")
	if host == "" || strings.Contains(host, "%") || urlvalidator.IsBlockedHost(host) {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsGlobalUnicast()
	}
	return !ccNumericHost.MatchString(host)
}
