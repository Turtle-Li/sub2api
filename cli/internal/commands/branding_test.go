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

func TestTTAPIBrandingZeroLeakageAndLegacyStoreFallback(t *testing.T) {
	cfgRoot := t.TempDir()
	legacyDir := filepath.Join(cfgRoot, "ttai")
	newDir := filepath.Join(cfgRoot, "ttapi")
	if err := os.MkdirAll(legacyDir, 0o700); err != nil {
		t.Fatalf("mkdir legacy: %v", err)
	}
	legacyStore := auth.NewStore(filepath.Join(legacyDir, "credentials.json"))
	if err := legacyStore.Save(auth.DefaultProfile, auth.ProfileCredentials{
		BaseURL:         "https://studio.example.com",
		ClientID:        auth.LegacyTTAIClient,
		Resource:        auth.LegacyTTAIResourceURN,
		DeviceName:      "dev-box",
		AccessToken:     "ttai_at_legacy",
		RefreshToken:    "ttai_rt_legacy",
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
			ExecutablePath: filepath.Join(cfgRoot, "ttapi"),
		}
		code := app.Execute(context.Background(), args)
		return code, out.String(), errBuf.String()
	}

	// 1. All help outputs must use TTAPI / ttapi and never mention sub2 or ttai.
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
		if strings.Contains(combined, "sub2") || strings.Contains(combined, "ttai") {
			t.Fatalf("help %v leaked legacy branding:\nstdout=%s\nstderr=%s", args, out, errOut)
		}
	}

	// 2. auth status reads legacy ttai credentials silently without writing new dir and masks legacy client_id.
	code, out, errOut := run("auth", "status", "--json")
	if code != 0 {
		t.Fatalf("auth status failed: code=%d err=%s", code, errOut)
	}
	if !strings.Contains(out, `"logged_in": true`) || !strings.Contains(out, `"client_id": "ttapi_cli"`) {
		t.Fatalf("expected seamless legacy login with ttapi_cli display, got: %s", out)
	}
	if strings.Contains(strings.ToLower(out+errOut), "sub2") || strings.Contains(strings.ToLower(out+errOut), "ttai") {
		t.Fatalf("auth status leaked legacy branding: %s", out)
	}
	if _, err := os.Stat(filepath.Join(newDir, "credentials.json")); !os.IsNotExist(err) {
		t.Fatalf("read-only auth status must not create new credentials file")
	}

	// 3. doctor --offline reports ~/.config/ttapi path and never leaks legacy brand.
	code, out, errOut = run("doctor", "--offline", "--json")
	if code != 0 {
		t.Fatalf("doctor --offline failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if strings.Contains(strings.ToLower(out+errOut), "sub2") || strings.Contains(strings.ToLower(out+errOut), "ttai") {
		t.Fatalf("doctor --offline leaked legacy branding: %s", out)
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
		t.Fatalf("expected migrated credentials in ttapi dir: %v", err)
	}

	// 5. Legacy sub2 dir fallback still works when neither ttapi nor ttai dir exists.
	sub2Root := t.TempDir()
	sub2Dir := filepath.Join(sub2Root, "sub2")
	if err := os.MkdirAll(sub2Dir, 0o700); err != nil {
		t.Fatalf("mkdir sub2: %v", err)
	}
	if err := auth.NewStore(filepath.Join(sub2Dir, "credentials.json")).Save(auth.DefaultProfile, auth.ProfileCredentials{
		BaseURL:         "https://studio.example.com",
		ClientID:        auth.LegacyClient,
		Resource:        auth.LegacyCLIResourceURN,
		AccessToken:     "s2cli_at_legacy",
		RefreshToken:    "s2cli_rt_legacy",
		AccessExpiresAt: time.Now().Add(time.Hour),
		Scopes:          []string{"account:read"},
	}); err != nil {
		t.Fatalf("seed sub2 store: %v", err)
	}
	sub2Creds, err := auth.NewStore(filepath.Join(sub2Root, "ttapi", "credentials.json")).Load(auth.DefaultProfile)
	if err != nil || sub2Creds.AccessToken != "s2cli_at_legacy" {
		t.Fatalf("expected seamless sub2 fallback, got creds=%+v err=%v", sub2Creds, err)
	}
}
