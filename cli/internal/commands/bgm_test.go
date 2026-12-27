package commands

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/cli/internal/auth"
)

func TestBGMCommandsAndAutoAlignedExport(t *testing.T) {
	const base = "/api/v1/cli/v1"
	var writes int
	curve, _ := json.Marshal(make([]float64, 96))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var data string
		switch r.Method + " " + r.URL.Path {
		case "GET " + base + "/canvases/audio/catalog":
			data = `{"bgm_enabled":true}`
		case "POST " + base + "/audio/bgm/quote":
			if r.Header.Get("Idempotency-Key") != "" {
				t.Error("quote must not send a paid key")
			}
			var req map[string]any
			if json.NewDecoder(r.Body).Decode(&req) != nil || (req["instrumental"] == false && (req["lyrics"] != "Verse" || req["vocal_gender"] != "m")) {
				t.Errorf("wrong quote: %+v", req)
			}
			data = `{"dry_run":true,"spare_pool_hit":false}`
		case "POST " + base + "/audio/bgm":
			writes++
			if r.Header.Get("Idempotency-Key") == "song-key" {
				var req map[string]any
				if json.NewDecoder(r.Body).Decode(&req) != nil || req["instrumental"] != false || req["lyrics"] != "Verse" || req["vocal_gender"] != "f" {
					t.Errorf("wrong song: %+v", req)
				}
				data = `{"id":"a","status":"completed","metadata":{"bgm_mode":"custom_dual","take_label":"A","sibling_asset_id":"b"}}`
				break
			}
			if r.Header.Get("Idempotency-Key") != "fixture-key" {
				t.Error("wrong paid key")
			}
			data = `{"id":"a","status":"processing"}`
		case "GET " + base + "/canvases/audio/assets/a":
			data = fmt.Sprintf(`{"id":"a","kind":"bgm","status":"completed","duration_ms":5000,"metadata":{"bgm_mode":"custom_dual","take_label":"A","sibling_asset_id":"b","climax_ms":2000,"energy_curve":%s}}`, curve)
		case "GET " + base + "/canvases/audio/assets/a/content":
			w.Header().Set("Content-Type", "audio/mpeg")
			fmt.Fprint(w, "fixture audio")
			return
		case "POST " + base + "/canvases/board/exports":
			var p struct {
				Assembly struct {
					Align bool `json:"align_climax"`
					Index int  `json:"climax_shot_index"`
					BGM   struct {
						ID string `json:"audio_id"`
					} `json:"bgm"`
				} `json:"assembly"`
			}
			if json.NewDecoder(r.Body).Decode(&p) != nil || !p.Assembly.Align || p.Assembly.Index != 1 || p.Assembly.BGM.ID != "a" {
				t.Errorf("wrong export: %+v", p)
			}
			data = `{"id":"export","status":"queued"}`
		case "GET " + base + "/canvases/board/exports/export":
			data = `{"id":"export","status":"completed"}`
		default:
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `{"code":0,"data":%s}`, data)
	}))
	defer srv.Close()
	dir := t.TempDir()
	store := auth.NewStore(filepath.Join(dir, "auth.json"))
	if err := store.Save(auth.DefaultProfile, auth.ProfileCredentials{BaseURL: srv.URL, ClientID: auth.DefaultClient, AccessToken: "s2cli_at_test", RefreshToken: "s2cli_rt_test", AccessExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	run := func(want string, args ...string) {
		t.Helper()
		var out, stderr bytes.Buffer
		app := &App{Auth: auth.NewAuthenticator(store), Stdout: &out, Stderr: &stderr}
		if code := app.Execute(t.Context(), append(args, "--json")); code != 0 || !strings.Contains(out.String(), want) {
			t.Fatalf("%v: code=%d, out=%s err=%s", args, code, out.String(), stderr.String())
		}
		if want == "sibling_asset_id" {
			var result struct {
				Data map[string]any `json:"data"`
			}
			if json.Unmarshal(out.Bytes(), &result) != nil || result.Data["sibling_asset_id"] != "b" || result.Data["asset_id"] != "a" {
				t.Fatalf("missing top-level take IDs: %s", out.String())
			}
		}
	}
	run("bgm_enabled", "bgm", "catalog")
	run("spare_pool_hit", "bgm", "generate", "--preset-tag", "tech-launch", "--dry-run")
	run("spare_pool_hit", "bgm", "quote", "--instrumental=false", "--lyrics", "Verse", "--vocal-gender", "m")
	if writes != 0 {
		t.Fatal("dry run submitted a job")
	}
	run("sibling_asset_id", "bgm", "generate", "--instrumental=false", "--lyrics", "Verse", "--vocal-gender", "f", "--idempotency-key", "song-key")
	audio := filepath.Join(dir, "bgm.mp3")
	run("sibling_asset_id", "bgm", "generate", "--prompt", "Build slowly", "--out", audio, "--poll-interval", "1ms", "--idempotency-key", "fixture-key")
	body, e := os.ReadFile(audio)
	if e != nil || string(body) != "fixture audio" {
		t.Fatalf("download %q: %v", body, e)
	}
	spec := filepath.Join(dir, "spec.json")
	if e = os.WriteFile(spec, []byte(`{"clips":[{"enabled":true},{"enabled":true}]}`), 0600); e != nil {
		t.Fatal(e)
	}
	run("queued", "canvas", "export", "board", "--file", spec, "--bgm-asset-id", "a", "--climax-shot", "1", "--align-climax")
	run("completed", "canvas", "export-get", "board", "export")
}

func TestBGMSongFlagValidation(t *testing.T) {
	for _, sub := range []string{"quote", "generate"} {
		for _, tc := range []struct {
			args []string
			want string
		}{
			{[]string{"--prompt", "pop", "--vocal-gender", "other"}, "invalid --vocal-gender"},
			{[]string{"--lyrics", "Verse"}, "--prompt"},
			{[]string{"--instrumental=false", "--lyrics", "  "}, "--prompt"},
		} {
			_, err := (&App{}).cmdBGMSubmit(t.Context(), nil, sub, tc.args)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%s %v: got %v, want %s", sub, tc.args, err, tc.want)
			}
		}
	}
}

