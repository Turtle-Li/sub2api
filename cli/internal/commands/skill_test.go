package commands

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/cli/internal/auth"
	"github.com/Wei-Shaw/sub2api/cli/internal/client"
	"github.com/Wei-Shaw/sub2api/cli/internal/skill"
	ttapiskill "github.com/Wei-Shaw/sub2api/cli/skills/ttapi-creative"
)

func skillApp(t *testing.T, origin string) (*App, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", root)
	t.Setenv("USERPROFILE", root)
	t.Setenv("TTAPI_BASE_URL", "")
	t.Setenv("TTAI_BASE_URL", "")
	t.Setenv("SUB2_BASE_URL", "")
	t.Setenv("TTAPI_SKILL_AUTOSYNC", "1")
	store := auth.NewStore(filepath.Join(root, "cfg", "credentials.json"))
	if origin != "" {
		if err = store.Save("default", auth.ProfileCredentials{BaseURL: origin, ClientID: auth.DefaultClient, AccessToken: "local-access-only", AccessExpiresAt: time.Now().Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	return &App{Auth: auth.NewAuthenticator(store), ExecutablePath: filepath.Join(root, "ttapi"), Platform: "darwin-arm64"}, root
}

func runSkillCLI(t *testing.T, a *App, expected int, args ...string) (string, string) {
	t.Helper()
	var out, stderr bytes.Buffer
	a.Stdout = &out
	a.Stderr = &stderr
	code := a.Execute(t.Context(), args)
	if code != expected {
		t.Fatalf("%v returned %d: %.500s / %s", args, code, out.String(), stderr.String())
	}
	if slices.Contains(args, "--json") && !slices.Contains(args, "--help") && (stderr.Len() != 0 || !json.Valid(out.Bytes())) {
		t.Fatalf("invalid JSON or stderr: %.300s / %s", out.String(), stderr.String())
	}
	return out.String(), stderr.String()
}

func TestSkillCommandsAndReadOnlyDoctor(t *testing.T) {
	a, root := skillApp(t, "")
	for _, op := range []string{"install", "status", "sync", "uninstall"} {
		out, _ := runSkillCLI(t, a, 0, "skill", op, "--help")
		if !strings.Contains(out, "--host") || !strings.Contains(out, "--json") {
			t.Fatal(out)
		}
	}
	out, _ := runSkillCLI(t, a, 1, "skill", "install", "--json")
	if !strings.Contains(out, "codex") {
		t.Fatal(out)
	}
	for _, args := range [][]string{{"skill", "status", "--offline", "--json"}, {"doctor", "--offline", "--json"}} {
		out, _ = runSkillCLI(t, a, 0, args...)
		if args[0] == "doctor" && !strings.Contains(out, `"name": "skill"`) {
			t.Fatal(out)
		}
	}
	if _, e := os.Stat(filepath.Join(root, "cfg")); !os.IsNotExist(e) {
		t.Fatal("diagnostics created storage")
	}
	runSkillCLI(t, a, 0, "skill", "install", "--host", "claude", "--offline", "--json")
	m := a.skills("default")
	s, e := m.Load()
	if e != nil || len(s.Installs) != 1 || s.Installs[0].Host != "claude-code" {
		t.Fatal(s, e)
	}
	oldState := filepath.Join(m.Dir, "skill-state.json")
	if e = os.Remove(oldState + ".lock"); e != nil {
		t.Fatal(e)
	}
	before, e := os.Stat(oldState)
	if e != nil {
		t.Fatal(e)
	}
	_, p, _ := skill.Target("codex", "")
	if e = os.MkdirAll(filepath.Dir(p), 0755); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(p, ttapiskill.SkillMD, 0644); e != nil {
		t.Fatal(e)
	}
	out, _ = runSkillCLI(t, a, 0, "skill", "status", "--offline", "--json")
	if !strings.Contains(out, "SKILL_ADOPT_AVAILABLE") {
		t.Fatal(out)
	}
	out, _ = runSkillCLI(t, a, 0, "doctor", "--offline", "--json")
	if !strings.Contains(out, `"duplicate": true`) || !strings.Contains(out, "SKILL_REVIEW") {
		t.Fatal(out)
	}
	after, e := os.Stat(oldState)
	if e != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("state changed")
	}
	if _, e = os.Stat(oldState + ".lock"); !os.IsNotExist(e) {
		t.Fatal("created lock")
	}
	runSkillCLI(t, a, 0, "skill", "uninstall", "--all", "--json")
	if _, e = os.Stat(p); e != nil {
		t.Fatal("unmanaged file removed")
	}
}

func TestGuideTopics(t *testing.T) {
	a, _ := skillApp(t, "")
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/cli/skill.md" || r.Header.Get("Authorization") != "" {
			t.Error("invalid guide request")
		}
		if r.URL.Query().Get("topic") == "media" || r.URL.Query().Get("topic") == "digital_human" {
			http.Error(w, "unavailable", 503)
			return
		}
		if r.URL.Query().Get("topic") == "director" {
			// Simulate legacy server ignoring ?topic and omitting X-TTAPI-Skill-Revision.
			fmt.Fprint(w, "legacy-main-doc-without-revision-header")
			return
		}
		w.Header().Set("X-TTAPI-Skill-Revision", "5")
		fmt.Fprint(w, "live-"+r.URL.Query().Get("topic"))
	}))
	defer srv.Close()
	out, _ := runSkillCLI(t, a, 0, "guide", "--list-topics", "--json")
	var l struct{ Data struct{ Topics []string } }
	if json.Unmarshal([]byte(out), &l) != nil || !slices.Equal(l.Data.Topics, []string{"director", "media", "digital_human", "audio", "canvas", "tools", "library", "breakdown", "characters"}) {
		t.Fatal(out)
	}
	out, _ = runSkillCLI(t, a, 0, "guide", "--topic", "audio", "--base-url", srv.URL)
	if out != "live-audio" {
		t.Fatal(out)
	}
	out, _ = runSkillCLI(t, a, 0, "guide", "--topic", "media", "--base-url", srv.URL)
	if !strings.Contains(out, "ttapi video") {
		t.Fatal(out)
	}
	out, _ = runSkillCLI(t, a, 0, "guide", "--topic", "digital_human", "--base-url", srv.URL)
	for _, token := range []string{"Echo", "Pulse", "Aura", "Nova", "Aria", "--model nova --size 1080p --ref-image", "--model aria --size 1080p --ref-image", "超过 60 秒不加价"} {
		if !strings.Contains(out, token) {
			t.Fatalf("missing digital human guidance: %s", token)
		}
	}
	// Legacy server without X-TTAPI-Skill-Revision must fall back to embedded topic doc.
	out, _ = runSkillCLI(t, a, 0, "guide", "--topic", "director", "--base-url", srv.URL)
	if !strings.Contains(out, "ttapi director") || strings.Contains(out, "legacy-main-doc") {
		t.Fatal(out)
	}
	out, _ = runSkillCLI(t, a, 0, "guide", "--offline", "--topic", "canvas", "--base-url", srv.URL)
	if !strings.Contains(out, "export.json") {
		t.Fatal(out)
	}
	out, _ = runSkillCLI(t, a, 0, "guide", "--topic", "director")
	if !strings.Contains(out, "ttapi director") {
		t.Fatal(out)
	}
	// Offline guide must ignore invalid TTAPI_BASE_URL from environment.
	t.Setenv("TTAPI_BASE_URL", "http://insecure.invalid")
	out, _ = runSkillCLI(t, a, 0, "guide", "--offline")
	if out != string(ttapiskill.SkillMD) {
		t.Fatal("offline main guide mismatch")
	}
	t.Setenv("TTAPI_BASE_URL", "")
	runSkillCLI(t, a, 1, "guide", "--topic", "../bad", "--base-url", srv.URL, "--json")
	if calls.Load() != 4 {
		t.Fatal(calls.Load())
	}
}

