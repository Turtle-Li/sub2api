package commands

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/cli/internal/client"
)

type videoReference struct{ kind, path string }

type ccCLILimits struct {
	supportsFrames, supportsCombined bool
	minSeconds, maxSeconds           int
	images, audios, videos           int
	mediaImageAliasMax               int
}

var ccCLIModelLimits = map[string]ccCLILimits{
	"seedance-2.5":          {supportsFrames: true, supportsCombined: false, minSeconds: 5, maxSeconds: 30, images: 30, audios: 10, videos: 10},
	"seedance-2.5-portrait": {supportsFrames: true, supportsCombined: false, minSeconds: 5, maxSeconds: 30, images: 30, audios: 10, videos: 10},
	"seedance-2.5-flash":    {supportsFrames: true, supportsCombined: false, minSeconds: 5, maxSeconds: 30, images: 10, audios: 5, videos: 5},
	"seedance-2.0":          {supportsFrames: true, supportsCombined: false, minSeconds: 4, maxSeconds: 15, images: 9, audios: 3, videos: 3},
	"seedance-2.0-fast":     {supportsFrames: true, supportsCombined: false, minSeconds: 4, maxSeconds: 15, images: 9, audios: 3, videos: 3},
	"seedance-2.0-mini":     {supportsFrames: true, supportsCombined: false, minSeconds: 4, maxSeconds: 15, images: 9, audios: 3, videos: 0},
	"kling-4.5":             {supportsFrames: true, supportsCombined: false, minSeconds: 4, maxSeconds: 45, images: 0, audios: 0, videos: 0, mediaImageAliasMax: 2},
	"kling-4.5-ref":         {supportsFrames: false, supportsCombined: false, minSeconds: 4, maxSeconds: 45, images: 6, audios: 0, videos: 0},
}

var numericVideoHost = regexp.MustCompile(`(?i)^(0x[0-9a-f]+|[0-9]+)(\.(0x[0-9a-f]+|[0-9]+))*$`)

// Do not fetch remote media or infer a role from a signed URL's extension.
func publicVideoURL(value string) bool {
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Fragment != "" || strings.ContainsAny(value, "\\ \t\n\r") {
		return false
	}
	host := strings.TrimRight(strings.ToLower(u.Hostname()), ".")
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.Contains(host, "%") {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		v4 := ip.To4()
		return ip.IsGlobalUnicast() && !ip.IsPrivate() && !(v4 != nil && v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127)
	}
	return !numericVideoHost.MatchString(host)
}

func isDigitalAssetURI(value string) bool {
	trimmed := strings.TrimSpace(value)
	return strings.HasPrefix(trimmed, "asset://") && len(trimmed) > len("asset://") && !strings.ContainsAny(trimmed, " \t\r\n")
}

func (r videoReference) input(supportsMedia bool) (string, error) {
	if isDigitalAssetURI(r.path) {
		return strings.TrimSpace(r.path), nil
	}
	if strings.Contains(r.path, "://") {
		if !supportsMedia || !publicVideoURL(r.path) {
			return "", errors.New("expected a public HTTP(S) URL for a model supporting typed media, an asset://<id>[#<slot>] URI, or a local media file")
		}
		return r.path, nil
	}
	return r.dataURL()
}