func TestBGMSubmitOmitsHardcodedModelByDefaultForLiveServerResolution(t *testing.T) {
	var seenBodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		seenBodies = append(seenBodies, body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"data":{"model":"suno-v6.1","provider":"kie_suno","mode":"preset_pool","estimated_cost":0.73,"currency":"CNY","can_fund":true,"dry_run":true}}`))
	}))
	defer srv.Close()

	store := auth.NewStore(filepath.Join(t.TempDir(), "creds.json"))
	if err := store.Save(auth.DefaultProfile, auth.ProfileCredentials{
		BaseURL:         srv.URL,
		ClientID:        auth.DefaultClient,
		Resource:        auth.CLIResourceURN,
		AccessToken:     "ttapi_at_test",
		RefreshToken:    "ttapi_rt_test",
		AccessExpiresAt: time.Now().Add(10 * time.Minute),
		Scopes:          []string{"audio:bgm"},
	}); err != nil {
		t.Fatalf("save credentials: %v", err)
	}

	runCLI := func(args ...string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		app := App{Auth: auth.NewAuthenticator(store), Stdout: &stdout, Stderr: &stderr}
		if code := app.Execute(t.Context(), append(args, "--json")); code != 0 {
			t.Fatalf("CLI %v failed (code=%d): stderr=%s stdout=%s", args, code, stderr.String(), stdout.String())
		}
	}

	// Without --model, CLI omits hardcoded suno-v6 so server resolves live latest model dynamically.
	runCLI("bgm", "quote", "--preset-tag", "tech-launch")
	if len(seenBodies) != 1 {
		t.Fatalf("expected 1 request, got %d", len(seenBodies))
	}
	if _, hasModel := seenBodies[0]["model"]; hasModel {
		t.Fatalf("expected default bgm quote to omit hardcoded model, got %+v", seenBodies[0]["model"])
	}

	// Explicit --model is forwarded verbatim.
	runCLI("bgm", "quote", "--preset-tag", "tech-launch", "--model", "suno-v6.1")
	if len(seenBodies) != 2 || seenBodies[1]["model"] != "suno-v6.1" {
		t.Fatalf("expected explicit model suno-v6.1, got %+v", seenBodies)
	}
}
