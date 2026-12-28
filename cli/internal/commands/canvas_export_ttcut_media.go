package commands

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Keep the probe typed. Arbitrary provider metadata may contain signed URLs.
type ttCutProbe struct {
	Measured      bool   `json:"measured"`
	Source        string `json:"duration_source"`
	Duration      int64  `json:"actual_duration_ms,omitempty"`
	VideoDuration int64  `json:"actual_video_duration_ms,omitempty"`
	AudioDuration int64  `json:"actual_audio_duration_ms,omitempty"`
	Width         int    `json:"width,omitempty"`
	Height        int    `json:"height,omitempty"`
	Rotation      int    `json:"rotation,omitempty"`
	FPSNum        int    `json:"fps_num,omitempty"`
	FPSDen        int    `json:"fps_den,omitempty"`
	IsVFR         *bool  `json:"is_vfr,omitempty"`
	SuspectVFR    *bool  `json:"vfr_suspected,omitempty"`
	HasAudio      *bool  `json:"has_audio,omitempty"`
	SampleRate    int    `json:"audio_sample_rate,omitempty"`
	Channels      int    `json:"audio_channels,omitempty"`
	StartMS       *int64 `json:"stream_start_time_ms,omitempty"`
}

type ttCutMedia struct {
	ID         string     `json:"id"`
	Status     string     `json:"status"`
	Seconds    int64      `json:"seconds"`
	ActualMS   int64      `json:"actual_duration_ms"`
	DurationMS int64      `json:"duration_ms"`
	SHA        string     `json:"content_sha256"`
	Size       int64      `json:"byte_size"`
	MediaSize  int64      `json:"media_size_bytes"`
	Probe      ttCutProbe `json:"media_probe"`
	Ref        *struct {
		Fetchable *bool  `json:"fetchable"`
		ID        string `json:"resource_id"`
		TakeID    string `json:"take_id"`
		SHA       string `json:"content_sha256"`
		Size      int64  `json:"byte_size"`
	} `json:"media_ref"`
}

type ttCutAsset struct {
	ID             string              `json:"id"`
	Kind           string              `json:"kind"`
	Name           string              `json:"name"`
	ExcludedRanges []json.RawMessage   `json:"excluded_ranges"`
	Origin         map[string]string   `json:"origin"`
	SHA            string              `json:"content_sha256,omitempty"`
	Size           int64               `json:"byte_size,omitempty"`
	Locations      []map[string]string `json:"locations"`
	Probe          ttCutProbe          `json:"media_probe"`
	durationMS     int64
	downloadPath   string
}

func (p *ttCutProject) asset(ctx context.Context, api *apiHelper, kind, id string, m ttCutMedia) (*ttCutAsset, error) {
	if !ttCutValidID(id) {
		return nil, errors.New("invalid media resource id")
	}
	key := kind + "_" + id
	if a := p.Assets[key]; a != nil {
		return a, nil
	}
	var metadataPath, contentPath string
	switch kind {
	case "video":
		metadataPath = "/video/jobs/" + id
	case "audio":
		metadataPath = "/canvases/audio/assets/" + id
	case "preset":
		contentPath = "/canvases/audio/presets/" + id + "/content"
	default:
		return nil, errors.New("unknown media type")
	}
	if metadataPath != "" {
		contentPath = metadataPath + "/content"
	}
	if metadataPath != "" && m.ID == "" {
		raw, err := api.doJSONGet(ctx, metadataPath, nil)
		if err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &m); err != nil {
			return nil, errors.New("invalid media metadata")
		}
	}
	if kind != "preset" && (m.ID != id || m.Status != "completed") {
		return nil, fmt.Errorf("media %s is not completed or does not match its reference", key)
	}
	take := id
	fetchable := true
	if ref := m.Ref; ref != nil {
		if ref.ID != "" && ref.ID != id {
			return nil, errors.New("media reference identity mismatch")
		}
		if ref.TakeID != "" {
			if !ttCutValidID(ref.TakeID) {
				return nil, errors.New("invalid take identity")
			}
			take = ref.TakeID
		}
		fetchable = ref.Fetchable == nil || *ref.Fetchable
		if m.SHA == "" {
			m.SHA = ref.SHA
		}
		if m.Size == 0 {
			m.Size = ref.Size
		}
	}
	if m.Size == 0 {
		m.Size = m.MediaSize
	}
	if m.SHA != "" {
		if b, err := hex.DecodeString(m.SHA); err != nil || len(b) != 32 {
			return nil, errors.New("invalid media digest")
		}
		m.SHA = strings.ToLower(m.SHA)
	}
	a := &ttCutAsset{ID: key, Kind: kind, Name: key, ExcludedRanges: []json.RawMessage{}, SHA: m.SHA, Size: m.Size, Probe: m.Probe, Locations: []map[string]string{},
		Origin: map[string]string{"provider": "sub2api", "resource_type": kind, "resource_id": id, "take_id": take}}
	if kind == "preset" {
		a.Kind = "audio"
	}
	if fetchable {
		a.downloadPath = contentPath
		a.Locations = append(a.Locations, map[string]string{"kind": "cloud", "fetch_path": "/api/v1/cli/v1" + contentPath})
	}
	if a.Probe.Measured && (a.Probe.Source == "" || a.Probe.Source == "probed") {
		a.durationMS = a.Probe.AudioDuration
		if kind == "video" {
			a.durationMS = a.Probe.VideoDuration
		}
		if a.durationMS <= 0 {
			a.durationMS = a.Probe.Duration
		}
	}
	if a.durationMS > 0 {
		a.Probe.Source = "probed"
	} else {
		a.Probe = ttCutProbe{Source: "estimated"}
		a.durationMS = m.ActualMS
		if a.durationMS <= 0 {
			a.durationMS = m.DurationMS
		}
		if kind == "video" && a.durationMS <= 0 {
			// Five seconds is an editing placeholder only, never a measured stream duration.
			a.durationMS = 5000
			if m.Seconds > 0 && m.Seconds <= ttCutMaxMS/1000 {
				a.durationMS = m.Seconds * 1000
			}
		}
	}
	if a.durationMS < 0 || a.durationMS > ttCutMaxMS || a.Size < 0 {
		return nil, errors.New("invalid media duration or size")
	}
	p.Assets[key] = a
	return a, nil
}

