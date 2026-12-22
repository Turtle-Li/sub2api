package commands

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/cli/internal/auth"
)

func TestUpdateAndGuideCommands(t *testing.T) {
	origVersion := Version
	Version = "1.0.0"
	t.Cleanup(func() { Version = origVersion })

	newBinary := []byte("#!/bin/sh\necho upgraded-sub2-1.2.0\n")
	sum := sha256.Sum256(newBinary)
	goodSHA := hex.EncodeToString(sum[:])

	tamperSHA := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cli/manifest.json":
			sha := goodSHA
			if tamperSHA {
				sha = "0000000000000000000000000000000000000000000000000000000000000000"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"latest_version": "1.2.0",
				"min_version":    "1.0.0",
				"skill_version":  "abcdef123456",
				"skill_url":      "/cli/skill.md",
				"available":      true,
				"binaries": map[string]any{
					"darwin-arm64": map[string]any{
						"platform": "darwin-arm64",
						"goos":     "darwin",
						"goarch":   "arm64",
						"filename": "ttapi-darwin-arm64",
						"url":      "/cli/downloads/ttapi-darwin-arm64",
						"sha256":   sha,
						"size":     len(newBinary),
					},
				},
			})
		case "/cli/downloads/ttapi-darwin-arm64":
			_, _ = w.Write(newBinary)
		case "/cli/skill.md":
			w.Header().Set("X-TTAPI-Skill-Version", "abcdef123456")
			w.Header().Set("X-TTAPI-CLI-Latest", "1.2.0")
			_, _ = w.Write([]byte("# Live Dynamic Skill Guide\n"))
		case "/api/v1/cli/v1/me":
			if r.Header.Get("X-TTAPI-CLI-Version") != "1.0.0" {
				t.Errorf("expected X-TTAPI-CLI-Version=1.0.0, got %q", r.Header.Get("X-TTAPI-CLI-Version"))
			}
			w.Header().Set("X-TTAPI-CLI-Latest", "1.2.0")
			w.Header().Set("X-TTAPI-CLI-Min-Version", "1.0.0")
			_, _ = w.Write([]byte(`{"code":0,"data":{"user_id":42}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	storeDir := t.TempDir()
	store := auth.NewStore(filepath.Join(storeDir, "credentials.json"))
	if err := store.Save(auth.DefaultProfile, auth.ProfileCredentials{
		BaseURL:         srv.URL,
		ClientID:        auth.DefaultClient,
		AccessToken:     "s2cli_at_test",
		AccessExpiresAt: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatalf("save credentials: %v", err)
	}
	authenticator := auth.NewAuthenticator(store)
	authenticator.HTTPClient = srv.Client()

	fakeBin := filepath.Join(t.TempDir(), "ttapi")
	if err := os.WriteFile(fakeBin, []byte("old-binary"), 0o755); err != nil {
		t.Fatalf("write old binary: %v", err)
	}

	newApp := func() (*App, *bytes.Buffer, *bytes.Buffer) {
		var out, errBuf bytes.Buffer
		return &App{
			Auth:           authenticator,
			Stdout:         &out,
			Stderr:         &errBuf,
			HTTPClient:     srv.Client(),
			ExecutablePath: fakeBin,
			Platform:       "darwin-arm64",
		}, &out, &errBuf
	}

	t.Run("me sends version header and includes update notice in clean JSON", func(t *testing.T) {
		app, out, errBuf := newApp()
		code := app.Execute(context.Background(), []string{"me", "--json"})
		if code != 0 {
			t.Fatalf("expected exit 0, got %d: %s", code, errBuf.String())
		}
		var env jsonEnvelope
		if err := json.Unmarshal(out.Bytes(), &env); err != nil || !env.OK {
			t.Fatalf("expected clean JSON envelope on stdout, got: %s", out.String())
		}
		if errBuf.Len() != 0 || env.Meta == nil || len(env.Meta.Notices) != 1 || env.Meta.Notices[0].Code != "CLI_UPDATE_AVAILABLE" || env.Meta.Notices[0].Action != "ttapi update" {
			t.Fatalf("expected only a JSON update notice: %s stderr: %q", out, errBuf.String())
		}
	})

	t.Run("update --check reports update available without touching binary", func(t *testing.T) {
		app, out, errBuf := newApp()
		code := app.Execute(context.Background(), []string{"update", "--check", "--json"})
		if code != 0 {
			t.Fatalf("expected exit 0, got %d: %s", code, errBuf.String())
		}
		if !bytes.Contains(out.Bytes(), []byte(`"update_available": true`)) {
			t.Fatalf("expected update_available true, got: %s", out.String())
		}
		raw, _ := os.ReadFile(fakeBin)
		if string(raw) != "old-binary" {
			t.Fatalf("binary must not change on --check")
		}
	})

	t.Run("update rejects tampered sha256 and leaves binary untouched", func(t *testing.T) {
		tamperSHA = true
		defer func() { tamperSHA = false }()

		app, out, _ := newApp()
		code := app.Execute(context.Background(), []string{"update", "--json"})
		if code == 0 {
			t.Fatalf("expected failure on SHA-256 mismatch, got stdout: %s", out.String())
		}
		raw, _ := os.ReadFile(fakeBin)
		if string(raw) != "old-binary" {
			t.Fatalf("binary must remain untouched on checksum failure")
		}
	})

	t.Run("update downloads verifies sha256 and replaces binary atomically", func(t *testing.T) {
		app, out, errBuf := newApp()
		code := app.Execute(context.Background(), []string{"update", "--json"})
		if code != 0 {
			t.Fatalf("expected exit 0, got %d: %s", code, errBuf.String())
		}
		if !bytes.Contains(out.Bytes(), []byte(`"updated": true`)) {
			t.Fatalf("expected updated true, got: %s", out.String())
		}
		raw, err := os.ReadFile(fakeBin)
		if err != nil {
			t.Fatalf("read replaced binary: %v", err)
		}
		if !bytes.Equal(raw, newBinary) {
			t.Fatalf("expected replaced binary content to match download")
		}
	})

	t.Run("guide fetches markdown directly and writes --out atomically", func(t *testing.T) {
		app, out, errBuf := newApp()
		code := app.Execute(context.Background(), []string{"guide"})
		if code != 0 {
			t.Fatalf("expected exit 0, got %d: %s", code, errBuf.String())
		}
		if out.String() != "# Live Dynamic Skill Guide\n" {
			t.Fatalf("unexpected raw guide output: %q", out.String())
		}

		savedPath := filepath.Join(t.TempDir(), "SKILL.md")
		app2, out2, errBuf2 := newApp()
		code = app2.Execute(context.Background(), []string{"guide", "--out", savedPath, "--json"})
		if code != 0 {
			t.Fatalf("expected exit 0, got %d: %s", code, errBuf2.String())
		}
		if !bytes.Contains(out2.Bytes(), []byte(`"skill_version": "abcdef123456"`)) {
			t.Fatalf("expected skill_version in json output, got: %s", out2.String())
		}
		saved, err := os.ReadFile(savedPath)
		if err != nil || string(saved) != "# Live Dynamic Skill Guide\n" {
			t.Fatalf("expected saved guide content, got err=%v content=%q", err, string(saved))
		}
	})
}

func TestCLIVersionMatchesVersionFile(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "VERSION"))
	if err != nil {
		t.Fatalf("read cli/VERSION: %v", err)
	}
	want := string(bytes.TrimSpace(raw))
	if want == "" {
		t.Fatal("cli/VERSION must not be empty")
	}
	if Version != want {
		t.Fatalf("commands.Version (%q) must match cli/VERSION (%q); bump both whenever CLI changes", Version, want)
	}
}
