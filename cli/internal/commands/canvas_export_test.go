package commands

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/cli/internal/auth"
)

const autoExportBoard = `{
	"document":{"assembly":{"aspect_ratio":"9:16","subtitles":{"enabled":true}},"nodes":[
		{"id":"attached","kind":"video","x":0,"video_id":"attached-video"},
		{"id":"draft","kind":"video-draft","x":500,"pinned_id":"older-pinned","voiceover_audio_id":"narration"},
		{"id":"unpinned","kind":"video-draft","x":750},
		{"id":"unavailable","kind":"video","video_id":"unavailable-video"},
		{"id":"unfinished","kind":"video-draft"}],"edges":[{"source":"draft","target":"attached"}]},
	"assets":{"attached":{"available":true,"job":{"id":"attached-video","status":"completed"}},
		"unavailable":{"available":false,"job":{"id":"unavailable-video","status":"completed"}}},
	"attempts":[{"node_id":"draft","created_at":"2026-12-11T01:00:00Z","job":{"id":"newer","status":"completed"}},
		{"node_id":"draft","created_at":"2026-12-11T00:00:00Z","job":{"id":"older-pinned","status":"completed"}},
		{"node_id":"unfinished","job":{"id":"pending","status":"processing"}},
		{"node_id":"unpinned","created_at":"2026-12-11T01:00:00Z","job":{"id":"latest","status":"completed"}},
		{"node_id":"unpinned","created_at":"2026-12-11T00:00:00Z","job":{"id":"earlier","status":"completed"}},
		{"node_id":"unpinned","created_at":"2026-12-11T02:00:00Z","job":{"id":"failed","status":"failed"}},
		{"node_id":"unpinned","unavailable":true,"created_at":"2026-12-11T03:00:00Z","job":{"id":"denied","status":"completed"}}]
}`

func TestCanvasExportDiscoversPollsAndDownloads(t *testing.T) {
	var reads, writes, polls, downloads atomic.Int32
	app := newCanvasExportTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		const prefix = "/api/v1/cli/v1/canvases/board"
		var data string
		switch r.Method + " " + r.URL.Path {
		case "GET " + prefix:
			reads.Add(1)
			data = autoExportBoard
		case "POST " + prefix + "/exports":
			writes.Add(1)
			var body struct {
				Assembly struct {
					Ratio     string `json:"aspect_ratio"`
					Subtitles struct{ Enabled bool }
					BGM       struct {
						ID      string `json:"audio_id"`
						FadeIn  *int   `json:"fade_in_ms"`
						FadeOut int    `json:"fade_out_ms"`
					}
					Clips []struct {
						VideoID  string  `json:"video_id"`
						Volume   float64 `json:"video_volume"`
						VoiceID  string  `json:"voiceover_audio_id"`
						VoiceVol float64 `json:"voiceover_volume"`
						Enabled  bool
					}
				}
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode export: %v", err)
			}
			a := body.Assembly
			if a.Ratio != "9:16" || !a.Subtitles.Enabled || a.BGM.ID != "bgm" || a.BGM.FadeIn == nil || *a.BGM.FadeIn != 0 || a.BGM.FadeOut != 2000 {
				t.Errorf("wrong inherited or default assembly: %+v", a)
			}
			var ids []string
			for _, clip := range a.Clips {
				ids = append(ids, clip.VideoID)
				if !clip.Enabled || clip.Volume != 0 || (clip.VideoID == "older-pinned" && (clip.VoiceID != "narration" || clip.VoiceVol != 1)) {
					t.Errorf("wrong mute/voiceover settings: %+v", clip)
				}
			}
			if want := []string{"older-pinned", "attached-video", "latest"}; !reflect.DeepEqual(ids, want) {
				t.Errorf("shot IDs: got %v want %v", ids, want)
			}
			data = `{"id":"export","status":"queued"}`
		case "GET " + prefix + "/exports/export":
			data = `{"id":"export","status":"running"}`
			if polls.Add(1) == 2 {
				data = `{"id":"export","status":"completed","duration_ms":9000}`
			}
		case "GET " + prefix + "/exports/export/content":
			downloads.Add(1)
			w.Header().Set("Content-Type", "video/mp4")
			fmt.Fprint(w, "fixture MP4")
			return
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `{"code":0,"data":%s}`, data)
	})
	out := filepath.Join(t.TempDir(), "final.mp4")
	code, text := runCanvasExportTest(t, app, "--bgm-asset-id", "bgm", "--wait", "--poll-interval", "1ms", "--out", out)
	b, err := os.ReadFile(out)
	if code != 0 || !strings.Contains(text, `"export_id": "export"`) || !strings.Contains(text, `"content_type": "video/mp4"`) ||
		!strings.Contains(text, `"duration_ms": 9000`) || err != nil || string(b) != "fixture MP4" {
		t.Fatalf("export: code=%d output=%s file=%q err=%v", code, text, b, err)
	}
	if reads.Load() != 1 || writes.Load() != 1 || polls.Load() != 2 || downloads.Load() != 1 {
		t.Fatalf("unexpected request counts: reads=%d writes=%d polls=%d downloads=%d", reads.Load(), writes.Load(), polls.Load(), downloads.Load())
	}
}

