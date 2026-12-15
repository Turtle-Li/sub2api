package service

import (
	"math"
	"strings"
)

const (
	CanvasAssemblyMaxClips        = 16
	CanvasAssemblyMaxOverlays     = 3
	CanvasAssemblyMaxSubtitleCues = 120
	CanvasAssemblyMaxDurationMS   = 180_000 // 180s hard cap
)

type CanvasAssemblyClip struct {
	NodeID           string  `json:"node_id"`
	TakeID           string  `json:"take_id,omitempty"`
	VideoID          string  `json:"video_id,omitempty"`
	Enabled          bool    `json:"enabled"`
	TrimStartMS      int     `json:"trim_start_ms,omitempty"`
	TrimEndMS        int     `json:"trim_end_ms,omitempty"`
	VideoVolume      float64 `json:"video_volume"`
	Transition       string  `json:"transition,omitempty"` // "none" | "fade"
	TransitionMS     int     `json:"transition_ms,omitempty"`
	VoiceoverAudioID string  `json:"voiceover_audio_id,omitempty"`
	VoiceoverVolume  float64 `json:"voiceover_volume,omitempty"`
}

type CanvasAssemblyBGM struct {
	StartOffsetMS int     `json:"start_offset_ms,omitempty"`
	PresetTag     string  `json:"preset_tag,omitempty"`
	AudioID       string  `json:"audio_id,omitempty"`
	PresetID      string  `json:"preset_id,omitempty"`
	Prompt        string  `json:"prompt,omitempty"`
	Volume        float64 `json:"volume"`
	FadeInMS      int     `json:"fade_in_ms,omitempty"`
	FadeOutMS     int     `json:"fade_out_ms,omitempty"`
	Loop          bool    `json:"loop"`
	Ducking       bool    `json:"ducking"`
}

type CanvasSubtitleCue struct {
	StartMS int    `json:"start_ms"`
	EndMS   int    `json:"end_ms"`
	Text    string `json:"text"`
}

type CanvasAssemblySubtitles struct {
	Enabled bool                `json:"enabled"`
	Style   string              `json:"style,omitempty"` // "cinematic" | "outline" | "pill" | "bold_short"
	Cues    []CanvasSubtitleCue `json:"cues,omitempty"`
}

type CanvasAssemblyOverlay struct {
	OverlayID  string  `json:"overlay_id"`
	Position   string  `json:"position"` // "top-left" | "top-right" | "bottom-left" | "bottom-right" | "center"
	MarginPct  float64 `json:"margin_pct,omitempty"`
	ScalePct   float64 `json:"scale_pct"`
	Opacity    float64 `json:"opacity"`
	Timing     string  `json:"timing"` // "all" | "intro" | "outro" | "custom"
	StartMS    int     `json:"start_ms,omitempty"`
	EndMS      int     `json:"end_ms,omitempty"`
	DurationMS int     `json:"duration_ms,omitempty"`
}

type CanvasAssemblyOutroCard struct {
	Enabled    bool   `json:"enabled"`
	Title      string `json:"title,omitempty"`
	Subtitle   string `json:"subtitle,omitempty"`
	OverlayID  string `json:"overlay_id,omitempty"`
	DurationMS int    `json:"duration_ms,omitempty"`
	BgColor    string `json:"bg_color,omitempty"`
}

// CanvasAssemblySpec stores lightweight non-binary assembly preferences inside CanvasDocument.
type CanvasAssemblySpec struct {
	AlignClimax     bool                     `json:"align_climax,omitempty"`
	ClimaxShotIndex *int                     `json:"climax_shot_index,omitempty"`
	AspectRatio     string                   `json:"aspect_ratio,omitempty"` // "16:9" | "9:16" | "1:1"
	Resolution      string                   `json:"resolution,omitempty"`   // "720p" | "1080p"
	FitMode         string                   `json:"fit_mode,omitempty"`     // "cover" | "contain"
	Clips           []CanvasAssemblyClip     `json:"clips,omitempty"`
	BGM             *CanvasAssemblyBGM       `json:"bgm,omitempty"`
	Subtitles       *CanvasAssemblySubtitles `json:"subtitles,omitempty"`
	Overlays        []CanvasAssemblyOverlay  `json:"overlays,omitempty"`
	OutroCard       *CanvasAssemblyOutroCard `json:"outro_card,omitempty"`
}

func validCanvasUnitFloat(v, minVal, maxVal float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= minVal && v <= maxVal
}

