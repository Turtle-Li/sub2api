package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestBreakdownCommands(t *testing.T) {
	const path = "/api/v1/cli/v1/video-breakdown"
	var calls, writes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer s2cli_at_test" {
			t.Error("missing OAuth")
		}
		var body map[string]any
		if r.Method == "POST" && r.URL.Path != path+"/jobs" {
			if json.NewDecoder(r.Body).Decode(&body) != nil {
				t.Error("bad request")
			}
		}
		switch r.Method + " " + r.URL.Path {
		case "GET " + path + "/capabilities":
			fmt.Fprint(w, `{"code":0,"data":{"models":[]}}`)
		case "POST " + path + "/quote":
			if body["duration_seconds"] != 15.5 || body["model"] != "auto" {
				t.Error(body)
			}
			fmt.Fprint(w, `{"code":0,"data":{"charged":false}}`)
		case "POST " + path + "/jobs":
			if r.ParseMultipartForm(1024) != nil || len(r.MultipartForm.File["file"]) != 1 || r.FormValue("model") != "edge" || r.FormValue("idempotency_key") == "" || r.FormValue("idempotency_key") != r.Header.Get("Idempotency-Key") {
				t.Error("invalid upload")
			}
			fmt.Fprint(w, `{"code":0,"data":{"job_id":"j1","status":"queued"}}`)
		case "GET " + path + "/jobs/j1":
			fmt.Fprint(w, `{"code":0,"data":{"job_id":"j1","status":"completed","breakdown":{"schema_version":"video_breakdown.v1"},"video_md":"video","timeline_md":"timeline","contact_sheet_b64":"anBn","shot_markdowns":{"shot_01.md":"shot"}}}`)
		case "POST " + path + "/jobs/j1/clone-plan":
			if body["target_character"] != "@文本人物" || body["target_character_card_id"] != "@青" {
				t.Error(body)
			}
			if body["style"] != "organic" || body["target_product"] != "茶" || body["preferred_video_model"] != "video" {
				t.Error(body)
			}
			fmt.Fprint(w, `{"code":0,"data":{"job_id":"j1","shots":[{}]}}`)
		case "POST " + path + "/jobs/j1/to-canvas":
			if writes.Add(1) == 1 && (body["board_id"] != "b1" || body["clone_plan"] == nil) {
				t.Error(body)
			}
			fmt.Fprint(w, `{"code":0,"data":{"board_id":"b1"}}`)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	app, stdout, stderr := newTestAppWithServer(t, server.URL)
	run := func(args ...string) string {
		t.Helper()
		stdout.Reset()
		stderr.Reset()
		if app.Execute(context.Background(), append([]string{"breakdown", "--json"}, args...)) != 0 {
			t.Fatal(stderr.String())
		}
		return stdout.String()
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "source.mp4")
	if err := os.WriteFile(file, []byte("0000ftypisom"), 0600); err != nil {
		t.Fatal(err)
	}
	run("analyze", "--file", file, "--dry-run")
	if calls.Load() != 0 {
		t.Fatal("dry-run called server")
	}
	run("models")
	run("quote", "--duration", "15.5")
	run("analyze", "--file", file, "--model", "edge", "--wait", "--out", dir)
	for path, expected := range map[string]string{"VIDEO.md": "video", "timeline.md": "timeline", "shots/shot_01.md": "shot", "breakdown.json": "video_breakdown.v1", "contact_sheet.jpg": "jpg"} {
		b, e := os.ReadFile(filepath.Join(dir, path))
		if e != nil || !strings.Contains(string(b), expected) {
			t.Fatal(path, e)
		}
	}
	run("status", "j1", "--out", t.TempDir())
	clone := []string{"clone", "j1", "--style", "organic", "--product", "茶", "--model", "video", "--character", "@文本人物", "--character-card", "@青"}
	run(clone...)
	if writes.Load() != 0 {
		t.Fatal("preview wrote a board")
	}
	run(append(clone, "--apply", "--board-id", "b1")...)
	run("to-canvas", "j1", "--title", "分镜")
	if writes.Load() != 2 {
		t.Fatal("board not written")
	}
}

func TestBreakdownRejectsUnsafeNames(t *testing.T) {
	app, _, _ := newTestAppWithServer(t, "https://unused.invalid")
	for _, args := range [][]string{{"status", "../other"}, {"quote", "--duration", "NaN"}, {"clone", "j1", "--style", "organic", "--board-id", "b"}} {
		if _, e := app.cmdBreakdown(t.Context(), "", args); e == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	bad := breakdownResponse{VideoMD: "v", TimelineMD: "t", Sheet: "anBn", Breakdown: json.RawMessage(`{}`), Shots: map[string]string{"../bad.md": "!"}}
	if bad.export(t.TempDir()) == nil {
		t.Error("unsafe path")
	}
}