type orderedOutput struct {
	bytes.Buffer
	ready atomic.Bool
}

func (w *orderedOutput) Write(p []byte) (int, error) {
	n, e := w.Buffer.Write(p)
	if json.Valid(w.Bytes()) {
		w.ready.Store(true)
	}
	return n, e
}

func TestBusinessHintsAndPostOutputSync(t *testing.T) {
	for _, scenario := range []string{"success", "failure", "approval", "business error"} {
		t.Run(scenario, func(t *testing.T) {
			var stdout orderedOutput
			var syncCalls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/cli/v1/capabilities", "/api/v1/cli/v1/me":
					w.Header().Set("X-TTAPI-CLI-Min-Version", "8.0.0")
					w.Header().Set("X-TTAPI-CLI-Latest", "9.0.0")
					w.Header().Set("X-TTAPI-Skill-Revision", "17")
					w.Header().Set("X-TTAPI-Skill-Min-Revision", "17")
					if scenario == "business error" {
						w.WriteHeader(403)
						fmt.Fprint(w, `{"error":"forbidden"}`)
						return
					}
					fmt.Fprint(w, `{"code":0,"data":{"live":true}}`)
				case "/cli/skill.md":
					if !stdout.ready.Load() || r.Header.Get("Authorization") != "" {
						t.Error("synchronized before JSON or sent credentials")
					}
					syncCalls.Add(1)
					if scenario == "failure" {
						http.Error(w, "oops", 500)
						return
					}
					b := strings.ReplaceAll(string(ttapiskill.SkillMD), "<TTAPI_BASE_URL>", "https://studio.example.com")
					b = strings.Replace(b, `skill_revision: "16"`, `skill_revision: "17"`, 1)
					if scenario == "approval" {
						b = strings.Replace(b, "name: ttapi-creative", "name: renamed", 1)
					}
					fmt.Fprint(w, b)
				default:
					t.Errorf("unexpected route: %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			a, _ := skillApp(t, srv.URL)
			runSkillCLI(t, a, 0, "skill", "install", "--offline", "--host", "codex", "--json")
			t.Setenv("TTAPI_BASE_URL", "https://ignored.invalid")
			var stderr bytes.Buffer
			a.Stdout = &stdout
			a.Stderr = &stderr
			code := a.Execute(t.Context(), []string{"capabilities", "--compact", "--json"})
			want := 0
			if scenario == "business error" {
				want = 1
			}
			if code != want || stderr.Len() != 0 || syncCalls.Load() != 1 || !json.Valid(stdout.Bytes()) || !strings.Contains(stdout.String(), "CLI_UPDATE_REQUIRED") || strings.Contains(stdout.String(), "CLI_UPDATE_AVAILABLE") || !strings.Contains(stdout.String(), "SKILL_BREAKING") {
				t.Fatalf("%d %v %s %s", code, syncCalls.Load(), stdout.String(), stderr.String())
			}
			s, e := a.skills("default").Load()
			if e != nil {
				t.Fatal(e)
			}
			if scenario == "success" && s.MinRevision() != 17 || scenario == "failure" && s.Remote.FailCount != 1 {
				t.Fatal(s)
			}
			if scenario == "approval" {
				out, _ := runSkillCLI(t, a, 0, "me", "--json")
				if !strings.Contains(out, "SKILL_UPDATE_APPROVAL_REQUIRED") || syncCalls.Load() != 1 {
					t.Fatal(out)
				}
			}
			if scenario == "success" {
				out, errout := runSkillCLI(t, a, 0, "me")
				if strings.Contains(out, "CLI_UPDATE") || !strings.Contains(errout, "ttapi update") {
					t.Fatal(out, errout)
				}
			}
			out, _ := runSkillCLI(t, a, 0, "version", "--json")
			if strings.Contains(out, `"meta"`) {
				t.Fatal("leaked notices")
			}
			raw, e := os.ReadFile(filepath.Join(a.skills("default").Dir, "skill-state.json"))
			if e != nil || bytes.Contains(raw, []byte("local-access-only")) {
				t.Fatal("unsafe state")
			}
		})
	}
}

func TestNoticeDedup(t *testing.T) {
	a := App{Stderr: io.Discard}
	for range 3 {
		a.observe(client.ServerHints{Latest: "9.0.0"})
		a.collectNotices(t.Context(), "default", true)
	}
	if len(a.meta.Notices) != 1 {
		t.Fatal(a.meta)
	}
}

func TestUpdateExecutesOnlyReplacedBinary(t *testing.T) {
	content := "new binary"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cli/manifest.json" {
			fmt.Fprintf(w, `{"latest_version":"9.0.0","available":true,"binaries":{"darwin-arm64":{"url":"/cli/downloads/ttapi-darwin-arm64","sha256":"%x","size":%d}}}`, sha256.Sum256([]byte(content)), len(content))
			return
		}
		fmt.Fprint(w, content)
	}))
	defer srv.Close()
	a, _ := skillApp(t, srv.URL)
	if e := os.WriteFile(a.ExecutablePath, []byte("old"), 0755); e != nil {
		t.Fatal(e)
	}
	runs := 0
	a.ExecSyncHook = func(ctx context.Context, path string, args ...string) ([]byte, error) {
		runs++
		deadline, ok := ctx.Deadline()
		b, e := os.ReadFile(path)
		if !ok || time.Until(deadline) > 5*time.Second || path != a.ExecutablePath || !slices.Equal(args, []string{"--profile", "default", "skill", "sync", "--preserve-identity", "--json"}) || e != nil || string(b) != content {
			t.Fatal(path, args, e)
		}
		if runs == 1 {
			return []byte(`{"ok":true,"data":"synced"}`), nil
		}
		return nil, errors.New("child failed")
	}
	runSkillCLI(t, a, 0, "update", "--json")
	runSkillCLI(t, a, 0, "skill", "install", "--host", "codex", "--offline", "--json")
	runSkillCLI(t, a, 0, "update", "--check", "--json")
	runSkillCLI(t, a, 0, "update", "--no-skill-sync", "--json")
	if runs != 0 {
		t.Fatal(runs)
	}
	for _, want := range []string{"synced", "child failed"} {
		out, _ := runSkillCLI(t, a, 0, "update", "--json")
		if !strings.Contains(out, `"skill_sync"`) || !strings.Contains(out, want) || !strings.Contains(out, `"updated": true`) {
			t.Fatal(out)
		}
	}
}

