package commands

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/cli/internal/auth"
)

const videoModelsPath = "/api/v1/cli/v1/video/models"

func TestVideoRegistryCLI(t *testing.T) {
	var gets, quotes, creates atomic.Int32
	app := newCanvasExportTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && r.URL.Path == videoModelsPath:
			gets.Add(1)
			if r.Header.Get("Authorization") == "" || r.URL.RawQuery != "" {
				t.Error("expected authenticated catalogue GET without payload")
			}
			w.Header().Set("X-Secret", "header-secret")
			fmt.Fprint(w, `{"code":0,"data":{"items":[
				{"id":"seedance-2.6","provider":"cc","min_seconds":5,"max_seconds":25,"supports_frames":true,"supports_media":true,"supports_combined_frames_and_references":true,"frame_ref_exclusive":true,"max_reference_images":20,"max_reference_audios":1,"max_reference_videos":0,"max_prompt_chars":3,"api_key":"model-secret","quote_id":"private-quote"},
				{"id":"new-family","supports_media":true,"supports_frames":true,"frame_ref_exclusive":false,"supports_combined_frames_and_references":true,"max_reference_images":1},
				{"id":"seedance-2.5","provider":"cc","min_seconds":3,"max_seconds":40,"supports_media":false,"supports_frames":false,"max_reference_images":0}
			]}}`)
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/video/jobs/quote"):
			quotes.Add(1)
			var body struct {
				Media []any `json:"media"`
			}
			if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Media) == 0 {
				t.Error("missing typed media")
			}
			fmt.Fprint(w, `{"code":0,"data":{"quote_id":"ok"}}`)
		case r.Method == "POST" && r.URL.Path == "/api/v1/cli/v1/video/jobs":
			creates.Add(1)
			var body struct {
				Model   string              `json:"model"`
				QuoteID string              `json:"quote_id"`
				Media   []map[string]string `json:"media"`
			}
			if json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != "seedance-2.6" || body.QuoteID != "ok" || len(body.Media) != 1 || body.Media[0]["type"] != "reference_image" {
				t.Error("incorrect registry model submission")
			}
			fmt.Fprint(w, `{"id":"dynamic-job","status":"queued"}`)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	})
	const url = "https://cdn.example.org/file"
	const image = `{"type":"reference_image","url":"` + url + `"}`
	quote := func(ok bool, seconds int, prompt, media string) {
		t.Helper()
		file := videoTestFile(t, "video.json", fmt.Sprintf(`{"model":"seedance-2.6","prompt":%q,"seconds":%d,"media":[%s]}`, prompt, seconds, media))
		runVideoCLI(t, app, ok, "video", "quote", "--file", file)
	}
	quote(true, 5, "你好啊", strings.Repeat(image+",", 19)+image)
	quote(false, 5, "x", strings.Repeat(image+",", 20)+image)
	quote(false, 5, "x", image+`,{"type":"first_frame","url":"`+url+`"}`)
	quote(false, 5, "x", `{"type":"reference_video","url":"`+url+`"}`)
	quote(false, 4, "x", image)
	quote(false, 26, "x", image)
	quote(false, 5, "一二三四", image)
	runVideoCLI(t, app, false, "video", "quote", "--model", "seedance-2.6", "--prompt", "x", "--seconds", "5", "--ref-audio", url, "--ref-audio", url)
	runVideoCLI(t, app, false, "video", "quote", "--model", "seedance-2.5", "--prompt", "x", "--seconds", "5", "--first-frame", url)
	runVideoCLI(t, app, true, "video", "quote", "--model", "new-family", "--prompt", "x", "--seconds", "5", "--first-frame", url, "--ref-image", url)
	runVideoCLI(t, app, true, "video", "generate", "--model", "seedance-2.6", "--prompt", "x", "--seconds", "5", "--ref-image", url)
	if gets.Load() != 1 || quotes.Load() != 3 || creates.Load() != 1 {
		t.Fatalf("requests: %d GET, %d quotes, %d creates", gets.Load(), quotes.Load(), creates.Load())
	}
	dir := filepath.Join(filepath.Dir(app.Auth.Store.Path()), "video-models")
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 {
		t.Fatalf("cache files: %v, %v", files, err)
	}
	path := filepath.Join(dir, files[0].Name())
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"s2cli_at_test", "model-secret", "header-secret", "private-quote", "Authorization", url} {
		if strings.Contains(string(data), secret) {
			t.Fatal("sensitive data in capability cache")
		}
	}
	if runtime.GOOS != "windows" {
		for name, mode := range map[string]os.FileMode{dir: 0700, path: 0600} {
			if info, err := os.Stat(name); err != nil || info.Mode().Perm() != mode {
				t.Errorf("wrong cache mode: %s", name)
			}
		}
	}
	old := time.Now().Add(-11 * time.Minute)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	quote(true, 25, "x", image)
	creds, err := app.Auth.Store.Load(auth.DefaultProfile)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Auth.Store.Save("other", creds); err != nil {
		t.Fatal(err)
	}
	runVideoCLI(t, app, true, "--profile", "other", "video", "quote", "--model", "seedance-2.6", "--prompt", "x", "--seconds", "5", "--ref-image", url)
	if gets.Load() != 3 {
		t.Fatalf("expiry or profile isolation failed: %d GETs", gets.Load())
	}
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != videoModelsPath {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		gets.Add(1)
		fmt.Fprint(w, `{"items":[{"id":"seedance-2.6","provider":"cc","supports_media":false}]}`)
	}))
	defer second.Close()
	creds.BaseURL = second.URL
	if err := app.Auth.Store.Save(auth.DefaultProfile, creds); err != nil {
		t.Fatal(err)
	}
	quote(false, 5, "x", image)
	if gets.Load() != 4 {
		t.Fatal("catalogue was reused across base URLs")
	}
}

func TestVideoRegistryUnavailableUsesLegacyModels(t *testing.T) {
	var gets atomic.Int32
	app := newCanvasExportTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && r.URL.Path == videoModelsPath {
			gets.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if r.Method != "POST" || !strings.HasSuffix(r.URL.Path, "/video/jobs/quote") {
			t.Errorf("unexpected request %s", r.URL.Path)
		}
		fmt.Fprint(w, `{"quote_id":"ok"}`)
	})
	for id, lim := range ccCLIModelLimits {
		runVideoCLI(t, app, true, "video", "quote", "--model", id, "--prompt", "x", "--seconds", fmt.Sprint(lim.minSeconds))
		runVideoCLI(t, app, false, "video", "quote", "--model", id, "--prompt", "x", "--seconds", fmt.Sprint(lim.maxSeconds+1))
	}
	if gets.Load() == 0 {
		t.Fatal("no catalogue lookup")
	}
}