func validateDecodedImageBytes(b []byte, expectedMime string) error {
	switch expectedMime {
	case "image/png", "image/jpeg":
		cfg, format, err := image.DecodeConfig(bytes.NewReader(b))
		if err != nil || "image/"+format != expectedMime || cfg.Width < 1 || cfg.Height < 1 {
			return fmt.Errorf("invalid or truncated %s image", expectedMime)
		}
		if _, _, err := image.Decode(bytes.NewReader(b)); err != nil {
			return fmt.Errorf("invalid or corrupted %s image: %w", expectedMime, err)
		}
		return nil
	case "image/webp":
		if len(b) < 20 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WEBP" {
			return errors.New("invalid or truncated image/webp image")
		}
		riffLen := int(binary.LittleEndian.Uint32(b[4:8])) + 8
		if riffLen < 20 || riffLen > len(b) {
			return errors.New("invalid or truncated image/webp container")
		}
		offset := 12
		hasImageChunk := false
		for offset+8 <= riffLen {
			chunk := string(b[offset : offset+4])
			chunkLen := int(binary.LittleEndian.Uint32(b[offset+4 : offset+8]))
			dataStart := offset + 8
			if chunkLen < 0 || dataStart+chunkLen > riffLen {
				return errors.New("truncated image/webp chunk")
			}
			switch chunk {
			case "VP8 ", "VP8L", "ANMF":
				if chunkLen > 0 {
					hasImageChunk = true
				}
			}
			step := chunkLen
			if step%2 == 1 {
				step++
			}
			offset = dataStart + step
		}
		if !hasImageChunk {
			return errors.New("image/webp missing image data chunk")
		}
		return nil
	default:
		return fmt.Errorf("unsupported image MIME %q", expectedMime)
	}
}

func detectAndValidateMediaBytes(b []byte, label string) (string, error) {
	if len(b) == 0 {
		return "", fmt.Errorf("media input %q is empty", label)
	}
	ct := http.DetectContentType(b)
	switch {
	case len(b) >= 12 && string(b[4:8]) == "ftyp":
		brand := string(b[8:12])
		switch brand {
		case "qt  ", "M4A ", "M4B ", "heic", "heix", "hevc", "hevx", "heim", "heis", "mif1", "msf1", "heif", "avif", "avis":
			return "", fmt.Errorf("unsupported video input format for %q", label)
		}
		if strings.HasPrefix(brand, "3g") {
			return "", fmt.Errorf("unsupported 3GPP input %q", label)
		}
		ct = "video/mp4"
	case bytes.HasPrefix(b, []byte("\x1a\x45\xdf\xa3")):
		ct = "video/webm"
	case len(b) >= 2 && b[0] == 0xff && (b[1] == 0xfb || b[1] == 0xf3 || b[1] == 0xf2):
		ct = "audio/mpeg"
	case ct == "audio/wave":
		ct = "audio/wav"
	case bytes.HasPrefix(b, []byte("%PDF-")):
		ct = "application/pdf"
	}
	switch ct {
	case "image/png", "image/jpeg", "image/webp":
		if err := validateDecodedImageBytes(b, ct); err != nil {
			return "", fmt.Errorf("invalid image input %q: %w", label, err)
		}
		return ct, nil
	case "audio/wav", "audio/mpeg", "video/mp4", "video/webm", "application/pdf":
		return ct, nil
	default:
		return "", fmt.Errorf("unsupported media input %q (detected %s)", label, ct)
	}
}

// Match Video Studio's data URL types. A filename alone cannot establish the
// kind: a reference video changes which tariff is quoted.
func (r videoReference) dataURL() (string, error) {
	f, err := os.Open(r.path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	const limit = 8 << 20
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return "", err
	}
	if len(b) == 0 || len(b) > limit {
		return "", fmt.Errorf("video input %q must be nonempty and at most 8 MiB", r.path)
	}
	ct, err := detectAndValidateMediaBytes(b, r.path)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(ct, r.kind+"/") || (r.kind == "file" && ct == "application/pdf") {
		return "data:" + ct + ";base64," + base64.StdEncoding.EncodeToString(b), nil
	}
	return "", fmt.Errorf("unsupported %s reference %q (detected %s)", r.kind, r.path, ct)
}

// Check the requested roles before reading local files or creating a quote.
func mixedVideoMedia(payload map[string]any, first, last string, refs []videoReference) bool {
	start, _ := payload["first_frame"].(string)
	end, _ := payload["last_frame"].(string)
	materials, _ := payload["references"].([]any)
	hasFrames := first != "" || last != "" || start != "" || end != ""
	hasRefs := len(refs)+len(materials) > 0
	media, _ := payload["media"].([]any)
	for _, item := range media {
		m, _ := item.(map[string]any)
		switch m["type"] {
		case "first_frame", "last_frame":
			hasFrames = true
		case "reference_image", "reference_audio", "reference_voice", "reference_video":
			hasRefs = true
		}
	}
	return hasFrames && hasRefs
}

