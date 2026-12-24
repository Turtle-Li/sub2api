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

func TestAuthStatusAndDoctorRefreshRecovery(t *testing.T) {
	now := time.Now().UTC()
	store := auth.NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	app := &App{Auth: auth.NewAuthenticator(store)}
	app.Auth.Now = func() time.Time { return now }
	const id = "abcdEFGH01234567"
	for _, tc := range []struct {
		name, attempt       string
		inFlight, uncertain bool
		age                 time.Duration
		count               int
		pending             bool
	}{
		{"interrupted", id, true, false, 10 * time.Minute, 2, true},
		{"pending", id, false, false, time.Minute, 1, true},
		{"legacy", "", true, false, time.Minute, 0, false},
		{"expired", id, true, false, 11 * time.Minute, 1, false},
		{"exhausted", id, true, false, time.Minute, 3, false},
		{"locked", id, false, true, time.Minute, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := store.Save(auth.DefaultProfile, auth.ProfileCredentials{
				BaseURL: "https://example.org", RefreshToken: "secret-rt", RefreshInFlight: tc.inFlight,
				RefreshUncertain: tc.uncertain, RefreshAttemptID: tc.attempt, RefreshStartedAt: now.Add(-tc.age), RefreshAttemptCount: tc.count,
			}); err != nil {
				t.Fatal(err)
			}
			status, err := app.cmdAuth(auth.DefaultProfile, []string{"status"})
			if err != nil {
				t.Fatal(err)
			}
			check, _ := app.doctorAuthCheck(auth.DefaultProfile)
			for _, output := range []any{status, check.Details} {
				fields := output.(map[string]any)
				if fields["can_refresh"] != tc.pending || fields["refresh_uncertain"] != !tc.pending || (fields["refresh_recovery_pending"] == true) != tc.pending {
					t.Fatal("incorrect recovery status")
				}
				b, err := json.Marshal(output)
				if err != nil || bytes.Contains(b, []byte(id)) || bytes.Contains(b, []byte("secret-rt")) {
					t.Fatal("status must not expose credentials or attempt IDs")
				}
			}
		})
	}
}

func TestCommandsReadJSONAndDownloadFlow(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer s2cli_at_ok" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"code":401,"reason":"INVALID_CLI_TOKEN","message":"bad token"}`))
			return
		}
		switch r.URL.Path {
		case "/api/v1/cli/v1/capabilities":
			_, _ = w.Write([]byte(`{"code":0,"data":{"version":"v1","funding_policy":{"bonus_balance_allowed":["llm","image"],"permanent_balance_only":["video","audio_tts","voice_enroll"]}}}`))
		case "/api/v1/cli/v1/canvases":
			_, _ = w.Write([]byte(`{"code":0,"data":{"items":[{"id":"cv_1","title":"Demo"}]}}`))
		case "/api/v1/cli/v1/voices":
			_, _ = w.Write([]byte(`{"code":0,"data":{"items":[{"voice_id":"cv_voice_1","name":"Narrator"}]}}`))
		case "/api/v1/cli/v1/video/jobs/v1/content":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write([]byte("MP4-DATA"))
		default:
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"code":403,"reason":"CLI_SCOPE_REQUIRED","message":"missing scope"}`))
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
		Scopes:          []string{"account:read", "canvas:read", "media:video:read", "voice:read"},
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

	// auth status must never leak raw token values.
	code, out, _ := run("auth", "status", "--json")
	if code != 0 || strings.Contains(out, "s2cli_at_ok") || strings.Contains(out, "s2cli_rt_ok") {
		t.Fatalf("auth status failed or leaked secrets: code=%d out=%s", code, out)
	}

	code, out, _ = run("capabilities", "--json")
	if code != 0 || !strings.Contains(out, `"permanent_balance_only"`) {
		t.Fatalf("capabilities failed: code=%d out=%s", code, out)
	}

	code, out, _ = run("canvas", "list", "--json")
	if code != 0 || !strings.Contains(out, `"cv_1"`) {
		t.Fatalf("canvas list failed: code=%d out=%s", code, out)
	}

	code, out, _ = run("voice", "list", "--json")
	if code != 0 || !strings.Contains(out, `"cv_voice_1"`) {
		t.Fatalf("voice list failed: code=%d out=%s", code, out)
	}

	videoPath := filepath.Join(t.TempDir(), "clip.mp4")
	code, out, _ = run("video", "download", "v1", "--out", videoPath, "--json")
	if code != 0 {
		t.Fatalf("video download failed: code=%d out=%s", code, out)
	}
	var env struct {
		OK   bool `json:"ok"`
		Data struct {
			Bytes int64 `json:"bytes"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil || !env.OK || env.Data.Bytes != 8 {
		t.Fatalf("unexpected download json: %s (err=%v)", out, err)
	}
	rawVideo, err := os.ReadFile(videoPath)
	if err != nil || string(rawVideo) != "MP4-DATA" {
		t.Fatalf("unexpected video bytes: %q err=%v", string(rawVideo), err)
	}

	// Verify structured error envelope on 403.
	code, out, _ = run("image", "jobs", "--json")
	if code != 1 || !strings.Contains(out, `"CLI_SCOPE_REQUIRED"`) {
		t.Fatalf("expected structured 403 JSON error, got code=%d out=%s", code, out)
	}
}

func TestVideoDownloadFollows302DirectCDNWithoutForwardingAuth(t *testing.T) {
	var cdnGotAuth string
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cdnGotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write([]byte("DIRECT-CDN-MP4"))
	}))
	defer cdn.Close()

	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer s2cli_at_ok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/api/v1/cli/v1/video/jobs/v_cdn/content" {
			w.Header().Set("Location", cdn.URL+"/video.mp4?sign=ok")
			w.WriteHeader(http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer api.Close()

	store := auth.NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	_ = store.Save(auth.DefaultProfile, auth.ProfileCredentials{
		BaseURL:         api.URL,
		ClientID:        auth.DefaultClient,
		AccessToken:     "s2cli_at_ok",
		RefreshToken:    "s2cli_rt_ok",
		AccessExpiresAt: time.Now().Add(10 * time.Minute),
		Scopes:          []string{"media:video:read"},
	})

	var out, errBuf bytes.Buffer
	app := &App{
		Auth:   auth.NewAuthenticator(store),
		Stdout: &out,
		Stderr: &errBuf,
	}
	videoPath := filepath.Join(t.TempDir(), "direct.mp4")
	code := app.Execute(context.Background(), []string{"video", "download", "v_cdn", "--out", videoPath, "--json"})
	if code != 0 {
		t.Fatalf("video download 302 failed: code=%d out=%s err=%s", code, out.String(), errBuf.String())
	}
	if cdnGotAuth != "" {
		t.Fatalf("CDN request unexpectedly received Authorization header %q", cdnGotAuth)
	}
	raw, err := os.ReadFile(videoPath)
	if err != nil || string(raw) != "DIRECT-CDN-MP4" {
		t.Fatalf("unexpected direct CDN bytes: %q err=%v", string(raw), err)
	}
}
