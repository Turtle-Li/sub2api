package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/cli/internal/auth"
)

func TestAllCommandsHelpExitZeroAndCleanFlags(t *testing.T) {
	store := auth.NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	run := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		app := &App{
			Auth:   auth.NewAuthenticator(store),
			Stdout: &out,
			Stderr: &errBuf,
		}
		code := app.Execute(context.Background(), args)
		return code, out.String(), errBuf.String()
	}

	// Root --help must document [--size WxH|RATIO]
	code, out, errOut := run("--help")
	if code != 0 || !strings.Contains(out, "[--size WxH|RATIO]") || errOut != "" {
		t.Fatalf("root --help unexpected: code=%d out=%s err=%s", code, out, errOut)
	}

	// Every top-level module supports --help / -h / help with exit 0
	for _, mod := range []string{"image", "video", "tts", "voice", "bgm", "canvas", "auth"} {
		for _, flagArg := range []string{"--help", "-h", "help"} {
			c, o, e := run(mod, flagArg)
			if c != 0 || strings.TrimSpace(o) == "" || e != "" {
				t.Fatalf("`sub2 %s %s` failed: code=%d out=%q err=%q", mod, flagArg, c, o, e)
			}
		}
	}

	// Secondary subcommands return exit 0 on --help without "flag: help requested"
	subHelpCases := [][]string{
		{"capabilities", "--help"},
		{"me", "--help"},
		{"auth", "status", "--help"},
		{"login", "--help"},
		{"logout", "--help"},
		{"update", "--help"},
		{"guide", "--help"},
		{"version", "--help"},
		{"image", "quote", "--help"},
		{"image", "generate", "--help"},
		{"image", "jobs", "--help"},
		{"image", "download", "--help"},
		{"image", "cancel", "--help"},
		{"video", "quote", "--help"},
		{"video", "generate", "--help"},
		{"video", "create", "--help"},
		{"video", "download", "--help"},
		{"video", "poster", "--help"},
		{"tts", "voices", "--help"},
		{"tts", "quote", "--help"},
		{"tts", "generate", "--help"},
		{"voice", "list", "--help"},
		{"voice", "get", "--help"},
		{"voice", "quote", "--help"},
		{"voice", "clone", "--help"},
		{"voice", "update", "--help"},
		{"voice", "delete", "--help"},
		{"bgm", "catalog", "--help"},
		{"bgm", "quote", "--help"},
		{"bgm", "generate", "--help"},
		{"bgm", "get", "--help"},
		{"bgm", "download", "--help"},
		{"canvas", "list", "--help"},
		{"canvas", "get", "--help"},
		{"canvas", "create", "--help"},
		{"canvas", "update", "--help"},
		{"canvas", "bind", "--help"},
		{"canvas", "delete", "--help"},
		{"canvas", "export", "--help"},
		{"canvas", "exports", "--help"},
		{"canvas", "export-get", "--help"},
		{"canvas", "export-download", "--help"},
	}
	for _, tc := range subHelpCases {
		c, o, e := run(tc...)
		if c != 0 || strings.TrimSpace(o) == "" || e != "" || strings.Contains(o, "flag: help requested") {
			t.Fatalf("`sub2 %s` help failed: code=%d out=%q err=%q", strings.Join(tc, " "), c, o, e)
		}
	}

	// bgm quote --help must NOT include generate-only flags
	c, bgmQuoteHelp, _ := run("bgm", "quote", "--help")
	if c != 0 {
		t.Fatalf("bgm quote --help exited %d", c)
	}
	for _, forbidden := range []string{"-out", "-wait", "-poll-interval", "-dry-run", "-idempotency-key"} {
		if strings.Contains(bgmQuoteHelp, forbidden) {
			t.Fatalf("bgm quote --help leaked generate flag %q:\n%s", forbidden, bgmQuoteHelp)
		}
	}
}

