package commands

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/cli/internal/auth"
)

func TestTTAIBrandingZeroLeakageAndLegacyStoreFallback(t *testing.T) {
	cfgRoot := t.TempDir()
	legacyDir := filepath.Join(cfgRoot, "sub2")
	newDir := filepath.Join(cfgRoot, "ttai")
	if err := os.MkdirAll(legacyDir, 0o700); err != nil {
		t.Fatalf("mkdir legacy: %v", err)
	}
	legacyStore := auth.NewStore(filepath.Join(legacyDir, "credentials.json"))
	if err := legacyStore.Save(auth.DefaultProfile, auth.ProfileCredentials{
		BaseURL:         "https://studio.example.com",
		ClientID:        auth.LegacyClient,
		Resource:        auth.LegacyCLIResourceURN,
		DeviceName:      "dev-box",
		AccessToken:     "s2cli_at_legacy",
		RefreshToken:    "s2cli_rt_legacy",
		AccessExpiresAt: time.Now().Add(time.Hour),
		Scopes:          []string{"account:read"},
	}); err != nil {
		t.Fatalf("seed legacy store: %v", err)
	}

	store := auth.NewStore(filepath.Join(newDir, "credentials.json"))
	run := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		app := &App{
			Auth:           auth.NewAuthenticator(store),
			Stdout:         &out,
			Stderr:         &errBuf,
			ExecutablePath: filepath.Join(cfgRoot, "ttai"),
		}
		code := app.Execute(context.Background(), args)
		return code, out.String(), errBuf.String()
	}

	// 1. All help outputs must use TTAI / ttai and never mention sub2.
	helpCases := [][]string{
		{"--help"},
		{"version", "--help"},
		{"login", "--help"},
		{"logout", "--help"},
		{"auth", "--help"},
		{"auth", "status", "--help"},
		{"doctor", "--help"},
		{"me", "--help"},
		{"capabilities", "--help"},
		{"director", "--help"},
		{"director", "storyboard", "--help"},
		{"canvas", "--help"},
		{"canvas", "storyboard", "--help"},
		{"canvas", "export", "--help"},
		{"image", "--help"},
		{"image", "generate", "--help"},
		{"video", "--help"},
		{"video", "generate", "--help"},
		{"bgm", "--help"},
		{"tts", "--help"},
		{"voice", "--help"},
		{"update", "--help"},
		{"guide", "--help"},
	}
	for _, args := range helpCases {
		code, out, errOut := run(args...)
		if code != 0 {
			t.Fatalf("help %v exited %d: err=%s", args, code, errOut)
		}
		combined := strings.ToLower(out + "\n" + errOut)
		if strings.Contains(combined, "sub2") {
			t.Fatalf("help %v leaked sub2 branding:\nstdout=%s\nstderr=%s", args, out, errOut)
		}
	}

	// 2. auth status reads legacy credentials silently without writing new dir and masks legacy client_id.
	code, out, errOut := run("auth", "status", "--json")
	if code != 0 {
		t.Fatalf("auth status failed: code=%d err=%s", code, errOut)
	}
	if !strings.Contains(out, `"logged_in": true`) || !strings.Contains(out, `"client_id": "ttai_cli"`) {
		t.Fatalf("expected seamless legacy login with ttai_cli display, got: %s", out)
	}
	if strings.Contains(strings.ToLower(out+errOut), "sub2") {
		t.Fatalf("auth status leaked sub2 branding: %s", out)
	}
	if _, err := os.Stat(filepath.Join(newDir, "credentials.json")); !os.IsNotExist(err) {
		t.Fatalf("read-only auth status must not create new credentials file")
	}

	// 3. doctor --offline reports ~/.config/ttai path and never leaks sub2.
	code, out, errOut = run("doctor", "--offline", "--json")
	if code != 0 {
		t.Fatalf("doctor --offline failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if strings.Contains(strings.ToLower(out+errOut), "sub2") {
		t.Fatalf("doctor --offline leaked sub2 branding: %s", out)
	}
	if !strings.Contains(out, `"logged_in": true`) {
		t.Fatalf("doctor should detect legacy credentials silently, got: %s", out)
	}

	// 4. Subsequent Save migrates credentials cleanly into newDir/credentials.json.
	creds, err := store.Load(auth.DefaultProfile)
	if err != nil {
		t.Fatalf("load migrated creds: %v", err)
	}
	if err := store.Save(auth.DefaultProfile, creds); err != nil {
		t.Fatalf("save migrated creds: %v", err)
	}
	if _, err := os.Stat(filepath.Join(newDir, "credentials.json")); err != nil {
		t.Fatalf("expected migrated credentials in ttai dir: %v", err)
	}
}
