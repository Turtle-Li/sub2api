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
			data = `{"dry_run":true,"spare_pool_hit":false}`
		case "POST " + base + "/audio/bgm":
			writes++
			if r.Header.Get("Idempotency-Key") != "fixture-key" {
				t.Error("wrong paid key")
			}
			data = `{"id":"a","status":"processing"}`
		case "GET " + base + "/canvases/audio/assets/a":
			data = fmt.Sprintf(`{"id":"a","kind":"bgm","status":"completed","duration_ms":5000,"metadata":{"sibling_asset_id":"b","climax_ms":2000,"energy_curve":%s}}`, curve)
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
	}
	run("bgm_enabled", "bgm", "catalog")
	run("spare_pool_hit", "bgm", "generate", "--preset-tag", "tech-launch", "--dry-run")
	if writes != 0 {
		t.Fatal("dry run submitted a job")
	}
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
