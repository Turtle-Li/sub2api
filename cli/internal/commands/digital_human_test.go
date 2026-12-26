package commands

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/cli/internal/auth"
)

func TestDigitalHumanPortraitFileInput(t *testing.T) {
	for _, id := range []string{"nova", "aria"} {
		lim := legacyVideoLimits(id)
		image := map[string]any{"type": "reference_image", "url": "asset://da_ct_1#front"}
		audio := map[string]any{"type": "reference_audio", "url": "asset://da_au_1#audio_file"}
		plate := map[string]any{"type": "reference_video", "url": "asset://da_dh_1#plate_video"}
		check := func(media []any, size string) error {
			return lim.addVideoMedia(map[string]any{"model": id, "size": size, "media": media}, "", "", nil)
		}
		if err := check([]any{image, audio}, ""); err != nil {
			t.Fatalf("%s should accept a portrait with default framing: %v", id, err)
		}
		if id == "aria" {
			if err := check([]any{plate, audio}, "1080p"); err != nil {
				t.Fatalf("aria should accept a stylized reference video: %v", err)
			}
			for _, media := range [][]any{{image}, {audio}, {image, plate, audio}} {
				if err := check(media, "1080p"); err == nil {
					t.Fatalf("aria accepted invalid media: %v", media)
				}
			}
		} else {
			for _, media := range [][]any{{image}, {audio}, {plate, audio}} {
				if err := check(media, "1080p"); err == nil {
					t.Fatalf("%s accepted invalid media: %v", id, media)
				}
			}
		}
		if id == "aria" && check([]any{image, audio}, "720p") == nil {
			t.Fatal("Aria must reject 720p")
		}
	}
}