func (lim videoLimits) addVideoMedia(payload map[string]any, first, last string, refs []videoReference) error {
	characterCount := 0
	switch cast := payload["characters"].(type) {
	case []string:
		characterCount = len(cast)
	case []any:
		characterCount = len(cast)
	}
	modelName, _ := payload["model"].(string)
	if isNativeLongClipDigitalHuman(modelName) {
		size, _ := payload["size"].(string)
		crop, _ := payload["crop_mode"].(string)
		size = strings.ToLower(strings.TrimSpace(size))
		if size != "" && size != "1080p" && !(canonicalDigitalHumanModel(modelName) == "nova" && (size == "540p" || size == "720p")) {
			return errors.New("unsupported --size: Nova accepts 540p, 720p or 1080p; Aria accepts 1080p only")
		}
		if crop != "" && crop != "none" {
			return errors.New("Nova and Aria preserve source framing; omit --crop-mode or use none")
		}
	}
	isMuse := modelName == "muse-video"
	if isMuse && !lim.supportsFrames && (first != "" || last != "" || payload["first_frame"] != nil || payload["last_frame"] != nil) {
		return errors.New("muse-video does not support --first-frame/--last-frame; use --ref-image (first image guides opening frame) or --ref-video with --video-mode extend")
	}
	if !isMuse {
		for _, ref := range refs {
			if ref.kind == "file" {
				return errors.New("--ref-file (PDF) is only supported for muse-video")
			}
		}
	}
	if !lim.supportsCombined && mixedVideoMedia(payload, first, last, refs) {
		if _, known := ccCLIModelLimits[modelName]; known && strings.HasPrefix(modelName, "seedance-") {
			return errors.New("即梦 / Seedance 官方不支持首尾帧与参考素材混用。锁定首尾画面请只传 --first-frame 和可选的 --last-frame；多图/音视频参考请只传 --ref-image、--ref-audio 或 --ref-video，可在 --prompt 中用「图1作为开场画面」弱引导。")
		}
		return errors.New("cannot mix frames with references for this model")
	}
	if lim.maxPromptChars > 0 {
		prompt, _ := payload["prompt"].(string)
		if !utf8.ValidString(prompt) || utf8.RuneCountInString(prompt) > lim.maxPromptChars || (!lim.promptOptional && strings.TrimSpace(prompt) == "") {
			if lim.promptOptional {
				return fmt.Errorf("%s prompt must be valid UTF-8 and at most %d characters", modelName, lim.maxPromptChars)
			}
			return fmt.Errorf("%s requires a prompt of 1–%d characters", modelName, lim.maxPromptChars)
		}
	}
	if raw, exists := payload["media"]; exists {
		media, ok := raw.([]any)
		if !lim.supportsMedia || !ok || first != "" || last != "" || len(refs) != 0 {
			return errors.New("media requires a model supporting typed media and cannot be combined with media flags")
		}
		for _, key := range []string{"first_frame", "last_frame", "references"} {
			if _, exists := payload[key]; exists {
				return errors.New("media cannot be combined with legacy media fields")
			}
		}
		return lim.validateVideoMedia(modelName, media, characterCount)
	}
	for key, path := range map[string]string{"first_frame": first, "last_frame": last} {
		if path == "" {
			continue
		}
		if _, exists := payload[key]; exists {
			return fmt.Errorf("%s already specified by --file", key)
		}
		url, err := (videoReference{"image", path}).input(lim.supportsMedia)
		if err != nil {
			return err
		}
		payload[key] = url
	}
	materials, ok := payload["references"].([]any)
	if !ok && payload["references"] != nil {
		return errors.New("references must be a JSON array")
	}
	limit := lim.maxReferences
	if len(materials)+len(refs) > limit {
		if limit == 0 && lim.supportsFrames {
			return errors.New("this model only supports --first-frame/--last-frame")
		}
		return fmt.Errorf("at most %d video references are allowed", limit)
	}
	start, _ := payload["first_frame"].(string)
	end, _ := payload["last_frame"].(string)
	if start == "" && end != "" {
		return errors.New("--last-frame requires --first-frame")
	}
	if !lim.supportsFrames && (start != "" || end != "") {
		return errors.New("this model does not support --first-frame or --last-frame; use --ref-image instead")
	}
	var media []any
	remote, total := false, 0
	add := func(role, value string) {
		remote = remote || !strings.HasPrefix(value, "data:")
		total += len(value)
		media = append(media, map[string]any{"type": role, "url": value})
	}
	if lim.supportsMedia || lim.perKind {
		if start != "" {
			add("first_frame", start)
		}
		if end != "" {
			add("last_frame", end)
		}
		for _, item := range materials {
			value, _ := item.(string)
			if !strings.HasPrefix(value, "data:") {
				return errors.New("use typed media for public URLs in --file")
			}
			kind, _, _ := strings.Cut(strings.TrimPrefix(value, "data:"), "/")
			add("reference_"+kind, value)
		}
	}
	for _, ref := range refs {
		url, err := ref.input(lim.supportsMedia)
		if err != nil {
			return err
		}
		if lim.supportsMedia || lim.perKind {
			add("reference_"+ref.kind, url)
			if total > 24<<20 {
				return errors.New("video payload exceeds the 24 MiB Studio request limit")
			}
		}
		materials = append(materials, url)
	}
	if lim.supportsMedia || lim.perKind {
		if err := lim.validateVideoMedia(modelName, media, characterCount); err != nil {
			return err
		}
	}
	if (remote || isDigitalHumanCLIModel(modelName)) && lim.supportsMedia {
		delete(payload, "first_frame")
		delete(payload, "last_frame")
		delete(payload, "references")
		if len(media) > 0 {
			payload["media"] = media
		}
	} else if len(refs) > 0 {
		payload["references"] = materials
	}
	if rawMode, exists := payload["video_mode"]; exists {
		modeStr, ok := rawMode.(string)
		if !ok {
			return errors.New("video_mode must be a string (edit or extend)")
		}
		mode := strings.ToLower(strings.TrimSpace(modeStr))
		if mode == "" {
			delete(payload, "video_mode")
		} else {
			if !isMuse {
				return errors.New("--video-mode is only supported for muse-video")
			}
			if mode != "edit" && mode != "extend" {
				return errors.New("--video-mode must be edit or extend")
			}
			hasVideoRef := false
			for _, ref := range refs {
				if ref.kind == "video" {
					hasVideoRef = true
					break
				}
			}
			for _, item := range materials {
				if hasVideoRef {
					break
				}
				if s, ok := item.(string); ok && (strings.HasPrefix(s, "data:video/mp4;base64,") || strings.HasPrefix(s, "data:video/webm;base64,")) {
					hasVideoRef = true
					break
				}
			}
			if !hasVideoRef {
				return errors.New("--video-mode (edit/extend) requires at least one --ref-video")
			}
			payload["video_mode"] = mode
		}
	}
	return nil
}

