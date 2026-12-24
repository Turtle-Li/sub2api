package commands

import (
	"bytes"
	"context"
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

func TestTTSAndVoiceCommands(t *testing.T) {
	var (
		gotVoiceFileName string
		gotVoiceModel    string
		gotTTSIdemp      string
		ttsCallCount     int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/audio/tts/quote":
			_, _ = w.Write([]byte(`{"code":0,"data":{"model":"qwen3-tts-flash","estimated_chars":16,"char_counting_rule":"qwen_han2_no_ssml","estimated_max_cost":0.0032,"currency":"CNY","pricing_revision":"p1","funding_source":"permanent_balance_only","bonus_balance_allowed":false,"dry_run":true}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/audio/tts":
			gotTTSIdemp = r.Header.Get("Idempotency-Key")
			ttsCallCount++
			if ttsCallCount == 1 {
				w.Header().Set("Content-Type", "audio/mpeg")
				w.Header().Set("X-Sub2-Operation-Id", "op_tts_1")
				w.Header().Set("X-Sub2-Billed-Chars", "16")
				w.Header().Set("X-Sub2-Char-Source", "upstream")
				_, _ = w.Write([]byte("ID3-MP3-AUDIO"))
				return
			}
			// Idempotent replay returns JSON metadata rather than binary audio.
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Idempotency-Replayed", "true")
			_, _ = w.Write([]byte(`{"code":0,"data":{"operation_id":"op_tts_1","status":"completed","audio_replayable":false,"billed_chars":16}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/voices/enroll/quote":
			_, _ = w.Write([]byte(`{"code":0,"data":{"target_model":"qwen-audio-3.1-tts-plus","enrollment_price":0.5,"currency":"USD","used_voices":1,"max_voices":5,"funding_source":"permanent_balance_only","bonus_balance_allowed":false,"dry_run":true}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/voices":
			if err := r.ParseMultipartForm(16 << 20); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			gotVoiceModel = r.FormValue("target_model")
			_, hdr, err := r.FormFile("file")
			if err != nil {
				http.Error(w, "missing file", http.StatusBadRequest)
				return
			}
			gotVoiceFileName = hdr.Filename
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"code":0,"data":{"voice_id":"cv_new_1","public_id":"cv_new_1","name":"MyNarrator","target_model":"qwen-audio-3.1-tts-plus","status":"ready","operation_id":"op_v_1","enrollment_cost":0.5,"enrollment_currency":"USD"}}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/cli/v1/voices/cv_new_1":
			_, _ = w.Write([]byte(`{"code":0,"data":{"voice_id":"cv_new_1","name":"Renamed"}}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/cli/v1/voices/cv_new_1":
			_, _ = w.Write([]byte(`{"code":0,"data":{"deleted":true,"upstream_erased":false,"status":"disabled_locally"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	store := auth.NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	_ = store.Save(auth.DefaultProfile, auth.ProfileCredentials{
		BaseURL:         srv.URL,
		ClientID:        auth.DefaultClient,
		AccessToken:     "s2cli_at_ok",
		RefreshToken:    "s2cli_rt_ok",
		AccessExpiresAt: time.Now().Add(10 * time.Minute),
	})

	run := func(args ...string) (int, string) {
		var out, errBuf bytes.Buffer
		app := &App{Auth: auth.NewAuthenticator(store), Stdout: &out, Stderr: &errBuf}
		return app.Execute(context.Background(), args), out.String()
	}

	if code, out := run("tts", "quote", "--model", "qwen3-tts-flash", "--voice", "Cherry", "--text", "你好世界", "--json"); code != 0 || !strings.Contains(out, `"qwen_han2_no_ssml"`) {
		t.Fatalf("tts quote failed: code=%d out=%s", code, out)
	}

	outMP3 := filepath.Join(t.TempDir(), "narration.mp3")
	if code, out := run("tts", "generate", "--model", "qwen3-tts-flash", "--voice", "cv_new_1", "--text", "你好世界", "--out", outMP3, "--idempotency-key", "tts-key-123456", "--json"); code != 0 || !strings.Contains(out, `"op_tts_1"`) || gotTTSIdemp != "tts-key-123456" {
		t.Fatalf("tts generate failed: code=%d out=%s idemp=%q", code, out, gotTTSIdemp)
	}
	audioBytes, err := os.ReadFile(outMP3)
	if err != nil || string(audioBytes) != "ID3-MP3-AUDIO" {
		t.Fatalf("expected binary audio saved, got %q err=%v", string(audioBytes), err)
	}

	// Replayed TTS must return receipt JSON without overwriting outMP3 with JSON.
	if code, out := run("tts", "generate", "--model", "qwen3-tts-flash", "--voice", "cv_new_1", "--text", "你好世界", "--out", outMP3, "--idempotency-key", "tts-key-123456", "--json"); code != 0 || !strings.Contains(out, `"replayed": true`) {
		t.Fatalf("tts replay failed: code=%d out=%s", code, out)
	}
	stillAudio, _ := os.ReadFile(outMP3)
	if string(stillAudio) != "ID3-MP3-AUDIO" {
		t.Fatalf("replay overwrote original audio file: %q", string(stillAudio))
	}

	if code, out := run("voice", "quote", "--model", "qwen-audio-3.1-tts-plus", "--json"); code != 0 || !strings.Contains(out, `"max_voices": 5`) {
		t.Fatalf("voice quote failed: code=%d out=%s", code, out)
	}

	sampleWAV := filepath.Join(t.TempDir(), "my_voice.wav")
	_ = os.WriteFile(sampleWAV, []byte("RIFF0000WAVEfmt "), 0o600)
	if code, out := run("voice", "clone", "--model", "qwen-audio-3.1-tts-plus", "--file", sampleWAV, "--name", "MyNarrator", "--language", "zh", "--json"); code != 0 || !strings.Contains(out, `"cv_new_1"`) || gotVoiceFileName != "my_voice.wav" || gotVoiceModel != "qwen-audio-3.1-tts-plus" {
		t.Fatalf("voice clone failed: code=%d out=%s file=%q model=%q", code, out, gotVoiceFileName, gotVoiceModel)
	}

	if code, out := run("voice", "update", "cv_new_1", "--name", "Renamed", "--json"); code != 0 || !strings.Contains(out, `"Renamed"`) {
		t.Fatalf("voice update failed: code=%d out=%s", code, out)
	}

	if code, out := run("voice", "delete", "cv_new_1", "--json"); code != 0 || !strings.Contains(out, `"disabled_locally"`) {
		t.Fatalf("voice delete failed: code=%d out=%s", code, out)
	}
}

func TestVoiceScopeFlag(t *testing.T) {
	var (
		gotQuoteScope string
		gotCloneScope string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/voices/enroll/quote":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			gotQuoteScope, _ = body["scope"].(string)
			_, _ = w.Write([]byte(`{"code":0,"data":{"target_model":"qwen-audio-3.1-tts-plus","enrollment_price":0.5,"currency":"CNY","scope":"team","funding_source":"team_wallet","dry_run":true}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/voices":
			_ = r.ParseMultipartForm(16 << 20)
			gotCloneScope = r.FormValue("scope")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"code":0,"data":{"voice_id":"cv_team_2","public_id":"cv_team_2","name":"BrandVoice","target_model":"qwen-audio-3.1-tts-plus","status":"ready","operation_id":"op_v_2","enrollment_cost":0.5,"enrollment_currency":"CNY"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	store := auth.NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	_ = store.Save(auth.DefaultProfile, auth.ProfileCredentials{
		BaseURL:         srv.URL,
		ClientID:        auth.DefaultClient,
		AccessToken:     "s2cli_at_ok",
		RefreshToken:    "s2cli_rt_ok",
		AccessExpiresAt: time.Now().Add(10 * time.Minute),
	})

	run := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		app := &App{Auth: auth.NewAuthenticator(store), Stdout: &out, Stderr: &errBuf}
		return app.Execute(context.Background(), args), out.String(), errBuf.String()
	}

	if code, out, errOut := run("voice", "quote", "--model", "qwen-audio-3.1-tts-plus", "--scope", "team", "--json"); code != 0 || gotQuoteScope != "team" {
		t.Fatalf("voice quote --scope team failed: code=%d gotScope=%q out=%s err=%s", code, gotQuoteScope, out, errOut)
	}

	sampleWAV := filepath.Join(t.TempDir(), "brand.wav")
	_ = os.WriteFile(sampleWAV, []byte("RIFF0000WAVEfmt "), 0o600)
	if code, out, errOut := run("voice", "clone", "--model", "qwen-audio-3.1-tts-plus", "--file", sampleWAV, "--name", "BrandVoice", "--scope", "personal", "--json"); code != 0 || gotCloneScope != "personal" {
		t.Fatalf("voice clone --scope personal failed: code=%d gotScope=%q out=%s err=%s", code, gotCloneScope, out, errOut)
	}

	if code, _, _ := run("voice", "quote", "--model", "qwen-audio-3.1-tts-plus", "--scope", "invalid", "--json"); code == 0 {
		t.Fatalf("expected non-zero exit code for invalid --scope")
	}
}
