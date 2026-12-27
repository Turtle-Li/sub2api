package commands

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCharacterCardCommands(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/api/v1/cli/v1")
		if path == "/capabilities" || path == "/video/models" {
			fmt.Fprint(w, `{"code":0,"data":{}}`)
			return
		}
		if path == "/assets/da_cc_a/items" {
			if r.FormValue("slot") != "portrait" {
				t.Error("缺少人像槽位")
			}
			fmt.Fprint(w, `{"code":0,"data":{}}`)
			return
		}
		var b map[string]any
		if r.Method == "POST" || r.Method == "PATCH" {
			if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
				t.Error(err)
			}
		}
		switch path {
		case "/assets/characters/assemble":
			if b["name"] != "甲" || b["spec"].(map[string]any)["handle"] != "a" {
				t.Error(b)
			}
		case "/assets/da_cc_a/character-bundle", "/assets/characters":
		case "/assets/by-ref/character-bundle":
			if r.URL.Query().Get("ref") != "@A/B" {
				t.Error(r.URL)
			}
		case "/assets/da_cc_a":
			if r.Method != "PATCH" || b["spec"].(map[string]any)["appearance_prompt"] != "白发" || b["spec"].(map[string]any)["handle"] != "a" {
				t.Error(b)
			}
		case "/assets/characters/resolve", "/image/jobs/quote", "/audio/tts/quote", "/video/jobs/quote", "/director/quote":
			chars, ok := b["characters"].([]any)
			if !ok || len(chars) < 1 || chars[0] != "@a" {
				t.Error(b)
			}
			if path == "/image/jobs/quote" && (len(chars) != 2 || b["character_mode"] != "refs" || b["no_character_prompt"] != true) {
				t.Error(b)
			}
			if path == "/video/jobs/quote" && len(b["media"].([]any)) != 1 {
				t.Error(b)
			}
		default:
			t.Errorf("意外请求 %s", path)
		}
		fmt.Fprint(w, `{"code":0,"data":{"asset":{"id":"da_cc_a","spec":{"handle":"a"}}}}`)
	}))
	defer srv.Close()
	app, out, errOut := newTestAppWithServer(t, srv.URL)
	file := filepath.Join(t.TempDir(), "portrait.png")
	if err := os.WriteFile(file, []byte("image"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"char", "list"}, {"characters", "create", "--name", "甲", "--handle", "a", "--portrait", file},
		{"char", "get", "@A/B"}, {"characters", "update", "da_cc_a", "--appearance", "白发"},
		{"char", "resolve", "@a", "--target", "video", "--slots", "portrait,front"},
		{"image", "quote", "--model", "gpt-image-2", "--prompt", "远景", "--character", "@a", "--character", "@b", "--character-mode", "refs", "--no-character-prompt"},
		{"tts", "quote", "--model", "qwen-audio-3.1-tts-plus", "--character", "@a", "--text", "你好"},
		{"video", "quote", "--model", "nova", "--seconds", "5", "--character", "@a", "--ref-audio", "asset://da_audio_1#audio_file"},
		{"director", "quote", "--character", "@a", "--prompt", "在海边"},
	} {
		out.Reset()
		errOut.Reset()
		if app.Execute(t.Context(), append(args, "--json")) != 0 {
			t.Fatalf("%v: %s %s", args, errOut.String(), out.String())
		}
	}
}