func TestSkillSyncBindsOfflineInstallExplicitly(t *testing.T) {
	a, _ := skillApp(t, "")
	runSkillCLI(t, a, 0, "skill", "install", "--host", "cursor", "--offline", "--json")
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		b := strings.ReplaceAll(string(ttapiskill.SkillMD), "<TTAPI_BASE_URL>", "https://studio.example.com")
		fmt.Fprint(w, strings.Replace(b, `skill_revision: "16"`, `skill_revision: "17"`, 1))
	}))
	defer srv.Close()
	t.Setenv("TTAPI_BASE_URL", srv.URL)
	runSkillCLI(t, a, 1, "skill", "sync", "--json")
	if calls.Load() != 0 {
		t.Fatal("inherited environment bound site")
	}
	out, _ := runSkillCLI(t, a, 0, "skill", "status", "--base-url", srv.URL, "--json")
	if !strings.Contains(out, "SKILL_UPDATED") {
		t.Fatal(out)
	}
	out, _ = runSkillCLI(t, a, 0, "skill", "sync", "--base-url", srv.URL, "--json")
	if !strings.Contains(out, `"revision": 17`) {
		t.Fatal(out)
	}
	t.Setenv("TTAPI_BASE_URL", "https://ignored.invalid")
	runSkillCLI(t, a, 0, "skill", "sync", "--json")
	if calls.Load() != 3 {
		t.Fatal(calls.Load())
	}
}

func TestOfflineInstallEmitsSyncNoticeOnBusinessCall(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-TTAPI-Skill-Revision", "16")
		w.Header().Set("X-TTAPI-Skill-Min-Revision", "1")
		fmt.Fprint(w, `{"code":0,"data":{"ok":true}}`)
	}))
	defer srv.Close()

	// Step 1: offline install before login -> owner.origin is empty.
	a, _ := skillApp(t, "")
	runSkillCLI(t, a, 0, "skill", "install", "--host", "codex", "--offline", "--json")
	// Step 2: user later logs in and runs a normal command -> must get SKILL_UPDATED with action "ttapi skill sync".
	if err := a.Auth.Store.Save("default", auth.ProfileCredentials{
		BaseURL:         srv.URL,
		ClientID:        auth.DefaultClient,
		AccessToken:     "tok",
		AccessExpiresAt: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	out, _ := runSkillCLI(t, a, 0, "me", "--json")
	if !strings.Contains(out, `"code": "SKILL_UPDATED"`) || !strings.Contains(out, `"action": "ttapi skill sync"`) {
		t.Fatalf("expected unbound offline install to emit sync notice, got: %s", out)
	}
}
