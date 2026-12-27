package canvasrender

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"mime/multipart"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	MaxRemoteUploadBytes = 256 << 20 // Includes spec, all files and multipart framing.
	MaxClips             = 16
	MaxOverlays          = 3
	MaxSubtitleCues      = 120
	MaxTotalDurationMS   = 180_000
	MaxOverlayBytes      = 5 << 20 // 5 MiB
	MaxOverlayDimension  = 4096
	HeaderTimestamp      = "X-Sub2-Render-Timestamp"
	HeaderSignature      = "X-Sub2-Render-Signature"
	HeaderDurationMS     = "X-Sub2-Export-Duration-MS"
	SignatureWindow      = 5 * time.Minute
)

var (
	ErrInvalidPlan        = errors.New("invalid render plan")
	ErrUnsupportedOverlay = errors.New("仅支持透明 PNG、WebP、JPEG 或安全 SVG 图标")
	ErrUnsafeSVG          = errors.New("SVG 包含不允许的脚本或外部资源引用")
	ErrOverlayTooLarge    = errors.New("贴片素材不能超过 5MB 或 4096px")
)

// RemoteMultipartOverhead measures just the headers and boundaries, including
// filename escaping, using the same writer and boundary as the streamed upload.
func RemoteMultipartOverhead(boundary string, files []string) (int64, error) {
	var framing bytes.Buffer
	w := multipart.NewWriter(&framing)
	if err := w.SetBoundary(boundary); err != nil {
		return 0, err
	}
	if _, err := w.CreateFormField("spec"); err != nil {
		return 0, err
	}
	for _, name := range files {
		if _, err := w.CreateFormFile("file", name); err != nil {
			return 0, err
		}
	}
	if err := w.Close(); err != nil {
		return 0, err
	}
	return int64(framing.Len()), nil
}

type RenderClip struct {
	VideoFile       string  `json:"video_file"`
	TrimStartMS     int     `json:"trim_start_ms,omitempty"`
	TrimEndMS       int     `json:"trim_end_ms,omitempty"`
	VideoVolume     float64 `json:"video_volume"`
	Transition      string  `json:"transition,omitempty"` // "none" | "fade"
	TransitionMS    int     `json:"transition_ms,omitempty"`
	VoiceoverFile   string  `json:"voiceover_file,omitempty"`
	VoiceoverVolume float64 `json:"voiceover_volume,omitempty"`
}

type RenderBGMAlignment struct {
	ClimaxShotIndex int       `json:"climax_shot_index"`
	AudioClimaxMS   int       `json:"audio_climax_ms"`
	EnergyCurve     []float64 `json:"energy_curve,omitempty"`
}

type RenderBGM struct {
	Alignment     *RenderBGMAlignment `json:"alignment,omitempty"`
	StartOffsetMS int                 `json:"start_offset_ms,omitempty"`
	AudioFile     string              `json:"audio_file"`
	Volume        float64             `json:"volume"`
	FadeInMS      int                 `json:"fade_in_ms,omitempty"`
	FadeOutMS     int                 `json:"fade_out_ms,omitempty"`
	Loop          bool                `json:"loop"`
	Ducking       bool                `json:"ducking"`
}

type RenderSubtitleCue struct {
	StartMS int    `json:"start_ms"`
	EndMS   int    `json:"end_ms"`
	Text    string `json:"text"`
}

type RenderSubtitles struct {
	Enabled bool                `json:"enabled"`
	Style   string              `json:"style,omitempty"` // cinematic | outline | pill | bold_short
	Cues    []RenderSubtitleCue `json:"cues,omitempty"`
}

type RenderOverlay struct {
	ImageFile  string  `json:"image_file"`
	Position   string  `json:"position"` // top-left | top-right | bottom-left | bottom-right | center
	MarginPct  float64 `json:"margin_pct,omitempty"`
	ScalePct   float64 `json:"scale_pct"`
	Opacity    float64 `json:"opacity"`
	Timing     string  `json:"timing"` // all | intro | outro | custom
	StartMS    int     `json:"start_ms,omitempty"`
	EndMS      int     `json:"end_ms,omitempty"`
	DurationMS int     `json:"duration_ms,omitempty"`
}

type RenderOutroCard struct {
	Enabled    bool   `json:"enabled"`
	Title      string `json:"title,omitempty"`
	Subtitle   string `json:"subtitle,omitempty"`
	ImageFile  string `json:"image_file,omitempty"`
	DurationMS int    `json:"duration_ms,omitempty"`
	BgColor    string `json:"bg_color,omitempty"`
}

