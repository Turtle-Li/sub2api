package commands

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDirectorBreakdown(t *testing.T) {
	app := newCanvasExportTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body["mode"] != "script_breakdown" || body["prompt"] != "雨夜" || body["preset"] != "comic_drama" || body["shot_count"] != float64(5) || body["model"] != "test-model" {
			t.Errorf("unexpected request %v", body)
		}
		switch r.URL.Path {
		case "/api/v1/cli/v1/director/quote":
			if r.Header.Get("Idempotency-Key") != "" {
				t.Error("quote had an idempotency key")
			}
			_, _ = fmt.Fprint(w, `{"code":0,"data":{"dry_run":true}}`)
		case "/api/v1/cli/v1/director/run":
			if r.Header.Get("Idempotency-Key") != "drama-test-key" {
				t.Error("missing key")
			}
			_, _ = fmt.Fprint(w, `{"code":0,"data":{"breakdown":{"title":"雨夜","complete":true},"usage":{}}}`)
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
		}
	})
	var buf bytes.Buffer
	app.Stdout, app.Stderr = &buf, &buf
	dir := t.TempDir()
	script, out := filepath.Join(dir, "script.txt"), filepath.Join(dir, "result.json")
	if err := os.WriteFile(script, []byte("雨夜"), 0600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) int {
		buf.Reset()
		return app.Execute(t.Context(), append([]string{"director", "breakdown", "--json"}, args...))
	}
	if run("--prompt", "雨夜", "--shots", "5", "--model", "test-model", "--dry-run") != 0 || !strings.Contains(buf.String(), "dry_run") {
		t.Fatal(buf.String())
	}
	if run("--file", script, "--shots", "5", "--model", "test-model", "--idempotency-key", "drama-test-key", "--out", out) != 0 {
		t.Fatal(buf.String())
	}
	data, err := os.ReadFile(out)
	if err != nil || !strings.Contains(string(data), "雨夜") || strings.Contains(string(data), "usage") {
		t.Fatalf("out %s %v", data, err)
	}
	if err := os.WriteFile(script, bytes.Repeat([]byte(" "), 65537), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--file", script}, {"--prompt", strings.Repeat("雨", 12001)}, {"--prompt", "雨", "--shots", "0"}, {"--prompt", "雨", "--shots", "9"}, {"--prompt", "雨", "--apply"}, {"--file", script, "--prompt", "雨"}} {
		if run(args...) == 0 {
			t.Fatalf("accepted invalid flags %v", args[0])
		}
	}
}