func (lim videoLimits) validateVideoMedia(modelName string, media []any, characterCount int) error {
	if isDigitalHumanCLIModel(modelName) {
		if characterCount > 0 {
			if characterCount != 1 || len(media) != 1 {
				return errors.New("数字人需要一个角色和一条驱动音频")
			}
			m, _ := media[0].(map[string]any)
			if m["type"] != "reference_voice" && m["type"] != "reference_audio" {
				return errors.New("请使用 --ref-audio 指定驱动音频")
			}
		} else if err := validateDigitalHumanMedia(modelName, media); err != nil {
			return err
		}
	}
	return validateCCMedia(media, lim)
}

func validateCCMedia(media []any, lim videoLimits) error {
	frameCap := 0
	if lim.supportsFrames {
		frameCap = 1
	}
	imageCap := lim.images
	if lim.mediaImageAliasMax > imageCap {
		imageCap = lim.mediaImageAliasMax
	}
	limits := map[string]int{"first_frame": frameCap, "last_frame": frameCap, "reference_image": imageCap, "reference_voice": lim.audios, "reference_video": lim.videos}
	framesUsed, refsUsed := 0, 0
	for _, item := range media {
		m, _ := item.(map[string]any)
		role, _ := m["type"].(string)
		value, _ := m["url"].(string)
		if role == "reference_audio" {
			role = "reference_voice"
			m["type"] = role
		}
		if len(m) != 2 || limits[role] == 0 || (!strings.HasPrefix(value, "data:") && !publicVideoURL(value) && !isDigitalAssetURI(value)) {
			return fmt.Errorf("invalid CC video media: use public URLs, asset://<id>[#<slot>] URIs, or data URLs, at most %d images, %d audios and %d videos", imageCap, lim.audios, lim.videos)
		}
		limits[role]--
		if role == "first_frame" || role == "last_frame" {
			framesUsed++
		} else {
			refsUsed++
		}
	}
	if refsUsed > max(lim.maxReferences, lim.mediaImageAliasMax) {
		return fmt.Errorf("at most %d video references are allowed", lim.maxReferences)
	}
	if limits["last_frame"] < limits["first_frame"] {
		return errors.New("last_frame requires first_frame")
	}
	if !lim.supportsCombined && framesUsed > 0 && refsUsed > 0 {
		return errors.New("cannot mix frames with references for this model")
	}
	return nil
}