type RenderPlan struct {
	JobID       string           `json:"job_id"`
	AspectRatio string           `json:"aspect_ratio"` // 16:9 | 9:16 | 1:1
	Resolution  string           `json:"resolution"`   // 720p | 1080p
	FitMode     string           `json:"fit_mode"`     // cover | contain
	Clips       []RenderClip     `json:"clips"`
	BGM         *RenderBGM       `json:"bgm,omitempty"`
	Subtitles   *RenderSubtitles `json:"subtitles,omitempty"`
	Overlays    []RenderOverlay  `json:"overlays,omitempty"`
	OutroCard   *RenderOutroCard `json:"outro_card,omitempty"`
}

type RenderResult struct {
	OutputPath string
	DurationMS int
	ByteSize   int64
}

func TargetDimensions(aspectRatio, resolution string) (int, int) {
	hd := strings.EqualFold(strings.TrimSpace(resolution), "1080p")
	switch strings.TrimSpace(aspectRatio) {
	case "9:16":
		if hd {
			return 1080, 1920
		}
		return 720, 1280
	case "1:1":
		if hd {
			return 1080, 1080
		}
		return 720, 720
	default: // 16:9
		if hd {
			return 1920, 1080
		}
		return 1280, 720
	}
}

func SafeRelFile(name string) (string, error) {
	clean := filepath.Clean(strings.TrimSpace(name))
	if clean == "" || clean == "." || strings.Contains(clean, "/") || strings.Contains(clean, "\\") || strings.HasPrefix(clean, "..") {
		return "", fmt.Errorf("%w: unsafe filename %q", ErrInvalidPlan, name)
	}
	return clean, nil
}

// SignPayload generates a timestamped HMAC-SHA256 signature over specBytes for Core <-> media-render auth.
func SignPayload(secret string, ts time.Time, specBytes []byte) (timestamp string, signature string) {
	timestamp = strconv.FormatInt(ts.UTC().Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(timestamp))
	_, _ = mac.Write([]byte("."))
	_, _ = mac.Write(specBytes)
	return timestamp, hex.EncodeToString(mac.Sum(nil))
}

// VerifyPayload validates timestamp freshness and constant-time HMAC signature.
func VerifyPayload(secret, timestamp, signature string, specBytes []byte, now time.Time) bool {
	if strings.TrimSpace(secret) == "" || strings.TrimSpace(timestamp) == "" || strings.TrimSpace(signature) == "" {
		return false
	}
	unixSec, err := strconv.ParseInt(strings.TrimSpace(timestamp), 10, 64)
	if err != nil {
		return false
	}
	delta := now.UTC().Sub(time.Unix(unixSec, 0).UTC())
	if delta < -SignatureWindow || delta > SignatureWindow {
		return false
	}
	_, expected := SignPayload(secret, time.Unix(unixSec, 0).UTC(), specBytes)
	return hmac.Equal([]byte(expected), []byte(strings.ToLower(strings.TrimSpace(signature))))
}

// =============================================================================
// Overlay Image & Safe SVG Validation
// =============================================================================

var (
	svgDangerousPattern = regexp.MustCompile(`(?i)<\s*script|<!\s*entity|<!\s*doctype|javascript\s*:|vbscript\s*:|data\s*:\s*text/html|<\s*foreignObject|<\s*iframe|<\s*object|<\s*embed|\bon[a-z]+\s*=|(?:xlink:)?href\s*=\s*["']\s*(?:https?:|ftp:|file:|//)`)
	svgTagPattern       = regexp.MustCompile(`(?i)<\s*svg\b`)
	svgDimWidthRe       = regexp.MustCompile(`(?i)\bwidth\s*=\s*["']\s*([0-9]+(?:\.[0-9]+)?)`)
	svgDimHeightRe      = regexp.MustCompile(`(?i)\bheight\s*=\s*["']\s*([0-9]+(?:\.[0-9]+)?)`)
	svgViewBoxRe        = regexp.MustCompile(`(?i)\bviewBox\s*=\s*["']\s*[-0-9.]+\s+[-0-9.]+\s+([0-9]+(?:\.[0-9]+)?)\s+([0-9]+(?:\.[0-9]+)?)`)
)

type OverlayInspection struct {
	MimeType string
	Ext      string
	Width    int
	Height   int
}

