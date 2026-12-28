package commands

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const ttCutBoardFixture = `{"id":"board","title":" 雨夜 ","revision":12,"document":{
 "nodes":[{"id":"n1","kind":"video-draft","prompt":"Bearer hidden","voiceover_audio_id":"voice","narration":"雨中出发"},{"id":"n2","kind":"video","video_id":"v2"}],
 "assembly":{"aspect_ratio":"16:9","align_climax":true,"climax_shot_index":1,"clips":[{"enabled":true,"node_id":"n2","video_id":"v2","video_volume":0.5,"trim_start_ms":123,"trim_end_ms":3124},{"enabled":true,"node_id":"n1","take_id":"v1","voiceover_volume":0,"transition":"fade"}],"bgm":{"audio_id":"music","volume":0.1,"loop":true,"ducking":true,"fade_in_ms":100,"fade_out_ms":200}}},
 "assets":{"n2":{"available":true,"job":{"id":"v2","status":"completed","seconds":6}}},
 "attempts":[{"node_id":"n1","job":{"id":"v1","status":"completed","media_probe":{"measured":true,"duration_source":"probed","actual_video_duration_ms":4321,"url":"https://hidden"},"media_ref":{"fetchable":true,"fetch_path":"https://evil.test/?signature=hidden"}}}]}`

func runTTCut(t *testing.T, board, out string, args ...string) (int, string) {
	t.Helper()
	app := newCanvasExportTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.RawQuery != "" {
			t.Error("unexpected method or query")
		}
		path := strings.TrimPrefix(r.URL.Path, "/api/v1/cli/v1")
		switch path {
		case "/canvases/board":
			_, _ = fmt.Fprintf(w, `{"code":0,"data":%s}`, board)
		case "/canvases/audio/assets/voice", "/canvases/audio/assets/music":
			_, _ = fmt.Fprintf(w, `{"code":0,"data":{"id":%q,"status":"completed","media_probe":{"measured":true,"duration_source":"probed","actual_audio_duration_ms":4100},"cookie":"hidden"}}`, filepath.Base(path))
		case "/canvases/audio/presets/blue/content", "/video/jobs/v1/content", "/video/jobs/v2/content", "/canvases/audio/assets/music/content", "/canvases/audio/assets/voice/content":
			if !strings.Contains(strings.Join(args, " "), "--download-media") {
				t.Error("linked mode downloaded media")
			}
			_, _ = fmt.Fprint(w, path)
		default:
			t.Errorf("unexpected path %q", path)
			http.NotFound(w, r)
		}
	})
	var b bytes.Buffer
	app.Stdout, app.Stderr = &b, &b
	code := app.Execute(t.Context(), append([]string{"canvas", "export-ttcut", "board", "--out", out, "--json"}, args...))
	return code, b.String()
}

func checkTTCutJSON(t *testing.T, got any, want string) {
	t.Helper()
	var expected any
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, expected) {
		t.Fatalf("got %#v, want %s", got, want)
	}
}

