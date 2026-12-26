package commands

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/cli/internal/auth"
)

// Only capability metadata crosses the disk boundary. Never cache the response
// envelope, user-specific quotes, auth headers or a submitted payload.
type videoCapability struct {
	ID        string `json:"id"`
	Provider  string `json:"provider,omitempty"`
	Min       int    `json:"min_seconds,omitempty"`
	Max       int    `json:"max_seconds,omitempty"`
	Prompt    int    `json:"max_prompt_chars,omitempty"`
	Frames    *bool  `json:"supports_frames,omitempty"`
	Media     *bool  `json:"supports_media,omitempty"`
	Combined  *bool  `json:"supports_combined_frames_and_references,omitempty"`
	Exclusive *bool  `json:"frame_ref_exclusive,omitempty"`
	Images    *int   `json:"max_reference_images,omitempty"`
	Audios    *int   `json:"max_reference_audios,omitempty"`
	Videos    *int   `json:"max_reference_videos,omitempty"`
	Total     *int   `json:"max_references,omitempty"`
}

type videoLimits struct {
	ccCLILimits
	supportsMedia, requireSeconds, perKind, promptOptional bool
	maxPromptChars, maxReferences                          int
}

// Normalize only known video IDs, preserving unrelated providers' model names.
func canonicalDigitalHumanModel(id string) string {
	switch strings.ToLower(strings.TrimSpace(id)) {
	case "echo", "dh-latentsync-lite":
		return "echo"
	case "pulse", "dh-infinitetalk-fast":
		return "pulse"
	case "aura", "dh-infinitetalk-pro":
		return "aura"
	case "nova", "dh-nova":
		return "nova"
	case "aria", "dh-aria":
		return "aria"
	default:
		return id
	}
}

func isPortraitOnlyDigitalHuman(id string) bool {
	return canonicalDigitalHumanModel(id) == "nova"
}

func isNativeLongClipDigitalHuman(id string) bool {
	id = canonicalDigitalHumanModel(id)
	return id == "nova" || id == "aria"
}

func isDigitalHumanCLIModel(id string) bool {
	switch canonicalDigitalHumanModel(id) {
	case "echo", "pulse", "aura", "nova", "aria":
		return true
	default:
		return false
	}
}

func legacyVideoLimits(id string) videoLimits {
	id = canonicalDigitalHumanModel(id)
	if isDigitalHumanCLIModel(id) {
		imgs, videos := 1, 1
		if id == "echo" {
			imgs = 0
		} else if isPortraitOnlyDigitalHuman(id) {
			videos = 0
		}
		return videoLimits{
			ccCLILimits: ccCLILimits{
				supportsFrames:   false,
				supportsCombined: false,
				minSeconds:       5,
				maxSeconds:       180,
				images:           imgs,
				audios:           1,
				videos:           videos,
			},
			supportsMedia:  true,
			requireSeconds: false,
			perKind:        true,
			promptOptional: true,
			maxPromptChars: 2000,
			maxReferences:  2,
		}
	}
	limits, cc := ccCLIModelLimits[id]
	if cc {
		return videoLimits{ccCLILimits: limits, supportsMedia: true, requireSeconds: true, perKind: true,
			maxPromptChars: 15000, maxReferences: limits.images + limits.audios + limits.videos}
	}
	limits.supportsFrames = id != "muse-video"
	if id == "muse-video" {
		limits.minSeconds, limits.maxSeconds = 4, 30
	}
	return videoLimits{ccCLILimits: limits, maxReferences: 10}
}

func (m videoCapability) limits() videoLimits {
	lim := legacyVideoLimits(m.ID)
	if m.Provider == "cc" {
		lim.supportsMedia = true
		if lim.maxPromptChars == 0 {
			lim.maxPromptChars = 15000
		}
	}
	if m.Media != nil {
		lim.supportsMedia = *m.Media
	}
	if m.Frames != nil {
		lim.supportsFrames = *m.Frames
	}
	if m.Combined != nil {
		lim.supportsCombined = *m.Combined
	}
	if m.Exclusive != nil {
		lim.supportsCombined = !*m.Exclusive && (m.Combined == nil || *m.Combined)
	}
	if m.Prompt > 0 {
		lim.maxPromptChars = m.Prompt
	}
	if m.Min > 0 {
		lim.minSeconds = m.Min
	}
	if m.Max > 0 {
		lim.maxSeconds = m.Max
	}
	if lim.maxSeconds > 0 && lim.minSeconds > lim.maxSeconds {
		return legacyVideoLimits(m.ID)
	}
	if m.Provider == "digital_human" || isDigitalHumanCLIModel(m.ID) {
		lim.supportsMedia = true
		lim.promptOptional = true
		lim.requireSeconds = false
	}
	lim.requireSeconds = lim.requireSeconds || (!lim.promptOptional && lim.minSeconds > 0 && (m.Provider == "cc" || lim.supportsMedia))
	if m.Images != nil {
		lim.images = *m.Images
	}
	if m.Audios != nil {
		lim.audios = *m.Audios
	}
	if m.Videos != nil {
		lim.videos = *m.Videos
	}
	if m.Images != nil && (lim.images > 0 || m.Media != nil || m.Exclusive != nil) {
		lim.mediaImageAliasMax = 0
	}
	// Older non-CC catalogues serialize three zero-valued CC fields alongside
	// their legacy aggregate limit (including Muse PDF references).
	sum := lim.images + lim.audios + lim.videos
	declaresLimits := m.Images != nil || m.Audios != nil || m.Videos != nil
	lim.perKind = lim.perKind || sum > 0 || (declaresLimits && (lim.supportsMedia || m.Provider == "cc" || m.Total == nil))
	if lim.perKind {
		lim.maxReferences = sum
	}
	if m.Total != nil && (!lim.perKind || *m.Total < lim.maxReferences) {
		lim.maxReferences = *m.Total
	}
	if lim.supportsMedia && !lim.perKind {
		lim.images = lim.maxReferences
	}
	return lim
}

