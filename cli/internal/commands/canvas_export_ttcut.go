package commands

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const ttCutTicksPerSecond int64 = 240_000
const ttCutTicksPerMS = ttCutTicksPerSecond / 1000

// Keep millisecond conversions exact for JSON clients using IEEE-754 numbers.
const ttCutMaxTicks int64 = (1 << 53) - 1
const ttCutMaxMS = ttCutMaxTicks / ttCutTicksPerMS

// IDs are single path segments. Never use URLs or fetch paths supplied by a board.
var ttCutID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)
var ttCutSensitive = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://|bearer\s+|s2cli_(at|rt|dc|code)_|gh[pousr]_[a-z0-9]{16,}|AKIA[A-Z0-9]{16}|AIza[a-z0-9_-]{20,}|sk-[a-z0-9_-]{8,}|eyJ[\w-]+\.[\w-]+\.[\w-]+|(?:authorization|cookie|api[_ -]?key|password|secret|token|signature|credential|sig)["']?\s*[:=])`)

func ttCutValidID(id string) bool { return ttCutID.MatchString(id) && !ttCutSensitive.MatchString(id) }

type ttCutClip struct {
	NodeID       string   `json:"node_id"`
	VideoID      string   `json:"video_id"`
	TakeID       string   `json:"take_id"`
	Enabled      *bool    `json:"enabled"`
	TrimStart    int64    `json:"trim_start_ms"`
	TrimEnd      int64    `json:"trim_end_ms"`
	Transition   string   `json:"transition"`
	TransitionMS int64    `json:"transition_ms"`
	VideoVolume  *float64 `json:"video_volume"`
	Voiceover    string   `json:"voiceover_audio_id"`
	VoiceVolume  *float64 `json:"voiceover_volume"`
}

type ttCutAssembly struct {
	AspectRatio string      `json:"aspect_ratio"`
	FitMode     string      `json:"fit_mode"`
	Clips       []ttCutClip `json:"clips"`
	AlignClimax bool        `json:"align_climax"`
	ClimaxIndex *int        `json:"climax_shot_index"`
	BGM         struct {
		AudioID     string   `json:"audio_id"`
		PresetID    string   `json:"preset_id"`
		StartOffset int64    `json:"start_offset_ms"`
		Volume      *float64 `json:"volume"`
		Loop        bool     `json:"loop"`
		Ducking     bool     `json:"ducking"`
		FadeIn      int64    `json:"fade_in_ms"`
		FadeOut     int64    `json:"fade_out_ms"`
	} `json:"bgm"`
	Subtitles struct {
		Enabled bool `json:"enabled"`
		Cues    []struct {
			Start int64  `json:"start_ms"`
			End   int64  `json:"end_ms"`
			Text  string `json:"text"`
		} `json:"cues"`
	} `json:"subtitles"`
}

type ttCutProject struct {
	Schema           string                     `json:"schema_version"`
	ID               string                     `json:"project_id"`
	Name             string                     `json:"name"`
	Revision         int                        `json:"revision"`
	CarryMode        string                     `json:"carry_mode"`
	Origin           map[string]any             `json:"origin"`
	Policy           map[string]any             `json:"timing_policy"`
	Assets           map[string]*ttCutAsset     `json:"assets"`
	Styles           map[string]map[string]any  `json:"styles"`
	Sequences        map[string]*ttCutSequence  `json:"sequences"`
	ActiveSequenceID string                     `json:"active_sequence_id"`
	Checkpoints      []json.RawMessage          `json:"checkpoints"`
	IdempotencyLog   map[string]json.RawMessage `json:"idempotency_log"`
	Offline          map[string]any             `json:"-"`
}

type ttCutSequence struct {
	ID             string                `json:"id"`
	Name           string                `json:"name"`
	Width          int                   `json:"width"`
	Height         int                   `json:"height"`
	FPS            map[string]int        `json:"fps"`
	TicksPerSecond int64                 `json:"ticks_per_second"`
	SampleRate     int                   `json:"sample_rate"`
	ColorSpace     string                `json:"color_space"`
	SafeArea       map[string]any        `json:"safe_area"`
	ClimaxItemID   string                `json:"climax_item_id,omitempty"`
	Spine          []string              `json:"spine"`
	Tracks         []map[string]any      `json:"tracks"`
	Items          map[string]*ttCutItem `json:"items"`
	Transitions    []map[string]any      `json:"transitions"`
}