func (p *ttCutProject) write(ctx context.Context, api *apiHelper, dir string, download bool) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if st, err := root.Lstat("project.json"); err == nil && !st.Mode().IsRegular() {
		return errors.New("unsafe project.json destination")
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	var staging string
	if download {
		for _, dirName := range []string{"assets", "media"} {
			if err = root.Mkdir(dirName, 0700); err != nil && !os.IsExist(err) {
				return err
			}
			if st, err := root.Lstat(dirName); err != nil || !st.IsDir() {
				return fmt.Errorf("unsafe %s directory", dirName)
			}
		}
		staging, err = os.MkdirTemp(dir, ".ttcut-download-*")
		if err != nil {
			return err
		}
		defer func() { _ = os.RemoveAll(staging) }()
	}
	// Roll back only new files from this export if another download or the JSON commit fails.
	var created []string
	committed := false
	defer func() {
		if !committed {
			for _, path := range created {
				_ = root.Remove(path)
			}
		}
	}()
	missing := []string{}
	for _, a := range p.Assets {
		if !download || len(a.Locations) == 0 {
			missing = append(missing, a.ID)
			continue
		}
		if err = a.collect(ctx, api, root, staging); err != nil {
			return err
		}
		original := a.Locations[0]["path"]
		created = append(created, original)
		// TT Cut resolves only media/ or derived/. Keep the CLI's assets/
		// download available under media/ without duplicating large originals.
		media := "media/" + filepath.Base(original)
		if err = a.linkMedia(root, original, media); err != nil {
			return err
		}
		created = append(created, media)
		a.Locations[0]["path"] = media
	}
	sort.Strings(missing)
	portable := download && len(missing) == 0
	if portable {
		p.CarryMode = "portable"
	}
	p.Offline = map[string]any{"openable": true, "previewable": portable, "renderable": portable, "missing_originals": missing, "missing_fonts": []string{}}
	err = writeTTCutJSON(dir, p)
	committed = err == nil
	return err
}

func (a *ttCutAsset) linkMedia(root *os.Root, original, media string) error {
	// Root.Link arrived in Go 1.25. Use a confined copy on Go 1.24 or
	// filesystems without hard links.
	if linker, ok := any(root).(interface{ Link(string, string) error }); ok {
		if err := linker.Link(original, media); err == nil {
			return nil
		}
	}
	src, err := root.Open(original)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	return copyTTCutMedia(root, media, src, a.SHA, a.Size)
}

func (a *ttCutAsset) collect(ctx context.Context, api *apiHelper, root *os.Root, staging string) error {
	// The authenticated client strips credentials before following an external redirect.
	tmp := filepath.Join(staging, "original")
	result, err := api.c.DownloadAuthenticatedVerified(ctx, a.downloadPath, nil, tmp)
	if err != nil {
		return fmt.Errorf("download %s: %w", a.ID, err)
	}
	if result.Bytes <= 0 || (a.SHA != "" && result.ContentSHA256 != a.SHA) || (a.Size > 0 && result.Bytes != a.Size) {
		return fmt.Errorf("media integrity mismatch for %s", a.ID)
	}
	ext := ".mp3"
	if a.Origin["resource_type"] == "video" {
		ext = ".mp4"
	} else if strings.Contains(result.ContentType, "wav") {
		ext = ".wav"
	}
	// Write a new file through os.Root so no symlink or pre-existing hard link can
	// redirect writes. Existing projects remain usable until project.json is committed.
	rel := "assets/" + strings.TrimPrefix(filepath.Base(staging), ".ttcut-download-") + "-" + a.ID + "-" + result.ContentSHA256 + ext
	if !filepath.IsLocal(rel) {
		return errors.New("unsafe media path")
	}
	src, err := os.Open(tmp)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	if err = copyTTCutMedia(root, rel, src, result.ContentSHA256, result.Bytes); err != nil {
		return err
	}
	a.SHA, a.Size = result.ContentSHA256, result.Bytes
	a.Locations = []map[string]string{{"kind": "project_relative", "path": rel}}
	return nil
}

func copyTTCutMedia(root *os.Root, rel string, src io.Reader, digest string, size int64) error {
	dst, err := root.OpenFile(rel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, hash), src)
	if err == nil && hex.EncodeToString(hash.Sum(nil)) != digest {
		err = errors.New("staged media digest mismatch")
	}
	if err == nil && n != size {
		err = io.ErrShortWrite
	}
	if err == nil {
		err = dst.Sync()
	}
	if closeErr := dst.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = root.Remove(rel)
		return err
	}
	return nil
}