func InspectOverlayImage(data []byte) (OverlayInspection, error) {
	if len(data) < 8 {
		return OverlayInspection{}, ErrUnsupportedOverlay
	}
	if len(data) > MaxOverlayBytes {
		return OverlayInspection{}, ErrOverlayTooLarge
	}
	// PNG magic
	if bytes.HasPrefix(data, []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}) {
		cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
			return OverlayInspection{}, ErrUnsupportedOverlay
		}
		if cfg.Width > MaxOverlayDimension || cfg.Height > MaxOverlayDimension {
			return OverlayInspection{}, ErrOverlayTooLarge
		}
		return OverlayInspection{MimeType: "image/png", Ext: "png", Width: cfg.Width, Height: cfg.Height}, nil
	}
	// JPEG magic
	if bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}) {
		cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
			return OverlayInspection{}, ErrUnsupportedOverlay
		}
		if cfg.Width > MaxOverlayDimension || cfg.Height > MaxOverlayDimension {
			return OverlayInspection{}, ErrOverlayTooLarge
		}
		return OverlayInspection{MimeType: "image/jpeg", Ext: "jpg", Width: cfg.Width, Height: cfg.Height}, nil
	}
	// WebP magic: RIFF....WEBP
	if len(data) >= 16 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		w, h := parseWebPDimensions(data)
		if w > MaxOverlayDimension || h > MaxOverlayDimension {
			return OverlayInspection{}, ErrOverlayTooLarge
		}
		return OverlayInspection{MimeType: "image/webp", Ext: "webp", Width: w, Height: h}, nil
	}
	// Safe SVG check
	trimmed := bytes.TrimSpace(data)
	if bytes.HasPrefix(trimmed, []byte("<")) && svgTagPattern.Match(trimmed[:min(len(trimmed), 2048)]) {
		if svgDangerousPattern.Match(trimmed) {
			return OverlayInspection{}, ErrUnsafeSVG
		}
		w, h := parseSVGDimensions(string(trimmed[:min(len(trimmed), 4096)]))
		return OverlayInspection{MimeType: "image/svg+xml", Ext: "svg", Width: w, Height: h}, nil
	}
	return OverlayInspection{}, ErrUnsupportedOverlay
}

func parseWebPDimensions(data []byte) (int, int) {
	if len(data) < 30 {
		return 0, 0
	}
	chunk := string(data[12:16])
	switch chunk {
	case "VP8X":
		w := 1 + int(data[24]) + (int(data[25]) << 8) + (int(data[26]) << 16)
		h := 1 + int(data[27]) + (int(data[28]) << 8) + (int(data[29]) << 16)
		return w, h
	case "VP8L":
		if len(data) >= 25 && data[20] == 0x2F {
			bits := binary.LittleEndian.Uint32(data[21:25])
			w := int(bits&0x3FFF) + 1
			h := int((bits>>14)&0x3FFF) + 1
			return w, h
		}
	case "VP8 ":
		if len(data) >= 30 && data[23] == 0x9D && data[24] == 0x01 && data[25] == 0x2A {
			w := int(binary.LittleEndian.Uint16(data[26:28]) & 0x3FFF)
			h := int(binary.LittleEndian.Uint16(data[28:30]) & 0x3FFF)
			return w, h
		}
	}
	return 0, 0
}

func parseSVGDimensions(head string) (int, int) {
	if m := svgViewBoxRe.FindStringSubmatch(head); len(m) == 3 {
		w, _ := strconv.ParseFloat(m[1], 64)
		h, _ := strconv.ParseFloat(m[2], 64)
		if w > 0 && h > 0 {
			return int(math.Round(w)), int(math.Round(h))
		}
	}
	var w, h float64
	if m := svgDimWidthRe.FindStringSubmatch(head); len(m) == 2 {
		w, _ = strconv.ParseFloat(m[1], 64)
	}
	if m := svgDimHeightRe.FindStringSubmatch(head); len(m) == 2 {
		h, _ = strconv.ParseFloat(m[1], 64)
	}
	return int(math.Round(w)), int(math.Round(h))
}

// =============================================================================
// Built-in Royalty-Free Mood BGM Presets (file override + deterministic synth fallback)
// =============================================================================

type PresetBGMInfo struct {
	ID          string
	Title       string
	Mood        string
	DurationMS  int
	RootHz      float64
	ChordRatios []float64
	PulseHz     float64
}