func validateDigitalHumanMedia(modelName string, media []any) error {
	var videos, images, audios int
	for _, item := range media {
		m, _ := item.(map[string]any)
		role, _ := m["type"].(string)
		switch role {
		case "reference_video":
			videos++
		case "reference_image":
			images++
		case "reference_audio", "reference_voice":
			audios++
		}
	}
	if audios != 1 {
		return errors.New("digital human models require exactly 1 driving audio via --ref-audio (file, asset:// URI, or HTTPS URL)")
	}
	if isPortraitOnlyDigitalHuman(modelName) && (videos != 0 || images != 1) {
		return errors.New("Nova requires exactly one portrait (--ref-image), not a video plate")
	}
	if canonicalDigitalHumanModel(modelName) == "echo" && images > 0 {
		return errors.New("Echo only supports video plates (--ref-video); use Pulse, Aura, Nova or Aria for single-photo input")
	}
	if videos+images != 1 {
		return errors.New("digital human models require either 1 video plate (--ref-video) or 1 portrait image (--ref-image), not both")
	}
	return nil
}

func videoRequestError(err error) error {
	var apiErr *client.APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusConflict && apiErr.RetryPolicy != "poll_only" && !strings.HasPrefix(apiErr.Code, "IDEMPOTENCY_") {
		apiErr.Message += "; not retried. Check the original job first; run `ttapi video quote` and confirm a fresh quote before any new submission"
	}
	return err
}

var (
	minimalQuotePNGBase64 = func() string {
		img := image.NewRGBA(image.Rect(0, 0, 1, 1))
		img.SetRGBA(0, 0, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			panic(err)
		}
		return base64.StdEncoding.EncodeToString(buf.Bytes())
	}()
	// Minimal valid 46-byte PCM WAV (1 channel, 8kHz, 16-bit, 1 silent sample).
	minimalQuoteWAVBase64 = base64.StdEncoding.EncodeToString([]byte{
		'R', 'I', 'F', 'F', 38, 0, 0, 0,
		'W', 'A', 'V', 'E',
		'f', 'm', 't', ' ', 16, 0, 0, 0,
		1, 0, 1, 0,
		0x40, 0x1f, 0, 0,
		0x80, 0x3e, 0, 0,
		2, 0, 16, 0,
		'd', 'a', 't', 'a', 2, 0, 0, 0,
		0, 0,
	})
	minimalQuoteMP3Base64  = base64.StdEncoding.EncodeToString([]byte{0xff, 0xfb, 0x90, 0x00})
	minimalQuoteMP4Base64  = base64.StdEncoding.EncodeToString([]byte{0x00, 0x00, 0x00, 0x14, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0x00, 0x00, 0x02, 0x00, 'i', 's', 'o', 'm'})
	minimalQuoteWebMBase64 = base64.StdEncoding.EncodeToString([]byte{0x1a, 0x45, 0xdf, 0xa3, 0x01, 0x00, 0x00, 0x00})
	minimalQuotePDFBase64  = base64.StdEncoding.EncodeToString([]byte("%PDF-1.4\n%%EOF\n"))
)