// TimelineItem and Placement reject unknown fields in ttcut-core. Keep canvas
// provenance and assembly options in the project origin, outside these records.
type ttCutItem struct {
	ID          string         `json:"id"`
	Type        string         `json:"type"`
	AssetID     string         `json:"asset_id,omitempty"`
	TrackID     string         `json:"track_id"`
	Placement   map[string]any `json:"placement"`
	SourceIn    int64          `json:"source_in_ticks"`
	Duration    int64          `json:"duration_ticks"`
	Rate        float64        `json:"rate"`
	Muted       bool           `json:"muted"`
	AudioLinked bool           `json:"audio_linked"`
	AudioGainDB float64        `json:"audio_gain_db"`
	FadeIn      int64          `json:"fade_in_ticks"`
	FadeOut     int64          `json:"fade_out_ticks"`
	FitMode     string         `json:"fit_mode"`
	Text        string         `json:"text,omitempty"`
	StyleRef    string         `json:"style_ref,omitempty"`
	Label       string         `json:"label"`
}

func (s *ttCutSequence) addItem(id, kind, track string, placement map[string]any, duration int64) *ttCutItem {
	item := &ttCutItem{ID: id, Type: kind, TrackID: track, Placement: placement, Duration: duration,
		Rate: 1, AudioLinked: true, FitMode: "cover", Label: id}
	s.Items[id] = item
	return item
}

func (item *ttCutItem) setMedia(asset *ttCutAsset, sourceIn int64, volume *float64) {
	item.AssetID, item.Label, item.SourceIn = asset.ID, asset.Name, sourceIn
	if volume != nil {
		item.Muted = *volume <= 0
		if !item.Muted {
			item.AudioGainDB = min(12, max(-60, 20*math.Log10(*volume)))
		}
	}
}

func (s *ttCutSequence) addCaption(id string, placement map[string]any, duration int64, text string) {
	item := s.addItem(id, "caption", "c_sub", placement, duration)
	item.Text, item.StyleRef = ttCutCaption(text), "style_bold_clean"
}

func (a *App) cmdCanvasExportTTCut(ctx context.Context, api *apiHelper, args []string) (any, error) {
	const usage = "ttapi canvas export-ttcut <canvas_id> --out DIR [--aspect-ratio 9:16|16:9|1:1] [--fps 30|24|25|60] [--download-media] [--json]"
	fs := flag.NewFlagSet("canvas export-ttcut", flag.ContinueOnError)
	out := fs.String("out", "", "TT Cut project directory")
	aspect := fs.String("aspect-ratio", "", "Output aspect ratio (defaults to canvas or 9:16)")
	fps := fs.Int("fps", 30, "Output frame rate")
	download := fs.Bool("download-media", false, "Collect verified video, dialogue and music originals")
	if hasAnyHelpArg(args) {
		return formatFlagHelp(fs, usage), nil
	}
	if len(args) == 0 || !ttCutValidID(args[0]) {
		return nil, errors.New("provide a valid canvas id")
	}
	if h, shown, err := parseFlagSet(fs, args[1:], usage); shown || err != nil {
		return h, err
	}
	if fs.NArg() != 0 || strings.TrimSpace(*out) == "" {
		return nil, fmt.Errorf("usage: %s", usage)
	}
	switch *fps {
	case 24, 25, 30, 60:
	default:
		return nil, errors.New("--fps must be 24, 25, 30 or 60")
	}
	switch *aspect {
	case "", "9:16", "16:9", "1:1":
	default:
		return nil, errors.New("invalid --aspect-ratio")
	}
	raw, err := api.doJSONGet(ctx, "/canvases/"+args[0], nil)
	if err != nil {
		return nil, err
	}
	project, err := compileTTCut(ctx, api, args[0], raw, *aspect, *fps)
	if err != nil {
		return nil, err
	}
	if err = project.write(ctx, api, *out, *download); err != nil {
		return nil, err
	}
	return map[string]any{"path": filepath.Join(*out, "project.json"), "carry_mode": project.CarryMode, "offline": project.Offline, "shots": len(project.Sequences["seq_main"].Spine), "ordering": project.Origin["ordering"]}, nil
}