func checkTTCutOffline(t *testing.T, stdout string, portable bool) {
	t.Helper()
	var result struct {
		Data struct {
			Offline map[string]any `json:"offline"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil || result.Data.Offline["openable"] != true ||
		result.Data.Offline["previewable"] != portable || result.Data.Offline["renderable"] != portable {
		t.Fatalf("invalid offline report %s (%v)", stdout, err)
	}
}

func checkTTCutItems(t *testing.T, items map[string]any) {
	t.Helper()
	for id, v := range items {
		item := v.(map[string]any)
		keys := strings.Fields("id type track_id placement source_in_ticks duration_ticks rate muted audio_linked audio_gain_db fade_in_ticks fade_out_ticks fit_mode label")
		if item["type"] == "caption" {
			keys = append(keys, "text", "style_ref")
			if item["style_ref"] != "style_bold_clean" || item["text"] == "" {
				t.Fatal(item)
			}
		} else {
			keys = append(keys, "asset_id")
		}
		for _, key := range keys {
			if item[key] == nil {
				t.Fatalf("%s missing %s", id, key)
			}
		}
		if len(item) != len(keys) || item["id"] != id || item["rate"] != 1.0 || item["audio_linked"] != true || item["fit_mode"] != "cover" || item["label"] == "" {
			t.Fatalf("unexpected TimelineItem %s: %#v", id, item)
		}
		switch item["track_id"] {
		case "v1":
			checkTTCutJSON(t, item["placement"], `{"mode":"spine"}`)
		case "a_music":
			if id == "music_2" {
				checkTTCutJSON(t, item["placement"], `{"mode":"absolute","start_ticks":984000}`)
			} else {
				checkTTCutJSON(t, item["placement"], `{"mode":"absolute","start_ticks":0}`)
			}
		case "a_dialogue", "c_sub":
			checkTTCutJSON(t, item["placement"], `{"mode":"item_edge","target_id":"c02","edge":"start","offset_ticks":0}`)
		default:
			t.Fatal(item)
		}
	}
}

func TestCanvasExportTTCut(t *testing.T) {
	for _, download := range []bool{false, true} {
		out := t.TempDir()
		args := []string{"--fps", "24"}
		mode := "linked"
		if download {
			args = append(args, "--download-media")
			mode = "portable"
		}
		code, stdout := runTTCut(t, ttCutBoardFixture, out, args...)
		if code != 0 {
			t.Fatal(stdout)
		}
		b, err := os.ReadFile(filepath.Join(out, "project.json"))
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{"hidden", "evil.test", "Bearer", "s2cli_", "cookie", "signature", "https://"} {
			if strings.Contains(string(b)+stdout, bad) {
				t.Fatalf("leaked %s", bad)
			}
		}
		var project map[string]any
		if err = json.Unmarshal(b, &project); err != nil {
			t.Fatal(err)
		}
		checkTTCutOffline(t, stdout, download)
		if _, exists := project["offline"]; exists || project["schema_version"] != "1.0" || project["carry_mode"] != mode ||
			project["name"] != "雨夜" || project["revision"] != 1.0 || project["active_sequence_id"] != "seq_main" || !strings.HasPrefix(project["project_id"].(string), "prj_") {
			t.Fatal(string(b))
		}
		checkTTCutJSON(t, project["checkpoints"], "[]")
		checkTTCutJSON(t, project["idempotency_log"], "{}")
		checkTTCutJSON(t, project["timing_policy"], `{"master":"dialogue","protect_dialogue":true,"max_video_rate_delta":0.05,"max_freeze_ms":500}`)
		checkTTCutJSON(t, project["styles"], `{"style_bold_clean":{"id":"style_bold_clean","name":"Clean","font_id":"system_sans","font_family":"sans-serif","font_size":56,"line_height":1.3,"color":"#FFFFFF"}}`)
		origin := project["origin"].(map[string]any)
		if origin["type"] != "sub2api_canvas" || origin["canvas_id"] != "board" || origin["canvas_revision"] != 12.0 || !strings.HasPrefix(origin["snapshot_digest"].(string), "sha256:") {
			t.Fatal(origin)
		}
		checkTTCutJSON(t, origin["ordering"], `{"source":"authored","confidence":"confirmed"}`)
		checkTTCutJSON(t, origin["unselected_takes"], "[]")
		checkTTCutJSON(t, origin["shot_origins"], `{"c01":{"node_id":"n2","take_id":"v2","video_id":"v2"},"c02":{"node_id":"n1","take_id":"v1","video_id":"v1"}}`)
		checkTTCutJSON(t, origin["bgm_options"], `{"loop":true,"ducking":true}`)
		seq := project["sequences"].(map[string]any)["seq_main"].(map[string]any)
		if seq["id"] != "seq_main" || seq["name"] != "Main" || seq["climax_item_id"] != "c02" ||
			seq["ticks_per_second"] != 240000.0 || seq["width"] != 1920.0 || seq["height"] != 1080.0 || seq["sample_rate"] != 48000.0 || seq["color_space"] != "bt709" {
			t.Fatal(seq)
		}
		checkTTCutJSON(t, seq["safe_area"], `{"top":0.05,"right":0.05,"bottom":0.12,"left":0.05,"preset":"landscape_default"}`)
		checkTTCutJSON(t, seq["fps"], `{"num":24,"den":1}`)
		checkTTCutJSON(t, seq["tracks"], `[
			{"id":"v1","name":"主故事线","kind":"video","role":"primary","order":0,"muted":false,"locked":false},
			{"id":"a_dialogue","name":"旁白","kind":"audio","role":"dialogue","order":1,"muted":false,"locked":false},
			{"id":"a_music","name":"背景音乐","kind":"audio","role":"music","order":2,"muted":false,"locked":false},
			{"id":"c_sub","name":"字幕","kind":"caption","role":"subtitle","order":3,"muted":false,"locked":false}]`)
		checkTTCutJSON(t, seq["transitions"], `[{"id":"tr_c02","from":"c01","to":"c02","effect_id":"tt.transition.cross_dissolve","version":1,"timing_mode":"overlap","duration_ticks":96000,"alignment":"center","on_insufficient_handles":"shorten"}]`)
		checkTTCutJSON(t, seq["spine"], `["c01","c02"]`)
		spine := seq["spine"].([]any)
		items := seq["items"].(map[string]any)
		first := items[spine[0].(string)].(map[string]any)
		second := items[spine[1].(string)].(map[string]any)
		checkTTCutItems(t, items)
		if first["source_in_ticks"] != float64(123*240) || first["duration_ticks"] != float64(3001*240) || second["duration_ticks"] != float64(4321*240) {
			t.Fatal(seq)
		}
		voice, music := items["vo_c02"].(map[string]any), items["music"].(map[string]any)
		repeat := items["music_2"].(map[string]any)
		if math.Abs(first["audio_gain_db"].(float64)+6.020599913279624) > 1e-9 || first["muted"] != false ||
			second["audio_gain_db"] != 0.0 || second["muted"] != false || voice["muted"] != true || voice["audio_gain_db"] != 0.0 ||
			math.Abs(music["audio_gain_db"].(float64)+20) > 1e-9 || music["fade_in_ticks"] != 24000.0 || music["fade_out_ticks"] != 0.0 ||
			music["duration_ticks"] != 984000.0 || repeat["duration_ticks"] != 677280.0 || repeat["fade_in_ticks"] != 0.0 || repeat["fade_out_ticks"] != 48000.0 ||
			items["cap_c02"].(map[string]any)["text"] != "雨中出发" {
			t.Fatal(items)
		}
		assets := project["assets"].(map[string]any)
		if len(assets) != 4 {
			t.Fatal(assets)
		}
		probe := assets[first["asset_id"].(string)].(map[string]any)["media_probe"].(map[string]any)
		if probe["measured"] != false || probe["duration_source"] != "estimated" {
			t.Fatal(probe)
		}
		for id, v := range assets {
			asset := v.(map[string]any)
			checkTTCutJSON(t, asset["excluded_ranges"], "[]")
			if asset["id"] != id || asset["kind"] != strings.SplitN(id, "_", 2)[0] || asset["name"] != id || asset["media_probe"] == nil {
				t.Fatal(asset)
			}
			loc := asset["locations"].([]any)[0].(map[string]any)
			if _, exists := loc["type"]; exists || len(loc) != 2 {
				t.Fatal(loc)
			}
			if !download {
				if loc["kind"] != "cloud" || !strings.HasPrefix(loc["fetch_path"].(string), "/api/v1/cli/v1/") {
					t.Fatal(loc)
				}
				continue
			}
			rel := loc["path"].(string)
			if !filepath.IsLocal(rel) || !strings.HasPrefix(rel, "media/") || loc["kind"] != "project_relative" {
				t.Fatal(loc)
			}
			data, err := os.ReadFile(filepath.Join(out, rel))
			if err != nil || fmt.Sprintf("%x", sha256.Sum256(data)) != asset["content_sha256"] || float64(len(data)) != asset["byte_size"] {
				t.Fatal(asset, err)
			}
			original, err := os.ReadFile(filepath.Join(out, "assets", filepath.Base(rel)))
			if err != nil || !bytes.Equal(data, original) {
				t.Fatalf("missing or mismatched downloaded original %s: %v", rel, err)
			}
		}
	}
}

func TestCanvasExportTTCutVerticalAndGainLimits(t *testing.T) {
	raw := strings.NewReplacer(`"title":" 雨夜 "`, `"title":"Bearer hidden"`, `"aspect_ratio":"16:9",`, "",
		`"video_volume":0.5`, `"video_volume":0.00001`, `"voiceover_volume":0`, `"voiceover_volume":5`, `"volume":0.1`, `"volume":0`).Replace(ttCutBoardFixture)
	out := t.TempDir()
	if code, stdout := runTTCut(t, raw, out); code != 0 {
		t.Fatal(stdout)
	}
	b, err := os.ReadFile(filepath.Join(out, "project.json"))
	if err != nil {
		t.Fatal(err)
	}
	var project ttCutProject
	if err = json.Unmarshal(b, &project); err != nil {
		t.Fatal(err)
	}
	seq := project.Sequences["seq_main"]
	checkTTCutJSON(t, seq.SafeArea, `{"top":0.10,"right":0.06,"bottom":0.18,"left":0.06,"preset":"vertical_short"}`)
	if project.Name != "Untitled Canvas" || seq.Width != 1080 || seq.Height != 1920 ||
		seq.Items["c01"].AudioGainDB != -60 || seq.Items["vo_c02"].AudioGainDB != 12 ||
		!seq.Items["music"].Muted || seq.Items["music"].AudioGainDB != 0 {
		t.Fatal(string(b))
	}
}

func TestCanvasExportTTCutInferredOrderAndOffline(t *testing.T) {
	const board = `{"revision":6,"document":{"nodes":[{"kind":"video-draft","id":"right","pinned_id":"pin","x":20,"narration":"Cookie: hidden"},{"kind":"video-draft","id":"left","x":0}],"edges":[{"source":"right","target":"left"}],"assembly":{"bgm":{"preset_id":"blue"}}},"attempts":[{"node_id":"right","job":{"id":"pin","status":"completed","media_ref":{"fetchable":false}}},{"node_id":"right","job":{"id":"unused","status":"completed"}},{"node_id":"left","job":{"id":"v2","status":"completed","media_probe":{"measured":false,"actual_video_duration_ms":123}}}]}`
	out := t.TempDir()
	code, stdout := runTTCut(t, board, out, "--download-media", "--aspect-ratio", "1:1", "--fps", "60")
	if code != 0 {
		t.Fatal(stdout)
	}
	data, err := os.ReadFile(filepath.Join(out, "project.json"))
	if err != nil {
		t.Fatal(err)
	}
	var project ttCutProject
	if err = json.Unmarshal(data, &project); err != nil {
		t.Fatal(err)
	}
	seq := project.Sequences["seq_main"]
	checkTTCutOffline(t, stdout, false)
	checkTTCutJSON(t, seq.SafeArea, `{"top":0.06,"right":0.06,"bottom":0.12,"left":0.06,"preset":"square_default"}`)
	if project.Name != "Untitled Canvas" || project.Assets["preset_blue"].Kind != "audio" || project.CarryMode != "linked" || len(project.Assets["video_pin"].Locations) != 0 || project.Assets["video_v2"].Probe.VideoDuration != 0 {
		t.Fatal(string(data))
	}
	if seq.Width != 1080 || seq.Height != 1080 || seq.Items[seq.Spine[0]].AssetID != "video_pin" || seq.Items[seq.Spine[1]].AssetID != "video_v2" {
		t.Fatal(seq)
	}
	if !strings.Contains(string(data), "needs_review") || !strings.Contains(string(data), "unused") || strings.Contains(string(data), "hidden") {
		t.Fatal(string(data))
	}
}

func TestCanvasExportTTCutAtomicIntegrityFailure(t *testing.T) {
	out := t.TempDir()
	path := filepath.Join(out, "project.json")
	if err := os.WriteFile(path, []byte("previous"), 0600); err != nil {
		t.Fatal(err)
	}
	bad := strings.Replace(ttCutBoardFixture, `"seconds":6`, `"seconds":6,"content_sha256":"`+strings.Repeat("a", 64)+`"`, 1)
	code, stdout := runTTCut(t, bad, out, "--download-media")
	b, err := os.ReadFile(path)
	if code == 0 || !strings.Contains(stdout, "integrity mismatch") || err != nil || string(b) != "previous" {
		t.Fatalf("output %s, project %s, err %v", stdout, b, err)
	}
	for _, dir := range []string{"assets", "media"} {
		if entries, err := os.ReadDir(filepath.Join(out, dir)); err != nil || len(entries) != 0 {
			t.Fatal(entries, err)
		}
	}
}

func TestCanvasExportTTCutSubtitleAndTransitionTiming(t *testing.T) {
	raw := strings.Replace(ttCutBoardFixture, `"trim_end_ms":3124`, `"trim_end_ms":623`, 1)
	raw = strings.Replace(raw, `"bgm":`, `"subtitles":{"enabled":true,"cues":[{"start_ms":101,"end_ms":305,"text":"台词"}]},"bgm":`, 1)
	out := t.TempDir()
	if code, stdout := runTTCut(t, raw, out); code != 0 {
		t.Fatal(stdout)
	}
	b, err := os.ReadFile(filepath.Join(out, "project.json"))
	if err != nil {
		t.Fatal(err)
	}
	var project ttCutProject
	if err = json.Unmarshal(b, &project); err != nil {
		t.Fatal(err)
	}
	seq := project.Sequences["seq_main"]
	checkTTCutJSON(t, seq.Items["sub_1"].Placement, `{"mode":"absolute","start_ticks":24240}`)
	if len(seq.Transitions) != 1 || seq.Transitions[0]["duration_ticks"] != float64(200*240) || seq.Items["sub_1"].Duration != 204*240 || seq.Items["sub_1"].StyleRef != "style_bold_clean" {
		t.Fatal(seq)
	}
}

func TestCanvasExportTTCutFadeOverlapClampsPreviousCaptionAndProtectsMeasuredVoice(t *testing.T) {
	withCaption := strings.Replace(ttCutBoardFixture,
		`{"id":"n2","kind":"video","video_id":"v2"}`,
		`{"id":"n2","kind":"video","video_id":"v2","narration":"第一镜旁白"}`, 1)
	out := t.TempDir()
	if code, stdout := runTTCut(t, withCaption, out); code != 0 {
		t.Fatal(stdout)
	}
	b, err := os.ReadFile(filepath.Join(out, "project.json"))
	if err != nil {
		t.Fatal(err)
	}
	var project ttCutProject
	if err = json.Unmarshal(b, &project); err != nil {
		t.Fatal(err)
	}
	seq := project.Sequences["seq_main"]
	expected := int64((3001 - 400) * 240)
	if seq.Items["cap_c01"] == nil || seq.Items["cap_c01"].Duration != expected {
		t.Fatalf("expected cap_c01 clamped to %d, got %+v", expected, seq.Items["cap_c01"])
	}

	withBothVoices := strings.Replace(ttCutBoardFixture,
		`{"id":"n2","kind":"video","video_id":"v2"}`,
		`{"id":"n2","kind":"video","video_id":"v2","narration":"第一镜旁白","voiceover_audio_id":"voice"}`, 1)
	out2 := t.TempDir()
	if code, stdout := runTTCut(t, withBothVoices, out2); code != 0 {
		t.Fatal(stdout)
	}
	b2, err := os.ReadFile(filepath.Join(out2, "project.json"))
	if err != nil {
		t.Fatal(err)
	}
	var project2 ttCutProject
	if err = json.Unmarshal(b2, &project2); err != nil {
		t.Fatal(err)
	}
	seq2 := project2.Sequences["seq_main"]
	if len(seq2.Transitions) != 0 {
		t.Fatalf("expected overlap transition skipped to protect measured dialogue without collision, got %+v", seq2.Transitions)
	}
}

func TestCanvasExportTTCutUnsafePaths(t *testing.T) {
	for _, bad := range []string{"../escape", "%2fescape", "https://evil.test", "..", "x?token=hidden", "a\\b"} {
		out := t.TempDir()
		code, _ := runTTCut(t, strings.ReplaceAll(ttCutBoardFixture, "v2", bad), out, "--download-media")
		if _, err := os.Stat(filepath.Join(out, "project.json")); code == 0 || !os.IsNotExist(err) {
			t.Fatalf("accepted %q", bad)
		}
	}
	for _, dir := range []string{"assets", "media"} {
		out, external := t.TempDir(), t.TempDir()
		if err := os.Symlink(external, filepath.Join(out, dir)); err != nil {
			t.Skip(err)
		}
		code, _ := runTTCut(t, ttCutBoardFixture, out, "--download-media")
		if entries, err := os.ReadDir(external); code == 0 || err != nil || len(entries) != 0 {
			t.Fatalf("%s symlink not rejected", dir)
		}
	}
}
