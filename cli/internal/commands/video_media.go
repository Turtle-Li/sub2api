package commands

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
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
	images, audios, videos int
}

var ccCLIModelLimits = map[string]ccCLILimits{
	"seedance-2.5":          {images: 30, audios: 10, videos: 10},
	"seedance-2.5-portrait": {images: 30, audios: 10, videos: 10},
	"seedance-2.5-flash":    {images: 10, audios: 5, videos: 5},
	"seedance-2.0":          {images: 9, audios: 3, videos: 3},
	"seedance-2.0-fast":     {images: 9, audios: 3, videos: 3},
	"seedance-2.0-mini":     {images: 9, audios: 3, videos: 0},
}

func ccVideoLimits(model any) (ccCLILimits, bool) {
	id, ok := model.(string)
	if !ok {
		return ccCLILimits{}, false
	}
	lim, exists := ccCLIModelLimits[id]
	return lim, exists
}

func ccVideo(model any) bool {
	_, ok := ccVideoLimits(model)
	return ok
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

func (r videoReference) input(cc bool) (string, error) {
	if strings.Contains(r.path, "://") {
		if !cc || !publicVideoURL(r.path) {
			return "", errors.New("expected a public HTTP(S) URL for Seedance 2.5 or a local media file")
		}
		return r.path, nil
	}
	return r.dataURL()
}

// Match Video Studio's data URL types. A filename alone cannot establish the
// kind: a reference video changes which tariff is quoted.
func (r videoReference) dataURL() (string, error) {
	f, err := os.Open(r.path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	const limit = 8 << 20
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return "", err
	}
	if len(b) == 0 || len(b) > limit {
		return "", fmt.Errorf("video input %q must be nonempty and at most 8 MiB", r.path)
	}
	ct := http.DetectContentType(b)
	switch {
	case len(b) >= 12 && string(b[4:8]) == "ftyp":
		brand := string(b[8:12])
		switch brand {
		case "qt  ", "M4A ", "M4B ", "heic", "heix", "hevc", "hevx", "heim", "heis", "mif1", "msf1", "heif", "avif", "avis":
			return "", fmt.Errorf("unsupported video input format for %q", r.path)
		}
		if strings.HasPrefix(brand, "3g") {
			return "", fmt.Errorf("unsupported 3GPP input %q", r.path)
		}
		ct = "video/mp4"
	case bytes.HasPrefix(b, []byte("\x1a\x45\xdf\xa3")):
		ct = "video/webm"
	case len(b) >= 2 && b[0] == 0xff && (b[1] == 0xfb || b[1] == 0xf3 || b[1] == 0xf2):
		ct = "audio/mpeg"
	case ct == "audio/wave":
		ct = "audio/wav"
	}
	switch ct {
	case "image/png", "image/jpeg", "image/webp", "audio/wav", "audio/mpeg", "video/mp4", "video/webm":
		if strings.HasPrefix(ct, r.kind+"/") {
			return "data:" + ct + ";base64," + base64.StdEncoding.EncodeToString(b), nil
		}
	}
	return "", fmt.Errorf("unsupported %s reference %q (detected %s)", r.kind, r.path, ct)
}

func addVideoMedia(payload map[string]any, first, last string, refs []videoReference) error {
	ccLim, cc := ccVideoLimits(payload["model"])
	if cc {
		prompt, _ := payload["prompt"].(string)
		if strings.TrimSpace(prompt) == "" || !utf8.ValidString(prompt) || len(prompt) > 60000 || utf8.RuneCountInString(prompt) > 15000 {
			return errors.New("Seedance requires a prompt of 1–15000 characters")
		}
	}
	if raw, exists := payload["media"]; exists {
		media, ok := raw.([]any)
		if !cc || !ok || first != "" || last != "" || len(refs) != 0 {
			return errors.New("media requires a Seedance model and cannot be combined with media flags")
		}
		for _, key := range []string{"first_frame", "last_frame", "references"} {
			if _, exists := payload[key]; exists {
				return errors.New("media cannot be combined with legacy media fields")
			}
		}
		return validateCCMedia(media, ccLim)
	}
	for key, path := range map[string]string{"first_frame": first, "last_frame": last} {
		if path == "" {
			continue
		}
		if _, exists := payload[key]; exists {
			return fmt.Errorf("%s already specified by --file", key)
		}
		url, err := (videoReference{"image", path}).input(cc)
		if err != nil {
			return err
		}
		payload[key] = url
	}
	materials, ok := payload["references"].([]any)
	if !ok && payload["references"] != nil {
		return errors.New("references must be a JSON array")
	}
	limit := 10
	if cc {
		limit = ccLim.images + ccLim.audios + ccLim.videos
	}
	if len(materials)+len(refs) > limit {
		return fmt.Errorf("at most %d video references are allowed", limit)
	}
	start, _ := payload["first_frame"].(string)
	end, _ := payload["last_frame"].(string)
	if start == "" && end != "" {
		return errors.New("--last-frame requires --first-frame")
	}
	if !cc && start != "" && len(materials)+len(refs) > 0 {
		return errors.New("cannot mix frames with references")
	}
	var media []any
	remote, total := false, 0
	add := func(role, value string) {
		remote = remote || !strings.HasPrefix(value, "data:")
		total += len(value)
		media = append(media, map[string]any{"type": role, "url": value})
	}
	if cc {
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
		url, err := ref.input(cc)
		if err != nil {
			return err
		}
		if cc {
			add("reference_"+ref.kind, url)
			if total > 24<<20 {
				return errors.New("video payload exceeds the 24 MiB Studio request limit")
			}
		}
		materials = append(materials, url)
	}
	if cc {
		if err := validateCCMedia(media, ccLim); err != nil {
			return err
		}
	}
	if remote {
		delete(payload, "first_frame")
		delete(payload, "last_frame")
		delete(payload, "references")
		payload["media"] = media
	} else if len(refs) > 0 {
		payload["references"] = materials
	}
	return nil
}

func validateCCMedia(media []any, lim ccCLILimits) error {
	limits := map[string]int{"first_frame": 1, "last_frame": 1, "reference_image": lim.images, "reference_voice": lim.audios, "reference_video": lim.videos}
	for _, item := range media {
		m, _ := item.(map[string]any)
		role, _ := m["type"].(string)
		value, _ := m["url"].(string)
		if role == "reference_audio" {
			role = "reference_voice"
			m["type"] = role
		}
		if len(m) != 2 || limits[role] == 0 || (!strings.HasPrefix(value, "data:") && !publicVideoURL(value)) {
			return fmt.Errorf("invalid Seedance media: use public URLs or data URLs, at most two distinct frames, %d images, %d audios and %d videos", lim.images, lim.audios, lim.videos)
		}
		limits[role]--
	}
	if limits["last_frame"] < limits["first_frame"] {
		return errors.New("last_frame requires first_frame")
	}
	return nil
}

func videoRequestError(err error) error {
	var apiErr *client.APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusConflict && !strings.HasPrefix(apiErr.Code, "IDEMPOTENCY_") {
		apiErr.Message += "; not retried. Check the original job first; run `sub2 video quote` and confirm a fresh quote before any new submission"
	}
	return err
}