const videoCacheTTL = 5 * time.Minute
const videoCatalogBytes = 2 << 20

// Windows inherits the private profile directory ACL rather than Unix bits.
func privateCacheMode(info os.FileInfo) bool {
	return runtime.GOOS == "windows" || info.Mode().Perm()&0077 == 0
}

func videoCachePath(store *auth.Store, profile, baseURL string) string {
	key := sha256.Sum256([]byte(auth.NormalizeBaseURL(baseURL) + "\x00" + profile))
	dir := filepath.Join(filepath.Dir(store.Path()), "video-models")
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return ""
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || !privateCacheMode(info) {
		return ""
	}
	return filepath.Join(dir, fmt.Sprintf("%x.json", key))
}

func readVideoCache(path string) []videoCapability {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || !privateCacheMode(info) || info.Size() > videoCatalogBytes {
		return nil
	}
	if age := time.Since(info.ModTime()); age < 0 || age >= videoCacheTTL {
		return nil
	}
	b, err := os.ReadFile(path)
	var rows []videoCapability
	if err != nil || json.Unmarshal(b, &rows) != nil {
		return nil
	}
	return rows
}

func writeVideoCache(path string, rows []videoCapability) {
	if path == "" || len(rows) == 0 {
		return
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".video-*") // 0600, same filesystem for atomic rename
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(rows)
	if closeErr := f.Close(); err == nil && closeErr == nil {
		_ = os.Rename(f.Name(), path)
	}
}

func (h *apiHelper) videoLimits(ctx context.Context, id string) videoLimits {
	store, profile := h.c.Auth.Store, h.c.Profile
	creds, err := store.Load(profile)
	if err != nil || id == "" {
		return legacyVideoLimits(id)
	}
	path := videoCachePath(store, profile, creds.BaseURL)
	rows := readVideoCache(path)
	if len(rows) == 0 {
		lookup, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		raw, err := h.doJSONGet(lookup, "/video/models", nil)
		var catalog struct {
			Items  []videoCapability `json:"items"`
			Models []videoCapability `json:"models"`
		}
		if err != nil || len(raw) > videoCatalogBytes {
			return legacyVideoLimits(id)
		}
		if json.Unmarshal(raw, &catalog) == nil {
			rows = catalog.Items
			if len(rows) == 0 {
				rows = catalog.Models
			}
		} else if json.Unmarshal(raw, &rows) != nil {
			return legacyVideoLimits(id)
		}
		writeVideoCache(path, rows)
	}
	for _, m := range rows {
		if canonicalDigitalHumanModel(m.ID) != canonicalDigitalHumanModel(id) {
			continue
		}
		for _, n := range []*int{m.Images, m.Audios, m.Videos, m.Total} {
			if n != nil && (*n < 0 || *n > 1_000_000) {
				return legacyVideoLimits(id)
			}
		}
		return m.limits()
	}
	return legacyVideoLimits(id)
}

func (lim videoLimits) validateDuration(payload map[string]any, fromFile bool) error {
	if lim.minSeconds == 0 && lim.maxSeconds == 0 {
		return nil
	}
	raw, ok := payload["seconds"]
	if !ok && !lim.requireSeconds {
		return nil
	}
	n, ok := raw.(float64)
	if i, integer := raw.(int); integer {
		n, ok = float64(i), true
	}
	if ok && n == float64(int(n)) && n >= float64(lim.minSeconds) && (lim.maxSeconds == 0 || n <= float64(lim.maxSeconds)) {
		return nil
	}
	if fromFile {
		return fmt.Errorf("%s requires %d–%d whole seconds", payload["model"], lim.minSeconds, lim.maxSeconds)
	}
	return fmt.Errorf("%s requires --seconds between %d and %d", payload["model"], lim.minSeconds, lim.maxSeconds)
}