func compileTTCut(ctx context.Context, api *apiHelper, id string, raw json.RawMessage, aspect string, fps int) (*ttCutProject, error) {
	var board struct {
		canvasExportSnapshot
		Title string `json:"title"`
	}
	if json.Unmarshal(raw, &board) != nil || board.Document == nil || (board.ID != "" && board.ID != id) {
		return nil, errors.New("invalid canvas snapshot")
	}
	var assembly ttCutAssembly
	if b := board.Document.Assembly; len(b) > 0 && json.Unmarshal(b, &assembly) != nil {
		return nil, errors.New("invalid canvas assembly")
	}
	ordering := map[string]string{"source": "authored", "confidence": "confirmed"}
	if len(assembly.Clips) == 0 {
		inferred, err := board.assembly(false)
		if err != nil {
			return nil, err
		}
		if err = json.Unmarshal(inferred["clips"], &assembly.Clips); err != nil {
			return nil, err
		}
		ordering = map[string]string{"source": "inferred", "confidence": "needs_review"}
	}
	if aspect == "" {
		aspect = assembly.AspectRatio
	}
	seq := &ttCutSequence{
		ID: "seq_main", Name: "Main",
		Width: 1080, Height: 1920, FPS: map[string]int{"num": fps, "den": 1}, TicksPerSecond: ttCutTicksPerSecond, SampleRate: 48000, ColorSpace: "bt709",
		SafeArea: map[string]any{"top": 0.10, "right": 0.06, "bottom": 0.18, "left": 0.06, "preset": "vertical_short"},
		Tracks: []map[string]any{
			{"id": "v1", "name": "主故事线", "kind": "video", "role": "primary", "order": 0, "muted": false, "locked": false},
			{"id": "a_dialogue", "name": "旁白", "kind": "audio", "role": "dialogue", "order": 1, "muted": false, "locked": false},
			{"id": "a_music", "name": "背景音乐", "kind": "audio", "role": "music", "order": 2, "muted": false, "locked": false},
			{"id": "c_sub", "name": "字幕", "kind": "caption", "role": "subtitle", "order": 3, "muted": false, "locked": false},
		},
		Items: map[string]*ttCutItem{}, Transitions: []map[string]any{},
	}
	switch aspect {
	case "16:9":
		seq.Width, seq.Height = 1920, 1080
		seq.SafeArea = map[string]any{"top": 0.05, "right": 0.05, "bottom": 0.12, "left": 0.05, "preset": "landscape_default"}
	case "1:1":
		seq.Height = 1080
		seq.SafeArea = map[string]any{"top": 0.06, "right": 0.06, "bottom": 0.12, "left": 0.06, "preset": "square_default"}
	}
	name := strings.TrimSpace(board.Title)
	if name == "" || ttCutSensitive.MatchString(name) {
		name = "Untitled Canvas"
	}
	shotOrigins := map[string]map[string]string{}
	// Hash the source snapshot; no raw canvas, job, credential or generation payload is serialized.
	digest := sha256.Sum256(raw)
	project := &ttCutProject{Schema: "1.0", ID: fmt.Sprintf("prj_%x", digest[:12]), Name: name, Revision: 1, CarryMode: "linked",
		Origin: map[string]any{"type": "sub2api_canvas", "canvas_id": id, "canvas_revision": board.Revision, "snapshot_digest": fmt.Sprintf("sha256:%x", digest), "ordering": ordering, "shot_origins": shotOrigins},
		Policy: map[string]any{"master": "dialogue", "protect_dialogue": true, "max_video_rate_delta": 0.05, "max_freeze_ms": 500},
		Styles: map[string]map[string]any{"style_bold_clean": {"id": "style_bold_clean", "name": "Clean", "font_id": "system_sans", "font_family": "sans-serif", "font_size": math.Max(12, math.Round(float64(seq.Height)*0.052)), "line_height": 1.3, "color": "#FFFFFF"}},
		Assets: map[string]*ttCutAsset{}, Sequences: map[string]*ttCutSequence{seq.ID: seq}, ActiveSequenceID: seq.ID,
		Checkpoints: []json.RawMessage{}, IdempotencyLog: map[string]json.RawMessage{}}
	nodes := map[string]canvasExportNode{}
	jobs := map[string]ttCutMedia{}
	for _, n := range board.Document.Nodes {
		nodes[n.ID] = n
	}
	for _, a := range board.Assets {
		if a.Available && a.Job.ID != "" {
			jobs[a.Job.ID] = a.Job
		}
	}
	for _, a := range board.Attempts {
		if !a.Unavailable && a.Job.ID != "" {
			jobs[a.Job.ID] = a.Job
		}
	}
	var previousDuration, total int64
	var previous string
	for i, clip := range assembly.Clips {
		if clip.Enabled != nil && !*clip.Enabled {
			continue
		}
		node := nodes[clip.NodeID]
		if clip.VideoID == "" {
			clip.VideoID = clip.TakeID
		}
		if clip.VideoID == "" {
			clip.VideoID = node.VideoID
		}
		if clip.TakeID == "" {
			clip.TakeID = clip.VideoID
		}
		if !ttCutValidID(clip.VideoID) || !ttCutValidID(clip.TakeID) || (clip.NodeID != "" && !ttCutValidID(clip.NodeID)) {
			return nil, errors.New("invalid canvas clip identity")
		}
		job := jobs[clip.VideoID]
		if job.ID != "" && job.Status != "completed" {
			continue
		}
		asset, err := project.asset(ctx, api, "video", clip.VideoID, job)
		if err != nil {
			return nil, err
		}
		end := asset.durationMS
		if clip.TrimEnd > 0 && (end == 0 || !asset.Probe.Measured || clip.TrimEnd < end) {
			end = clip.TrimEnd
		}
		if clip.TransitionMS < 0 || clip.TransitionMS > ttCutMaxMS || clip.TrimEnd < 0 || clip.TrimStart < 0 || end <= clip.TrimStart || end > ttCutMaxMS {
			return nil, fmt.Errorf("invalid source range for clip %d", i+1)
		}
		duration := (end - clip.TrimStart) * ttCutTicksPerMS
		itemID := fmt.Sprintf("c%02d", i+1)
		seq.Spine = append(seq.Spine, itemID)
		item := seq.addItem(itemID, "video", "v1", map[string]any{"mode": "spine"}, duration)
		item.setMedia(asset, clip.TrimStart*ttCutTicksPerMS, clip.VideoVolume)
		shotOrigins[itemID] = map[string]string{"node_id": clip.NodeID, "take_id": clip.TakeID, "video_id": clip.VideoID}
		if assembly.FitMode == "cover" || assembly.FitMode == "contain" {
			item.FitMode = assembly.FitMode
		}
		if clip.Voiceover == "" {
			clip.Voiceover = node.Voiceover
		}
		if previous != "" && clip.Transition == "fade" {
			ms := clip.TransitionMS
			if ms <= 0 {
				ms = 400
			}
			overlap := min(ms*ttCutTicksPerMS, min(previousDuration, duration)*2/5)
			if clip.Voiceover != "" {
				if prevVo := seq.Items["vo_"+previous]; prevVo != nil && prevVo.Duration > previousDuration-overlap {
					if a := project.Assets[prevVo.AssetID]; a != nil && a.Probe.Measured {
						overlap = max(0, previousDuration-prevVo.Duration)
					}
				}
			}
			if overlap > 50*ttCutTicksPerMS {
				seq.Transitions = append(seq.Transitions, map[string]any{"id": "tr_" + itemID, "from": previous, "to": itemID,
					"effect_id": "tt.transition.cross_dissolve", "version": 1, "timing_mode": "overlap", "duration_ticks": overlap,
					"alignment": "center", "on_insufficient_handles": "shorten"})
				total -= overlap
				limit := previousDuration - overlap
				if prevCap := seq.Items["cap_"+previous]; prevCap != nil && prevCap.Duration > limit {
					prevCap.Duration = limit
				}
				if clip.Voiceover != "" {
					if prevVo := seq.Items["vo_"+previous]; prevVo != nil && prevVo.Duration > limit {
						prevVo.Duration = limit
					}
				}
			}
		}
		total += duration
		if total > ttCutMaxTicks {
			return nil, errors.New("timeline exceeds exact tick range")
		}
		previousDuration, previous = duration, itemID
		if assembly.AlignClimax && assembly.ClimaxIndex != nil && *assembly.ClimaxIndex == i {
			seq.ClimaxItemID = itemID
		}
		anchor := map[string]any{"mode": "item_edge", "target_id": itemID, "edge": "start", "offset_ticks": 0}
		if clip.Voiceover != "" {
			voice, err := project.asset(ctx, api, "audio", clip.Voiceover, ttCutMedia{})
			if err != nil {
				return nil, err
			}
			voiceDuration := duration
			if voice.durationMS > 0 {
				voiceDuration = min(duration, voice.durationMS*ttCutTicksPerMS)
			}
			seq.addItem("vo_"+itemID, "audio", "a_dialogue", anchor, voiceDuration).setMedia(voice, 0, clip.VoiceVolume)
		}
		if node.Narration != "" && (!assembly.Subtitles.Enabled || len(assembly.Subtitles.Cues) == 0) {
			seq.addCaption("cap_"+itemID, anchor, duration, node.Narration)
		}
	}
	if len(seq.Spine) == 0 {
		return nil, errors.New("canvas has no completed video shots to export")
	}
	unselected := []string{}
	for _, a := range board.Attempts {
		if !a.Unavailable && a.Job.Status == "completed" && ttCutValidID(a.Job.ID) && project.Assets["video_"+a.Job.ID] == nil {
			unselected = append(unselected, a.Job.ID)
		}
	}
	project.Origin["unselected_takes"] = unselected
	if assembly.Subtitles.Enabled {
		for i, cue := range assembly.Subtitles.Cues {
			if cue.Start < 0 || cue.End <= cue.Start || cue.End > ttCutMaxMS {
				return nil, errors.New("invalid subtitle range")
			}
			seq.addCaption(fmt.Sprintf("sub_%d", i+1), map[string]any{"mode": "absolute", "start_ticks": cue.Start * ttCutTicksPerMS}, (cue.End-cue.Start)*ttCutTicksPerMS, cue.Text)
		}
	}
	bgm := assembly.BGM
	if bgm.AudioID != "" || bgm.PresetID != "" {
		if min(bgm.StartOffset, bgm.FadeIn, bgm.FadeOut) < 0 || max(bgm.StartOffset, bgm.FadeIn, bgm.FadeOut) > ttCutMaxMS {
			return nil, errors.New("invalid music timing")
		}
		kind, resource := "audio", bgm.AudioID
		if resource == "" {
			kind, resource = "preset", bgm.PresetID
		}
		music, err := project.asset(ctx, api, kind, resource, ttCutMedia{})
		if err != nil {
			return nil, err
		}
		project.Origin["bgm_options"] = map[string]bool{"loop": bgm.Loop, "ducking": bgm.Ducking}
		// The compiler checks each source range and has no item-level loop flag.
		// Split only at known source boundaries, with fades at the outer edges.
		sourceIn := bgm.StartOffset * ttCutTicksPerMS
		for start, part := int64(0), 1; start < total; part++ {
			// Bound expansion of an untrusted, very short loop on a huge timeline.
			if part > 10_000 {
				return nil, errors.New("music loop would create too many timeline items")
			}
			duration := total - start
			if music.durationMS > 0 {
				duration = min(duration, music.durationMS*ttCutTicksPerMS-sourceIn)
			}
			if duration <= 0 {
				return nil, errors.New("invalid music source range")
			}
			id := "music"
			if part > 1 {
				id = fmt.Sprintf("music_%d", part)
			}
			item := seq.addItem(id, "audio", "a_music", map[string]any{"mode": "absolute", "start_ticks": start}, duration)
			item.setMedia(music, sourceIn, bgm.Volume)
			if part == 1 {
				item.FadeIn = bgm.FadeIn * ttCutTicksPerMS
			}
			start += duration
			if !bgm.Loop || start == total {
				item.FadeOut = bgm.FadeOut * ttCutTicksPerMS
				break
			}
			sourceIn = 0
		}
	}
	return project, nil
}

func ttCutCaption(s string) string {
	if ttCutSensitive.MatchString(s) {
		return "[已省略敏感字幕]"
	}
	return s
}

func writeTTCutJSON(dir string, project *ttCutProject) error {
	tmp, err := os.CreateTemp(dir, ".project-*.tmp")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	enc := json.NewEncoder(tmp)
	enc.SetIndent("", "  ")
	err = enc.Encode(project)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, "project.json"))
}
