package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/cli/internal/auth"
)

func TestCLI2LinuxTwoPhaseLoginAndAuthStatus(t *testing.T) {
	dir := t.TempDir()
	store := auth.NewStore(filepath.Join(dir, "credentials.json"))

	var srvURL string
	approved := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/cli/oauth/metadata":
			_ = json.NewEncoder(w).Encode(auth.Metadata{
				Resource:                    auth.CLIResourceURN,
				ClientID:                    auth.DefaultClient,
				AuthorizationEndpoint:       srvURL + "/oauth/cli/authorize",
				DeviceAuthorizationEndpoint: srvURL + "/api/v1/cli/oauth/device",
				TokenEndpoint:               srvURL + "/api/v1/cli/oauth/token",
				RevocationEndpoint:          srvURL + "/api/v1/cli/oauth/revoke",
				GrantTypesSupported:         []string{"authorization_code", "refresh_token", auth.DeviceGrantType},
				ScopesSupported:             []string{"account:read", "media:image:create", "canvas:delete"},
			})
		case "/api/v1/cli/oauth/device":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"device_code":      "s2cli_dc_top_secret_never_print",
				"user_code":        "KLMNP-QRSTV",
				"verification_uri": srvURL + "/oauth/cli/device",
				"expires_in":       600,
				"interval":         5,
			})
		case "/api/v1/cli/oauth/token":
			if !approved {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "authorization_pending"})
				return
			}
			_ = json.NewEncoder(w).Encode(auth.TokenResponse{
				AccessToken:  "s2cli_at_secret_access",
				RefreshToken: "s2cli_rt_secret_refresh",
				TokenType:    "Bearer",
				ExpiresIn:    600,
				Scope:        "account:read media:image:create",
			})
		case "/cli/manifest.json":
			_ = json.NewEncoder(w).Encode(cliReleaseManifest{
				LatestVersion: "2.0.0",
				MinVersion:    "1.0.0",
				SkillVersion:  "abc123",
				Available:     true,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	fakeNow := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	authenticator := auth.NewAuthenticator(store)
	authenticator.HTTPClient = srv.Client()
	authenticator.Now = func() time.Time { return fakeNow }

	run := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		app := &App{
			Auth:       authenticator,
			HTTPClient: srv.Client(),
			Stdout:     &out,
			Stderr:     &errBuf,
			EnvDetector: func() auth.EnvInfo {
				return auth.EnvInfo{
					OS:              "linux",
					Arch:            "amd64",
					IsSSH:           true,
					Headless:        true,
					RecommendedMode: "device",
					Reason:          "linux_ssh_session",
				}
			},
		}
		code := app.Execute(context.Background(), args)
		return code, out.String(), errBuf.String()
	}

	// 1. Fresh install auth status must succeed with logged_in=false (regression fix for os.ErrNotExist).
	code, stdout, _ := run("auth", "status", "--json")
	if code != 0 || !strings.Contains(stdout, `"logged_in": false`) || !strings.Contains(stdout, `"server_verified": false`) {
		t.Fatalf("unexpected fresh auth status: code=%d stdout=%s", code, stdout)
	}

	// 2. Agent two-phase login: --device --no-wait --json must NEVER leak device_code.
	code, stdout, stderr := run("login", "--base-url", srv.URL, "--device", "--no-wait", "--json")
	if code != 0 {
		t.Fatalf("start device login failed: code=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	if strings.Contains(stdout, "s2cli_dc_") || strings.Contains(stderr, "s2cli_dc_") {
		t.Fatalf("device_code leaked to output! stdout=%s stderr=%s", stdout, stderr)
	}
	var startEnv struct {
		OK   bool                     `json:"ok"`
		Data auth.DevicePendingResult `json:"data"`
	}
	if err := json.Unmarshal([]byte(stdout), &startEnv); err != nil || !startEnv.OK || startEnv.Data.UserCode != "KLMNP-QRSTV" {
		t.Fatalf("unexpected start envelope: %v %s", err, stdout)
	}
	if !strings.Contains(stdout, `"canvas:delete"`) {
		t.Fatalf("default login (--preset full) should request canvas:delete when supported: %s", stdout)
	}

	// 3. auth status shows pending_login summary without device_code.
	code, stdout, _ = run("auth", "status", "--json")
	if code != 0 || !strings.Contains(stdout, "KLMNP-QRSTV") || strings.Contains(stdout, "s2cli_dc_") {
		t.Fatalf("unexpected pending auth status: code=%d stdout=%s", code, stdout)
	}

	// 4. Approve on server, advance clock, and complete login.
	approved = true
	fakeNow = fakeNow.Add(6 * time.Second)
	code, stdout, stderr = run("login", "--complete", "--login-id", startEnv.Data.LoginID, "--json")
	if code != 0 {
		t.Fatalf("complete failed: code=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	if strings.Contains(stdout, "s2cli_at_") || strings.Contains(stdout, "s2cli_rt_") {
		t.Fatalf("tokens leaked to stdout: %s", stdout)
	}
	if !strings.Contains(stdout, `"status": "authenticated"`) {
		t.Fatalf("expected authenticated status: %s", stdout)
	}

	// 5. Doctor checks storage probe + server discovery without leaking proxy secrets.
	t.Setenv("HTTPS_PROXY", "http://user:supersecretproxy@proxy.internal:8080")
	code, stdout, _ = run("doctor", "--check-storage", "--json")
	if code != 0 {
		t.Fatalf("doctor failed: code=%d stdout=%s", code, stdout)
	}
	if strings.Contains(stdout, "supersecretproxy") || strings.Contains(stdout, "proxy.internal") {
		t.Fatalf("doctor leaked proxy credentials: %s", stdout)
	}
	if !strings.Contains(stdout, `"device_flow_supported": true`) || !strings.Contains(stdout, `"STORAGE_PROBE_OK"`) {
		t.Fatalf("doctor missing expected checks: %s", stdout)
	}
}

func TestCLI2DoctorAndVersionWorkWithoutHome(t *testing.T) {
	var out, errBuf bytes.Buffer
	app := &App{
		Auth:     nil,
		StoreErr: errors.New("HOME unset"),
		Stdout:   &out,
		Stderr:   &errBuf,
	}
	if code := app.Execute(context.Background(), []string{"version", "--json"}); code != 0 {
		t.Fatalf("version must work without HOME; code=%d out=%s err=%s", code, out.String(), errBuf.String())
	}
	out.Reset()
	if code := app.Execute(context.Background(), []string{"doctor", "--offline", "--json"}); code != 0 {
		t.Fatalf("doctor --offline must execute without HOME; code=%d out=%s err=%s", code, out.String(), errBuf.String())
	}
	if !strings.Contains(out.String(), "STORAGE_UNRESOLVED") {
		t.Fatalf("expected STORAGE_UNRESOLVED diagnostic: %s", out.String())
	}
}

func TestCLI2UpdateRejectsUnsafeArtifactURLs(t *testing.T) {
	if _, err := resolveArtifactURL("https://api.example.com", "//evil.example.com/sub2"); err == nil {
		t.Fatal("expected protocol-relative URL to be rejected")
	}
	if _, err := resolveArtifactURL("https://api.example.com", "http://api.example.com/cli/downloads/sub2-linux-amd64"); err == nil {
		t.Fatal("expected scheme downgrade to be rejected")
	}
	if _, err := resolveArtifactURL("https://api.example.com", "https://api.example.com/other/path"); err == nil {
		t.Fatal("expected unexpected artifact path to be rejected")
	}
	got, err := resolveArtifactURL("https://api.example.com", "/cli/downloads/sub2-linux-amd64")
	if err != nil || got != "https://api.example.com/cli/downloads/sub2-linux-amd64" {
		t.Fatalf("valid relative artifact failed: got=%q err=%v", got, err)
	}
}
