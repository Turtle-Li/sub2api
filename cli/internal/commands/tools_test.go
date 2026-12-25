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

func TestToolsCommands(t *testing.T) {
	const png = "\x89PNG\r\n\x1a\nfixture"
	const base = "/api/v1/cli/v1/media-tools/"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer s2cli_at_test" {
			t.Error("missing OAuth")
		}
		if r.Method == "GET" && r.URL.Path == base+"quota" {
			_, _ = fmt.Fprint(w, `{"code":0,"data":{"image":{"remaining":20}}}`)
			return
		}
		if r.Method != "POST" || r.ParseMultipartForm(1024) != nil {
			t.Error("expected multipart POST")
			w.WriteHeader(400)
			return
		}
		switch r.URL.Path {
		case base + "transcribe":
			if len(r.MultipartForm.File["file"]) != 1 || r.FormValue("engine") != "sensevoice" || r.FormValue("language") != "zh" || r.FormValue("word_timestamps") != "true" {
				t.Error("transcription fields")
			}
			_, _ = fmt.Fprint(w, `{"code":0,"data":{"text":"你好","srt":"1\n字幕","quota":{"remaining":9}}}`)
			return
		case base + "inpaint":
			if len(r.MultipartForm.File["mask"]) != 1 {
				t.Error("missing mask")
			}
		case base + "face-restore":
			if r.FormValue("weight") != "0.75" {
				t.Error("weight")
			}
		case base + "remove-bg":
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		if len(r.MultipartForm.File["image"]) != 1 {
			t.Error("missing image")
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("X-Media-Tools-Quota-Remaining", "19")
		w.Header().Set("X-Media-Tools-Quota-Limit", "20")
		w.Header().Set("X-Media-Tools-Model", "fixture")
		if r.URL.Path == base+"face-restore" {
			w.Header().Set("X-Media-Tools-Faces", "2")
		}
		_, _ = fmt.Fprint(w, png)
	}))
	defer srv.Close()
	dir := t.TempDir()
	src := filepath.Join(dir, "source.png")
	if err := os.WriteFile(src, []byte(png), 0600); err != nil {
		t.Fatal(err)
	}
	app, stdout, stderr := newTestAppWithServer(t, srv.URL)
	run := func(args ...string) string {
		t.Helper()
		stdout.Reset()
		stderr.Reset()
		if app.Execute(context.Background(), append([]string{"tools"}, args...)) != 0 {
			t.Fatal(stderr.String())
		}
		return stdout.String()
	}
	check := func(path, want string) {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil || string(b) != want {
			t.Fatalf("%s: %v %q", path, err, b)
		}
	}
	if out := run("quota", "--json"); !json.Valid([]byte(out)) || !strings.Contains(out, `"remaining": 20`) {
		t.Fatal(out)
	}
	for _, name := range []string{"remove-bg", "inpaint", "face-restore"} {
		dest := filepath.Join(dir, name+".png")
		args := []string{name, "--image", src, "--out", dest, "--json"}
		if name == "inpaint" {
			args = append(args, "--mask", src)
		}
		out := run(args...)
		if !json.Valid([]byte(out)) || !strings.Contains(out, `"remaining": 19`) || !strings.Contains(out, `"model": "fixture"`) {
			t.Fatal(out)
		}
		check(dest, png)
		args[4] = filepath.Join(dir, name+"-plain.png")
		plain := run(append(args[:5], args[6:]...)...)
		if strings.Contains(plain, ", faces ") != (name == "face-restore") {
			t.Fatal(plain)
		}
	}
	txt, srt := filepath.Join(dir, "speech.txt"), filepath.Join(dir, "speech.srt")
	out := run("transcribe", "--file", src, "--engine", "sensevoice", "--lang", "zh", "--words=true", "--srt", srt, "--out", txt, "--json")
	if !strings.Contains(out, `"remaining": 9`) {
		t.Fatal(out)
	}
	check(txt, "你好")
	check(srt, "1\n字幕")
}

func TestToolsValidationAndNoBadOutput(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = fmt.Fprint(w, `{"error":"not an image"}`)
	}))
	defer srv.Close()
	app, out, _ := newTestAppWithServer(t, srv.URL)
	dir := t.TempDir()
	input, output := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	for _, path := range []string{input, output} {
		if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if app.Execute(context.Background(), []string{"tools", "--help"}) != 0 || !strings.Contains(out.String(), "--words=true") {
		t.Fatal(out.String())
	}
	for _, args := range [][]string{{"quota", "extra"}, {"remove-bg", "--image", input}, {"inpaint", "--image", input, "--out", output}, {"face-restore", "--weight", "NaN", "--image", input, "--out", output}, {"transcribe", "--file", input, "--engine", "other"}, {"transcribe", "--file", input, "--srt", output, "--out", output}, {"remove-bg", "--image", input, "--out", output}} {
		if app.Execute(context.Background(), append([]string{"tools"}, args...)) == 0 {
			t.Errorf("should fail: %v", args)
		}
	}
	if b, err := os.ReadFile(output); err != nil || string(b) != "original" || calls.Load() != 1 {
		t.Fatalf("error response overwrote file or invalid flags reached network: %v %s %d", err, b, calls.Load())
	}
}