func (a *CanvasAssemblySpec) Validate() error {
	if a == nil {
		return nil
	}
	switch a.AspectRatio {
	case "", "16:9", "9:16", "1:1":
	default:
		return canvasInvalidf("assembly.aspect_ratio %q 无效（支持 16:9/9:16/1:1）", a.AspectRatio)
	}
	switch a.Resolution {
	case "", "720p", "1080p":
	default:
		return canvasInvalidf("assembly.resolution %q 无效（支持 720p/1080p）", a.Resolution)
	}
	switch a.FitMode {
	case "", "cover", "contain":
	default:
		return canvasInvalidf("assembly.fit_mode %q 无效（支持 cover/contain）", a.FitMode)
	}
	if len(a.Clips) > CanvasAssemblyMaxClips {
		return canvasInvalidf("assembly.clips 数量 %d 超过上限 %d", len(a.Clips), CanvasAssemblyMaxClips)
	}
	for idx, c := range a.Clips {
		if c.NodeID != "" && !CanvasID(c.NodeID) {
			return canvasInvalidf("assembly.clips[%d].node_id %q 必须为合法 UUID", idx, c.NodeID)
		}
		if c.TakeID != "" && !CanvasID(c.TakeID) {
			return canvasInvalidf("assembly.clips[%d].take_id %q 必须为合法 UUID", idx, c.TakeID)
		}
		if c.VideoID != "" && !CanvasID(c.VideoID) {
			return canvasInvalidf("assembly.clips[%d].video_id %q 必须为合法 UUID", idx, c.VideoID)
		}
		if c.VoiceoverAudioID != "" && !CanvasID(c.VoiceoverAudioID) {
			return canvasInvalidf("assembly.clips[%d].voiceover_audio_id %q 必须为合法 UUID", idx, c.VoiceoverAudioID)
		}
		if c.TrimStartMS < 0 || c.TrimEndMS < 0 || (c.TrimEndMS > 0 && c.TrimEndMS <= c.TrimStartMS) {
			return canvasInvalidf("assembly.clips[%d] trim_start_ms/trim_end_ms 区间无效", idx)
		}
		if !validCanvasUnitFloat(c.VideoVolume, 0, 2) || !validCanvasUnitFloat(c.VoiceoverVolume, 0, 2) {
			return canvasInvalidf("assembly.clips[%d] video_volume/voiceover_volume 须在 0–2 之间", idx)
		}
		switch c.Transition {
		case "", "none", "fade":
		default:
			return canvasInvalidf("assembly.clips[%d].transition %q 无效（支持 none/fade）", idx, c.Transition)
		}
		if c.TransitionMS < 0 || c.TransitionMS > 2000 {
			return canvasInvalidf("assembly.clips[%d].transition_ms 须在 0–2000 之间", idx)
		}
	}
	if a.ClimaxShotIndex != nil && (*a.ClimaxShotIndex < 0 || *a.ClimaxShotIndex >= CanvasAssemblyMaxClips) {
		return canvasInvalidf("assembly.climax_shot_index %d 超出范围 (0–%d)", *a.ClimaxShotIndex, CanvasAssemblyMaxClips-1)
	}
	if a.BGM != nil {
		if a.BGM.StartOffsetMS < 0 || a.BGM.StartOffsetMS > 600000 || (a.BGM.PresetTag != "" && !canvasSegment.MatchString(a.BGM.PresetTag)) {
			return canvasInvalidf("assembly.bgm.start_offset_ms 或 preset_tag 无效")
		}
		if a.BGM.AudioID != "" && !CanvasID(a.BGM.AudioID) {
			return canvasInvalidf("assembly.bgm.audio_id %q 必须为合法 UUID", a.BGM.AudioID)
		}
		if a.BGM.PresetID != "" && !canvasSegment.MatchString(a.BGM.PresetID) {
			return canvasInvalidf("assembly.bgm.preset_id %q 格式无效", a.BGM.PresetID)
		}
		if !canvasText(a.BGM.Prompt, 500) {
			return canvasInvalidf("assembly.bgm.prompt 超过 500 字符或含非法控制字符")
		}
		if !validCanvasUnitFloat(a.BGM.Volume, 0, 1.5) || a.BGM.FadeInMS < 0 || a.BGM.FadeInMS > 10000 || a.BGM.FadeOutMS < 0 || a.BGM.FadeOutMS > 10000 {
			return canvasInvalidf("assembly.bgm.volume (0–1.5) 或 fade_in_ms/fade_out_ms (0–10000) 超出范围")
		}
	}
	if a.Subtitles != nil {
		switch a.Subtitles.Style {
		case "", "cinematic", "outline", "pill", "bold_short":
		default:
			return canvasInvalidf("assembly.subtitles.style %q 无效（支持 cinematic/outline/pill/bold_short）", a.Subtitles.Style)
		}
		if len(a.Subtitles.Cues) > CanvasAssemblyMaxSubtitleCues {
			return canvasInvalidf("assembly.subtitles.cues 数量 %d 超过上限 %d", len(a.Subtitles.Cues), CanvasAssemblyMaxSubtitleCues)
		}
		for idx, cue := range a.Subtitles.Cues {
			if cue.StartMS < 0 || cue.EndMS <= cue.StartMS || cue.EndMS > CanvasAssemblyMaxDurationMS+10_000 {
				return canvasInvalidf("assembly.subtitles.cues[%d] 时间区间 [%d, %d] 无效", idx, cue.StartMS, cue.EndMS)
			}
			if !canvasText(cue.Text, 240) {
				return canvasInvalidf("assembly.subtitles.cues[%d].text 超过 240 字符或含非法控制字符", idx)
			}
		}
	}
	if len(a.Overlays) > CanvasAssemblyMaxOverlays {
		return canvasInvalidf("assembly.overlays 数量 %d 超过上限 %d", len(a.Overlays), CanvasAssemblyMaxOverlays)
	}
	for idx, ov := range a.Overlays {
		if !CanvasID(ov.OverlayID) {
			return canvasInvalidf("assembly.overlays[%d].overlay_id %q 必须为合法 UUID", idx, ov.OverlayID)
		}
		switch ov.Position {
		case "top-left", "top-right", "bottom-left", "bottom-right", "center":
		default:
			return canvasInvalidf("assembly.overlays[%d].position %q 无效", idx, ov.Position)
		}
		if !validCanvasUnitFloat(ov.MarginPct, 0, 20) || !validCanvasUnitFloat(ov.ScalePct, 4, 50) || !validCanvasUnitFloat(ov.Opacity, 0.05, 1.0) {
			return canvasInvalidf("assembly.overlays[%d] margin_pct/scale_pct/opacity 超出范围", idx)
		}
		switch ov.Timing {
		case "", "all", "intro", "outro", "custom":
		default:
			return canvasInvalidf("assembly.overlays[%d].timing %q 无效（支持 all/intro/outro/custom）", idx, ov.Timing)
		}
		if ov.StartMS < 0 || ov.EndMS < 0 || ov.DurationMS < 0 || ov.DurationMS > CanvasAssemblyMaxDurationMS {
			return canvasInvalidf("assembly.overlays[%d] 时间参数超出范围", idx)
		}
	}
	if a.OutroCard != nil {
		if a.OutroCard.OverlayID != "" && !CanvasID(a.OutroCard.OverlayID) {
			return canvasInvalidf("assembly.outro_card.overlay_id %q 必须为合法 UUID", a.OutroCard.OverlayID)
		}
		if !canvasText(a.OutroCard.Title, 80) || !canvasText(a.OutroCard.Subtitle, 140) {
			return canvasInvalidf("assembly.outro_card.title/subtitle 超过字数限制或含非法控制字符")
		}
		if a.OutroCard.DurationMS < 0 || a.OutroCard.DurationMS > 5000 {
			return canvasInvalidf("assembly.outro_card.duration_ms 须在 0–5000 之间")
		}
		if bg := strings.TrimSpace(a.OutroCard.BgColor); bg != "" && !validHexColor(bg) {
			return canvasInvalidf("assembly.outro_card.bg_color %q 必须为 #RRGGBB 十六进制颜色", bg)
		}
	}
	return nil
}