func TestCanvasExportSavedAndFileOverrides(t *testing.T) {
	const saved = `{"document":{"assembly":{"clips":[{"video_id":"second","enabled":true,"video_volume":0.6,"trim_start_ms":100},{"video_id":"first","enabled":false,"video_volume":0.4}],"bgm":{"audio_id":"saved","volume":0.3,"fade_in_ms":700,"fade_out_ms":900}}}}`
	for _, tc := range []struct {
		name    string
		args    []string
		file    bool
		vol     []float64
		in, out int
	}{
		{"saved default mix", nil, false, []float64{0, 0}, 700, 900},
		{"keep source", []string{"--keep-video-audio"}, false, []float64{1, 1}, 700, 900},
		{"manual start", []string{"--bgm-start-offset-ms", "1000", "--video-volume", "0.25"}, false, []float64{.25, .25}, 1200, 900},
		{"explicit zero fades", []string{"--bgm-start-offset-ms", "1000", "--fade-in-ms", "0", "--fade-out-ms", "0", "--mute-video"}, false, []float64{0, 0}, 0, 0},
		{"legacy file", nil, true, []float64{.6, .4}, 700, 900},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := newCanvasExportTestApp(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "GET" {
					if tc.file {
						t.Error("file export should not fetch the canvas")
					}
					fmt.Fprintf(w, `{"code":0,"data":%s}`, saved)
					return
				}
				var req struct {
					Assembly struct {
						Clips []struct {
							ID      string  `json:"video_id"`
							Volume  float64 `json:"video_volume"`
							Trim    int     `json:"trim_start_ms"`
							Enabled bool
						}
						BGM struct {
							In  *int `json:"fade_in_ms"`
							Out *int `json:"fade_out_ms"`
						}
					}
				}
				e := json.NewDecoder(r.Body).Decode(&req)
				a := req.Assembly
				if e != nil || len(a.Clips) != 2 || a.Clips[0].ID != "second" || a.Clips[1].ID != "first" || a.Clips[0].Trim != 100 || a.Clips[1].Enabled ||
					a.Clips[0].Volume != tc.vol[0] || a.Clips[1].Volume != tc.vol[1] || a.BGM.In == nil || a.BGM.Out == nil || *a.BGM.In != tc.in || *a.BGM.Out != tc.out {
					t.Errorf("saved export override = %+v, err=%v", a, e)
				}
				fmt.Fprint(w, `{"code":0,"data":{"id":"export","status":"queued"}}`)
			})
			args := tc.args
			if tc.file {
				var board struct{ Document json.RawMessage }
				if e := json.Unmarshal([]byte(saved), &board); e != nil {
					t.Fatal(e)
				}
				file := filepath.Join(t.TempDir(), "manual.json")
				if e := os.WriteFile(file, board.Document, 0600); e != nil {
					t.Fatal(e)
				}
				args = append(args, "--file", file)
			}
			if code, out := runCanvasExportTest(t, app, args...); code != 0 || !strings.Contains(out, `"queued"`) {
				t.Fatalf("submit export: %d %s", code, out)
			}
		})
	}
}

func TestCanvasExportFailedDoesNotDownload(t *testing.T) {
	app := newCanvasExportTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/board"):
			fmt.Fprintf(w, `{"code":0,"data":%s}`, autoExportBoard)
		case r.Method == "POST":
			fmt.Fprint(w, `{"code":0,"data":{"id":"export","status":"queued"}}`)
		case strings.HasSuffix(r.URL.Path, "/export"):
			fmt.Fprint(w, `{"code":0,"data":{"id":"export","status":"failed","error_message":"fixture render failed"}}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	})
	out := filepath.Join(t.TempDir(), "must-not-exist.mp4")
	code, text := runCanvasExportTest(t, app, "--out", out, "--poll-interval", "1ms")
	if _, err := os.Stat(out); code == 0 || !strings.Contains(text, "export export failed: fixture render failed") || !os.IsNotExist(err) {
		t.Fatalf("failed export: code=%d output=%s stat=%v", code, text, err)
	}
}

func newCanvasExportTestApp(t *testing.T, h http.HandlerFunc) *App {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	store := auth.NewStore(filepath.Join(t.TempDir(), "auth.json"))
	if err := store.Save(auth.DefaultProfile, auth.ProfileCredentials{BaseURL: srv.URL, ClientID: auth.DefaultClient, AccessToken: "s2cli_at_test", AccessExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	return &App{Auth: auth.NewAuthenticator(store)}
}

func runCanvasExportTest(t *testing.T, app *App, args ...string) (int, string) {
	t.Helper()
	var out bytes.Buffer
	app.Stdout, app.Stderr = &out, &out
	code := app.Execute(t.Context(), append([]string{"canvas", "export", "board", "--json"}, args...))
	return code, out.String()
}