func TestV12CapabilitiesFilterTTSVoicesAudioFlagLocalValidationAndAuthCanRefresh(t *testing.T) {
	var (
		netCalls    atomic.Int64
		gotCapQuery string
		videoBodies []map[string]any
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		netCalls.Add(1)
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/capabilities":
			gotCapQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"code":0,"data":{"version":"v1","detail":"compact","modules":{"audio_tts":{"default_model":"qwen-audio-3.1-tts-plus","system_voices":[{"id":"Cherry","name":"Cherry（温柔女声）","source":"system","provider":"qwen"}],"char_counting_rules":{"qwen_han2_no_ssml":"2x"},"models":[{"id":"qwen-audio-3.1-tts-plus"}]}}}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/voices":
			_, _ = w.Write([]byte(`{"code":0,"data":{"items":[{"voice_id":"cv_user_1","name":"MyClone"}]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/video/jobs/quote":
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			videoBodies = append(videoBodies, b)
			_, _ = w.Write([]byte(`{"code":0,"data":{"pricing_revision":"rev-audio","dry_run":true}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	store := auth.NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	_ = store.Save(auth.DefaultProfile, auth.ProfileCredentials{
		BaseURL:         srv.URL,
		ClientID:        auth.DefaultClient,
		AccessToken:     "s2cli_at_secret",
		RefreshToken:    "s2cli_rt_secret",
		AccessExpiresAt: time.Now().Add(-1 * time.Minute), // expired access token, but refreshable
		Scopes:          []string{"account:read", "voice:read", "media:video:create"},
	})
	_ = store.Save("no-refresh", auth.ProfileCredentials{
		BaseURL:         srv.URL,
		ClientID:        auth.DefaultClient,
		AccessToken:     "s2cli_at_secret2",
		AccessExpiresAt: time.Now().Add(-1 * time.Minute),
	})

	run := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		app := &App{
			Auth:   auth.NewAuthenticator(store),
			Stdout: &out,
			Stderr: &errBuf,
		}
		code := app.Execute(context.Background(), args)
		return code, out.String(), errBuf.String()
	}

	// 1. auth status exposes can_refresh without leaking tokens
	code, out, _ := run("auth", "status", "--json")
	if code != 0 || !strings.Contains(out, `"can_refresh": true`) || !strings.Contains(out, `"access_valid": false`) || strings.Contains(out, "s2cli_rt_secret") {
		t.Fatalf("auth status unexpected: code=%d out=%s", code, out)
	}
	code, out, _ = run("--profile", "no-refresh", "auth", "status", "--json")
	if code != 0 || !strings.Contains(out, `"can_refresh": false`) {
		t.Fatalf("auth status no-refresh unexpected: code=%d out=%s", code, out)
	}

	// 2. Local validation on tts quote & voice quote prevents unnecessary network calls
	netCalls.Store(0)
	for _, badArgs := range [][]string{
		{"tts", "quote", "--model", "qwen-audio-3.1-tts-plus", "--text", "你好", "--json"}, // missing --voice
		{"tts", "quote", "--voice", "Cherry", "--text", "你好", "--json"},                  // missing --model
		{"tts", "quote", "--model", "qwen-audio-3.1-tts-plus", "--voice", "Cherry", "--json"},
		{"voice", "quote", "--json"}, // missing --model
	} {
		c, _, _ := run(badArgs...)
		if c == 0 {
			t.Fatalf("expected validation error for %v", badArgs)
		}
	}
	if netCalls.Load() != 0 {
		t.Fatalf("local validation should not trigger network requests, got %d", netCalls.Load())
	}

	// Update stored token to valid for live mock API calls
	_ = store.Save(auth.DefaultProfile, auth.ProfileCredentials{
		BaseURL:         srv.URL,
		ClientID:        auth.DefaultClient,
		AccessToken:     "s2cli_at_secret",
		RefreshToken:    "s2cli_rt_secret",
		AccessExpiresAt: time.Now().Add(10 * time.Minute),
	})

	// 3. capabilities --module & --compact sends query params and prints single-line compact JSON
	code, out, _ = run("capabilities", "--module", "video", "--compact", "--json")
	if code != 0 {
		t.Fatalf("capabilities --compact failed: code=%d out=%s", code, out)
	}
	if gotCapQuery != "detail=compact&module=video" {
		t.Fatalf("unexpected capabilities query: %q", gotCapQuery)
	}
	if strings.Count(strings.TrimSpace(out), "\n") != 0 {
		t.Fatalf("expected compact single-line JSON output, got:\n%s", out)
	}

	// 4. tts voices combines system_voices + custom_voices
	code, out, _ = run("tts", "voices", "--json")
	if code != 0 || !strings.Contains(out, `"Cherry"`) || !strings.Contains(out, `"cv_user_1"`) {
		t.Fatalf("tts voices failed: code=%d out=%s", code, out)
	}

	// 5. video --audio is omitted unless explicitly supplied
	code, out, _ = run("video", "quote", "--model", "minimax/hailuo-02-fast", "--prompt", "waves", "--seconds", "6", "--json")
	if code != 0 {
		t.Fatalf("video quote default audio failed: code=%d out=%s", code, out)
	}
	code, out, _ = run("video", "quote", "--model", "minimax/hailuo-02-fast", "--prompt", "waves", "--seconds", "6", "--audio=false", "--json")
	if code != 0 {
		t.Fatalf("video quote --audio=false failed: code=%d out=%s", code, out)
	}
	code, out, _ = run("video", "quote", "--model", "minimax/hailuo-02-fast", "--prompt", "waves", "--seconds", "6", "--audio=true", "--json")
	if code != 0 {
		t.Fatalf("video quote --audio=true failed: code=%d out=%s", code, out)
	}
	if len(videoBodies) != 3 {
		t.Fatalf("expected 3 video quote payloads, got %d", len(videoBodies))
	}
	if _, exists := videoBodies[0]["audio"]; exists {
		t.Fatalf("omitting --audio must not set audio field: %+v", videoBodies[0])
	}
	if v, ok := videoBodies[1]["audio"].(bool); !ok || v {
		t.Fatalf("expected audio=false, got: %+v", videoBodies[1])
	}
	if v, ok := videoBodies[2]["audio"].(bool); !ok || !v {
		t.Fatalf("expected audio=true, got: %+v", videoBodies[2])
	}
}