func lightweightMediaQuoteDataURL(raw string) (string, error) {
	if !strings.HasPrefix(raw, "data:") {
		return raw, nil
	}
	head, encoded, ok := strings.Cut(raw, ",")
	if !ok || !strings.HasSuffix(head, ";base64") {
		return "", errors.New("invalid inline media data URL (expected data:<mime>;base64,...)")
	}
	mimeType := strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(head, "data:"), ";base64"))
	if mimeType == "audio/wave" {
		mimeType = "audio/wav"
	}
	const limit = 8 << 20
	if len(encoded) == 0 || len(encoded) > base64.StdEncoding.EncodedLen(limit) {
		return "", fmt.Errorf("inline %s media must be nonempty and at most 8 MiB", mimeType)
	}
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(decoded) == 0 || len(decoded) > limit {
		return "", fmt.Errorf("invalid base64 payload for inline %s media", mimeType)
	}
	actual, err := detectAndValidateMediaBytes(decoded, mimeType)
	if err != nil {
		return "", err
	}
	if actual != mimeType {
		return "", fmt.Errorf("inline media MIME mismatch: declared %s, detected %s", mimeType, actual)
	}
	switch mimeType {
	case "image/png", "image/jpeg", "image/webp":
		return "data:image/png;base64," + minimalQuotePNGBase64, nil
	case "audio/wav":
		return "data:audio/wav;base64," + minimalQuoteWAVBase64, nil
	case "audio/mpeg":
		return "data:audio/mpeg;base64," + minimalQuoteMP3Base64, nil
	case "video/mp4":
		return "data:video/mp4;base64," + minimalQuoteMP4Base64, nil
	case "video/webm":
		return "data:video/webm;base64," + minimalQuoteWebMBase64, nil
	case "application/pdf":
		return "data:application/pdf;base64," + minimalQuotePDFBase64, nil
	default:
		return "", fmt.Errorf("unsupported inline media MIME %q", mimeType)
	}
}