func TestDigitalHumanCLIVideoQuoteAndGenerate(t *testing.T) {
	var gotQuote, gotSubmit map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/video/models":
			_, _ = w.Write([]byte(`{"code":0,"data":{"items":[
				{"id":"pulse","provider":"digital_human","min_seconds":5,"max_seconds":180,"supports_media":true,"max_reference_images":1,"max_reference_audios":1,"max_reference_videos":1,"max_references":2,"max_prompt_chars":2000},
				{"id":"aura","provider":"digital_human","min_seconds":5,"max_seconds":180,"supports_media":true,"max_reference_images":1,"max_reference_audios":1,"max_reference_videos":1,"max_references":2,"max_prompt_chars":2000},
				{"id":"nova","provider":"digital_human","min_seconds":5,"max_seconds":180,"supports_media":true,"max_reference_images":1,"max_reference_audios":1,"max_reference_videos":0,"max_references":2},
				{"id":"aria","provider":"digital_human","min_seconds":5,"max_seconds":180,"supports_media":true,"max_reference_images":1,"max_reference_audios":1,"max_reference_videos":1,"max_references":2},
				{"id":"echo","provider":"digital_human","min_seconds":5,"max_seconds":180,"supports_media":true,"max_reference_images":0,"max_reference_audios":1,"max_reference_videos":1,"max_references":2,"max_prompt_chars":2000}
			]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/video/jobs/quote":
			_ = json.NewDecoder(r.Body).Decode(&gotQuote)
			_, _ = w.Write([]byte(`{"code":0,"data":{"model":"aura","size":"448x832","crop_mode":"none","duration_seconds":12,"estimated_max_cost":6.96,"currency":"CNY","pricing_revision":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","billing":{"sufficient":true}}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/video/jobs":
			_ = json.NewDecoder(r.Body).Decode(&gotSubmit)
			_, _ = w.Write([]byte(`{"code":0,"data":{"id":"dhv_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","model":"aura","status":"running","seconds":12,"size":"448x832"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	store := auth.NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	if err := store.Save(auth.DefaultProfile, auth.ProfileCredentials{
		BaseURL:         srv.URL,
		ClientID:        auth.DefaultClient,
		AccessToken:     "ttapi_at_test",
		AccessExpiresAt: time.Now().Add(time.Hour),
		Scopes:          []string{"account:read", "media:video:create"},
	}); err != nil {
		t.Fatalf("save creds: %v", err)
	}
	run := func(args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		app := &App{
			Auth:   auth.NewAuthenticator(store),
			Stdout: &out,
			Stderr: &errOut,
		}
		code := app.Execute(t.Context(), args)
		return code, out.String(), errOut.String()
	}

	// 1. Quote without --prompt and --seconds using asset:// URIs + --size + --crop-mode
	c, out, errOut := run(
		"video", "quote",
		"--model", " DH-InfiniteTalk-Pro ",
		"--size", "448x832",
		"--crop-mode", "none",
		"--ref-image", "asset://da_ct_1#front",
		"--ref-audio", "asset://da_au_1#audio_file",
		"--json",
	)
	if c != 0 || errOut != "" {
		t.Fatalf("digital human quote failed: code=%d out=%s err=%s", c, out, errOut)
	}
	if gotQuote["model"] != "aura" || gotQuote["size"] != "448x832" || gotQuote["crop_mode"] != "none" {
		t.Fatalf("unexpected quote payload: %#v", gotQuote)
	}
	media, _ := gotQuote["media"].([]any)
	if len(media) != 2 {
		t.Fatalf("expected 2 typed media entries, got %#v", gotQuote["media"])
	}

	// 2. Generate auto-fetches quote_id and propagates server-resolved duration_seconds
	c, out, errOut = run(
		"video", "generate",
		"--model", "aura",
		"--size", "448x832",
		"--crop-mode", "none",
		"--ref-video", "asset://da_dh_1#plate_video",
		"--ref-audio", "asset://da_au_1#audio_file",
		"--json",
	)
	if c != 0 || errOut != "" {
		t.Fatalf("digital human generate failed: code=%d out=%s err=%s", c, out, errOut)
	}
	if gotSubmit["quote_id"] != "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef" {
		t.Fatalf("expected quote_id propagated, got %#v", gotSubmit["quote_id"])
	}
	if gotSubmit["seconds"] != float64(12) {
		t.Fatalf("expected duration_seconds=12 propagated from quote, got %#v", gotSubmit["seconds"])
	}

	// 3. Echo rejects single portrait image locally before hitting server
	c, _, errOut = run(
		"video", "quote",
		"--model", "echo",
		"--ref-image", "asset://da_ct_1#front",
		"--ref-audio", "asset://da_au_1#audio_file",
		"--json",
	)
	if c == 0 {
		t.Fatalf("expected echo portrait image to fail locally")
	}

	for _, tc := range []struct{ model, size string }{
		{"nova", "540p"}, {"nova", "720p"}, {"nova", "1080p"}, {"aria", "1080p"},
	} {
		args := []string{"video", "quote", "--model", tc.model, "--size", tc.size, "--ref-image", "asset://da_ct_1#front", "--ref-audio", "asset://da_au_1#audio_file", "--prompt", "自然微笑", "--seconds", "120", "--json"}
		gotQuote = nil
		if code, _, stderr := run(args...); code != 0 || stderr != "" || gotQuote["model"] != tc.model || gotQuote["size"] != tc.size || gotQuote["prompt"] != "自然微笑" || gotQuote["crop_mode"] != nil {
			t.Fatalf("portrait quote %v: code=%d stderr=%q payload=%v", tc, code, stderr, gotQuote)
		}
		for _, invalid := range [][]string{{"--crop-mode", "avatar_square"}, {"--ref-video", "asset://da_dh_1#plate_video"}, {"--size", "480x480"}} {
			gotQuote = nil
			if code, _, _ := run(append(args, invalid...)...); code == 0 || gotQuote != nil {
				t.Fatalf("expected local rejection for %v %v", tc, invalid)
			}
		}
	}

	// Aria also accepts a single stylized reference video (--ref-video) without --ref-image
	gotQuote = nil
	if code, _, stderr := run("video", "quote", "--model", "aria", "--size", "1080p", "--ref-video", "asset://da_dh_1#plate_video", "--ref-audio", "asset://da_au_1#audio_file", "--prompt", "自然讲解", "--seconds", "120", "--json"); code != 0 || stderr != "" || gotQuote["model"] != "aria" || gotQuote["size"] != "1080p" {
		t.Fatalf("aria stylized video quote failed: code=%d stderr=%q payload=%v", code, stderr, gotQuote)
	}

	// 4. Local WAV file is preserved in quote when --seconds is omitted so server can probe real duration
	wavPath := filepath.Join(t.TempDir(), "voice.wav")
	wavBytes := []byte{
		'R', 'I', 'F', 'F', 46, 0, 0, 0, 'W', 'A', 'V', 'E',
		'f', 'm', 't', ' ', 16, 0, 0, 0, 1, 0, 1, 0,
		0x40, 0x1f, 0, 0, 0x80, 0x3e, 0, 0, 2, 0, 16, 0,
		'd', 'a', 't', 'a', 10, 0, 0, 0,
		1, 2, 3, 4, 5, 6, 7, 8, 9, 10,
	}
	if err := os.WriteFile(wavPath, wavBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	gotQuote = nil
	c, out, errOut = run(
		"video", "quote",
		"--model", "pulse",
		"--ref-video", "asset://da_dh_1#plate_video",
		"--ref-audio", wavPath,
		"--json",
	)
	if c != 0 || errOut != "" {
		t.Fatalf("local wav digital human quote failed: code=%d out=%s err=%s", c, out, errOut)
	}
	quoteMedia, _ := gotQuote["media"].([]any)
	foundFullAudio := false
	for _, entry := range quoteMedia {
		m, _ := entry.(map[string]any)
		u, _ := m["url"].(string)
		if strings.HasPrefix(u, "data:audio/wav;base64,") && !strings.HasSuffix(u, minimalQuoteWAVBase64) {
			foundFullAudio = true
		}
	}
	if !foundFullAudio {
		t.Fatalf("expected full local wav audio preserved for server duration probe, got %#v", gotQuote["media"])
	}
}