var BuiltinPresetBGMs = []PresetBGMInfo{
	{ID: "cinematic-horizon", Title: "星海序曲（电影氛围）", Mood: "电影史诗", DurationMS: 16000, RootHz: 146.83, ChordRatios: []float64{1, 1.5, 2, 2.5}, PulseHz: 0.25},
	{ID: "neon-cyber", Title: "霓虹脉动（赛博电子）", Mood: "赛博电子", DurationMS: 16000, RootHz: 110.00, ChordRatios: []float64{1, 1.2, 1.5, 2.0}, PulseHz: 1.0},
	{ID: "bright-brand", Title: "晨光灵感（轻快商业）", Mood: "轻快商业", DurationMS: 16000, RootHz: 261.63, ChordRatios: []float64{1, 1.25, 1.5, 1.875}, PulseHz: 0.75},
	{ID: "warm-healing", Title: "午后暖风（温暖治愈）", Mood: "温暖治愈", DurationMS: 16000, RootHz: 220.00, ChordRatios: []float64{1, 1.25, 1.5, 2.25}, PulseHz: 0.35},
	{ID: "noir-tension", Title: "暗巷迷雾（悬疑紧张）", Mood: "悬疑紧张", DurationMS: 16000, RootHz: 98.00, ChordRatios: []float64{1, 1.189, 1.498, 1.782}, PulseHz: 0.5},
	{ID: "oriental-mist", Title: "清风雅韵（国风留白）", Mood: "国风古韵", DurationMS: 16000, RootHz: 196.00, ChordRatios: []float64{1, 1.125, 1.5, 1.6875}, PulseHz: 0.3},
}

func FindPresetBGM(id string) (PresetBGMInfo, bool) {
	target := strings.TrimSpace(id)
	for _, p := range BuiltinPresetBGMs {
		if p.ID == target {
			return p, true
		}
	}
	return PresetBGMInfo{}, false
}

// LoadPresetBGMBytes reads a curated file from presetDir if present (<id>.mp3 / <id>.wav),
// otherwise synthesizes a smooth seamless-loop ambient stereo WAV track deterministically.
func LoadPresetBGMBytes(presetDir, presetID string) (data []byte, mimeType string, info PresetBGMInfo, ok bool) {
	info, ok = FindPresetBGM(presetID)
	if !ok {
		return nil, "", PresetBGMInfo{}, false
	}
	if dir := strings.TrimSpace(presetDir); dir != "" {
		for _, candidate := range []struct {
			ext  string
			mime string
		}{
			{".mp3", "audio/mpeg"},
			{".wav", "audio/wav"},
			{".m4a", "audio/mp4"},
		} {
			p := filepath.Join(dir, info.ID+candidate.ext)
			if raw, err := os.ReadFile(p); err == nil && len(raw) > 128 {
				return raw, candidate.mime, info, true
			}
		}
	}
	return synthesizeAmbientWAV(info), "audio/wav", info, true
}

func synthesizeAmbientWAV(info PresetBGMInfo) []byte {
	const sampleRate = 24000
	const channels = 2
	const bitsPerSample = 16
	totalSamples := (sampleRate * info.DurationMS) / 1000
	dataSize := uint32(totalSamples * channels * (bitsPerSample / 8))

	buf := bytes.NewBuffer(make([]byte, 0, 44+int(dataSize)))
	_, _ = buf.WriteString("RIFF")
	_ = binary.Write(buf, binary.LittleEndian, uint32(36+dataSize))
	_, _ = buf.WriteString("WAVEfmt ")
	_ = binary.Write(buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(buf, binary.LittleEndian, uint16(channels))
	_ = binary.Write(buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(buf, binary.LittleEndian, uint32(sampleRate*channels*(bitsPerSample/8)))
	_ = binary.Write(buf, binary.LittleEndian, uint16(channels*(bitsPerSample/8)))
	_ = binary.Write(buf, binary.LittleEndian, uint16(bitsPerSample))
	_, _ = buf.WriteString("data")
	_ = binary.Write(buf, binary.LittleEndian, dataSize)

	durSec := float64(info.DurationMS) / 1000.0
	fadeSec := 0.8
	for i := 0; i < totalSamples; i++ {
		t := float64(i) / float64(sampleRate)
		env := 1.0
		if t < fadeSec {
			env = t / fadeSec
		} else if t > durSec-fadeSec {
			env = math.Max(0, (durSec-t)/fadeSec)
		}
		lfo := 0.72 + 0.28*math.Sin(2*math.Pi*info.PulseHz*t)
		var left, right float64
		for idx, ratio := range info.ChordRatios {
			freq := info.RootHz * ratio
			amp := 0.16 / float64(idx+1)
			left += amp * math.Sin(2*math.Pi*freq*t+float64(idx)*0.4)
			right += amp * math.Sin(2*math.Pi*(freq*1.003)*t+float64(idx)*0.7)
		}
		sampleL := int16(math.Max(-1, math.Min(1, left*env*lfo)) * 28000)
		sampleR := int16(math.Max(-1, math.Min(1, right*env*lfo)) * 28000)
		_ = binary.Write(buf, binary.LittleEndian, sampleL)
		_ = binary.Write(buf, binary.LittleEndian, sampleR)
	}
	return buf.Bytes()
}