// lightweightVideoQuotePayload validates the full original payload size and
// every inline data: media blob before cloning payload for /video/jobs/quote
// with minimal valid placeholders (<100 B each). Original submit bytes are
// never mutated, and corrupted or oversized inputs fail locally before quote.
func lightweightVideoQuotePayload(payload map[string]any) (map[string]any, error) {
	fullBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	if len(fullBytes) > 24<<20 {
		return nil, errors.New("video payload exceeds the 24 MiB Studio request limit")
	}
	modelName, _ := payload["model"].(string)
	_, hasSeconds := payload["seconds"]
	preserveAudioForDuration := isDigitalHumanCLIModel(modelName) && !hasSeconds

	out := make(map[string]any, len(payload))
	for k, v := range payload {
		if k == "request_id" || k == "quote_id" {
			continue
		}
		switch k {
		case "first_frame", "last_frame":
			if s, ok := v.(string); ok {
				slim, err := lightweightMediaQuoteDataURL(s)
				if err != nil {
					return nil, fmt.Errorf("%s: %w", k, err)
				}
				out[k] = slim
				continue
			}
		case "references":
			if list, ok := v.([]any); ok {
				cloned := make([]any, len(list))
				for i, item := range list {
					if s, ok := item.(string); ok {
						if preserveAudioForDuration && strings.HasPrefix(s, "data:audio/") {
							cloned[i] = s
							continue
						}
						slim, err := lightweightMediaQuoteDataURL(s)
						if err != nil {
							return nil, fmt.Errorf("references[%d]: %w", i, err)
						}
						cloned[i] = slim
					} else {
						cloned[i] = item
					}
				}
				out[k] = cloned
				continue
			}
		case "media":
			if list, ok := v.([]any); ok {
				cloned := make([]any, len(list))
				for i, item := range list {
					if m, ok := item.(map[string]any); ok {
						role, _ := m["type"].(string)
						entry := make(map[string]any, len(m))
						for mk, mv := range m {
							if mk == "url" {
								if s, ok := mv.(string); ok {
									if preserveAudioForDuration && (role == "reference_audio" || role == "reference_voice") && strings.HasPrefix(s, "data:audio/") {
										entry[mk] = s
										continue
									}
									slim, err := lightweightMediaQuoteDataURL(s)
									if err != nil {
										return nil, fmt.Errorf("media[%d]: %w", i, err)
									}
									entry[mk] = slim
									continue
								}
							}
							entry[mk] = mv
						}
						cloned[i] = entry
					} else {
						cloned[i] = item
					}
				}
				out[k] = cloned
				continue
			}
		}
		out[k] = v
	}
	return out, nil
}

// lightweightImageQuoteBody checks the raw request body size limit (<=24 MiB)
// and validates every inline reference_images[].data payload (base64, <=10 MiB,
// required string mime_type matching actual MIME, and full image decode) before
// replacing it with a minimal 1x1 PNG for /image/jobs/quote.
func lightweightImageQuoteBody(body []byte) ([]byte, error) {
	if len(body) > 24<<20 {
		return nil, errors.New("image payload exceeds the 24 MiB request limit")
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil || payload == nil {
		return body, nil
	}
	items, ok := payload["items"].([]any)
	if !ok || len(items) == 0 {
		return body, nil
	}
	changed := false
	for itemIdx, rawItem := range items {
		item, ok := rawItem.(map[string]any)
		if !ok {
			continue
		}
		refs, ok := item["reference_images"].([]any)
		if !ok || len(refs) == 0 {
			continue
		}
		for refIdx, rawRef := range refs {
			ref, ok := rawRef.(map[string]any)
			if !ok {
				continue
			}
			data, _ := ref["data"].(string)
			if strings.TrimSpace(data) == "" || isDigitalAssetURI(data) {
				continue
			}
			declared, ok := ref["mime_type"].(string)
			if !ok || strings.TrimSpace(declared) == "" {
				return nil, fmt.Errorf("items[%d].reference_images[%d]: missing or non-string mime_type", itemIdx, refIdx)
			}
			decoded, decErr := decodeBase64Flexible(data)
			if decErr != nil || len(decoded) == 0 || len(decoded) > 10<<20 {
				return nil, fmt.Errorf("items[%d].reference_images[%d]: invalid or oversized base64 image data", itemIdx, refIdx)
			}
			actual, err := detectAndValidateMediaBytes(decoded, fmt.Sprintf("items[%d].reference_images[%d]", itemIdx, refIdx))
			if err != nil || !strings.HasPrefix(actual, "image/") {
				if err == nil {
					err = fmt.Errorf("unsupported reference image MIME %q", actual)
				}
				return nil, fmt.Errorf("items[%d].reference_images[%d]: %w", itemIdx, refIdx, err)
			}
			if !strings.EqualFold(strings.TrimSpace(declared), actual) {
				return nil, fmt.Errorf("items[%d].reference_images[%d]: declared MIME %q does not match detected %q", itemIdx, refIdx, declared, actual)
			}
			ref["mime_type"] = "image/png"
			ref["data"] = minimalQuotePNGBase64
			changed = true
		}
	}
	if !changed {
		return body, nil
	}
	slim, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return slim, nil
}