func validHexColor(s string) bool {
	if len(s) != 7 || s[0] != '#' {
		return false
	}
	for i := 1; i < 7; i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

// mergeCanvasAssembly keeps any user-configured fields in base and fills only missing defaults from incoming.
func mergeCanvasAssembly(base, incoming *CanvasAssemblySpec) *CanvasAssemblySpec {
	if incoming == nil {
		return base
	}
	if base == nil {
		cp := *incoming
		return &cp
	}
	out := *base
	if out.AspectRatio == "" {
		out.AspectRatio = incoming.AspectRatio
	}
	if out.Resolution == "" {
		out.Resolution = incoming.Resolution
	}
	if out.FitMode == "" {
		out.FitMode = incoming.FitMode
	}
	if out.ClimaxShotIndex == nil && incoming.ClimaxShotIndex != nil {
		index := *incoming.ClimaxShotIndex
		out.ClimaxShotIndex = &index
	}
	if out.BGM == nil && incoming.BGM != nil {
		bgm := *incoming.BGM
		out.BGM = &bgm
	} else if out.BGM != nil && incoming.BGM != nil {
		bgm := *out.BGM
		if strings.TrimSpace(bgm.Prompt) == "" {
			bgm.Prompt = incoming.BGM.Prompt
		}
		if bgm.PresetTag == "" {
			bgm.PresetTag = incoming.BGM.PresetTag
		}
		out.BGM = &bgm
	}
	if out.Subtitles == nil && incoming.Subtitles != nil {
		sub := *incoming.Subtitles
		out.Subtitles = &sub
	}
	if out.OutroCard == nil && incoming.OutroCard != nil {
		card := *incoming.OutroCard
		out.OutroCard = &card
	}
	return &out
}
