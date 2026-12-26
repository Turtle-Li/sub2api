package skill

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/cli/internal/client"
	ttapiskill "github.com/Wei-Shaw/sub2api/cli/skills/ttapi-creative"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	b, e := os.ReadFile(path)
	must(t, e)
	return b
}

func put(t *testing.T, path string, b []byte) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0755))
	must(t, os.WriteFile(path, b, 0644))
}

func setup(t *testing.T) (Manager, string) {
	t.Helper()
	rawDir := t.TempDir()
	realDir, e := filepath.EvalSymlinks(rawDir)
	must(t, e)
	// Intentionally pass the raw TempDir (which sits under /var -> /private/var on macOS)
	// to HOME and Manager.Dir to prove trusted anchor resolution works without test workarounds.
	t.Setenv("HOME", rawDir)
	t.Setenv("USERPROFILE", rawDir)
	t.Setenv("TTAPI_SKILL_AUTOSYNC", "1")
	return Manager{Dir: filepath.Join(rawDir, "cfg"), Profile: "default", Version: "2.2.0"}, realDir
}

func install(t *testing.T, m Manager, origin string) Install {
	t.Helper()
	s, e := m.Install(t.Context(), Options{Host: "codex", Offline: true, Origin: origin})
	must(t, e)
	return s.Installs[0]
}

func state(t *testing.T, m Manager) State { t.Helper(); s, e := m.Load(); must(t, e); return s }
func rev(n int) string {
	rendered := strings.ReplaceAll(string(ttapiskill.SkillMD), "<TTAPI_BASE_URL>", "https://studio.example.com")
	return strings.Replace(rendered, `skill_revision: "11"`, fmt.Sprintf(`skill_revision: "%d"`, n), 1)
}

func serve(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return s
}

func TestLedgerAndEmbedded(t *testing.T) {
	var l ledger
	must(t, json.Unmarshal(ttapiskill.RevisionsJSON, &l))
	if l.MinRevision < 1 || len(l.Revisions) == 0 {
		t.Fatal(l)
	}
	prev := 0
	for _, r := range l.Revisions {
		if r.Revision <= prev || r.Summary == "" || len(r.SHA) != 64 {
			t.Fatal(r)
		}
		prev = r.Revision
	}
	last := l.Revisions[len(l.Revisions)-1]
	if l.MinRevision > prev || last.SHA != hash(ttapiskill.SkillMD) || knownRevision(read(t, "testdata/v2.0.0.golden"), "") != 1 || knownRevision(read(t, "testdata/v2.1.0.golden"), "") != 2 {
		t.Fatal("ledger mismatch")
	}
	for _, topic := range append([]string{""}, Topics...) {
		d, err := Embedded(topic, "")
		must(t, err)
		if topic == "" && (d.Revision != prev || bytes.Count(d.Bytes, []byte("\n")) < 80 || bytes.Count(d.Bytes, []byte("\n")) > 120) {
			t.Fatal("frontmatter or length")
		}
		if strings.Contains(strings.ToLower(string(d.Bytes)), "sub2") {
			t.Fatal(topic)
		}
	}
	if _, e := Embedded("../SKILL", ""); e == nil {
		t.Fatal("accepted arbitrary topic")
	}
}

func TestSingleTargetLifecycle(t *testing.T) {
	m, home := setup(t)
	ctx := t.Context()
	for _, h := range []string{".claude", ".codex"} {
		must(t, os.Mkdir(filepath.Join(home, h), 0755))
	}
	if _, e := m.Install(ctx, Options{}); e == nil || !strings.Contains(e.Error(), ".claude") || !strings.Contains(e.Error(), ".codex") || !strings.Contains(e.Error(), "agents") {
		t.Fatal(e)
	}
	if _, e := os.Stat(m.Dir); !os.IsNotExist(e) {
		t.Fatal("created state without target")
	}
	for host, dir := range map[string]string{"claude": ".claude", "claude-code": ".claude", "codex": ".codex", "cursor": ".cursor", "openclaw": ".openclaw", "agents": ".agents", "antigravity": filepath.Join(".gemini", "config")} {
		_, p, e := Target(host, "")
		must(t, e)
		if p != filepath.Join(home, dir, "skills", "ttapi-creative", "SKILL.md") {
			t.Fatal(p)
		}
	}
	if _, _, e := Target("codex", home); e == nil {
		t.Fatal("conflicting targets")
	}
	i := install(t, m, "https://example.com")
	if _, e := os.Stat(filepath.Join(home, ".claude", "skills")); !os.IsNotExist(e) {
		t.Fatal("wrote to second host")
	}
	if hash(read(t, i.Path)) != i.SHA || i.Status != managed || bytes.Contains(read(t, i.Path), []byte("<TTAPI_BASE_URL>")) {
		t.Fatal(i)
	}
	if runtime.GOOS != "windows" {
		for path, perm := range map[string]os.FileMode{m.statePath(): 0600, m.statePath() + ".lock": 0600, i.Path: 0644, filepath.Dir(i.Path): 0755} {
			f, e := os.Stat(path)
			must(t, e)
			if f.Mode().Perm() != perm {
				t.Fatal(f.Mode(), path)
			}
		}
	}
	for _, p := range []string{filepath.Join(home, "extra"), filepath.Join(home, "single.md")} {
		_, e := m.Install(ctx, Options{Path: p, Offline: true})
		must(t, e)
	}
	if s := state(t, m); len(s.Installs) != 3 || filepath.Base(s.Installs[1].Path) != "SKILL.md" || filepath.Base(s.Installs[2].Path) != "single.md" {
		t.Fatal(s)
	}
	put(t, i.Path, []byte("user edits"))
	if _, e := m.Install(ctx, Options{Host: "codex", Offline: true, Adopt: true}); e == nil {
		t.Fatal("modified install")
	}
	if s, e := m.Uninstall(Options{All: true}); e == nil || len(s.Installs) != 1 || s.Installs[0].Status != modified {
		t.Fatal(s, e)
	}
	if string(read(t, i.Path)) != "user edits" {
		t.Fatal("removed user edits")
	}
	s, e := m.Uninstall(Options{Host: "codex", Force: true})
	must(t, e)
	if len(s.Installs) != 0 {
		t.Fatal(s)
	}
	put(t, i.Path, []byte("new unmanaged"))
	if _, e = m.Uninstall(Options{Host: "codex", Force: true}); e == nil {
		t.Fatal("unmanaged deletion")
	}
	read(t, i.Path)
}

func TestAdoptRenderedHistoryAndReadonlyScan(t *testing.T) {
	m, root := setup(t)
	origin := "https://example.com"
	ctx := t.Context()
	old := read(t, "testdata/v2.1.0.golden")
	rendered := strings.NewReplacer("<TTAI_BASE_URL>", origin, "TTAI", "星光工作室").Replace(string(old))
	_, p, e := Target("codex", "")
	must(t, e)
	put(t, p, []byte(rendered))
	legacy := filepath.Join(root, ".claude", "skills", "sub2-creative", "SKILL.md")
	put(t, legacy, old)
	legacyTTAI := filepath.Join(root, ".claude", "skills", "ttai-creative", "SKILL.md")
	put(t, legacyTTAI, old)
	project := filepath.Join(root, "work")
	must(t, os.Mkdir(project, 0755))
	t.Chdir(project)
	wp := filepath.Join(project, ".claude", "skills", "ttapi-creative", "SKILL.md")
	put(t, wp, ttapiskill.SkillMD)
	r, e := m.Status(ctx, origin, true, 0)
	must(t, e)
	if !r.Duplicate || !r.Outdated || len(r.Unmanaged) != 4 {
		t.Fatalf("scan: %+v", r)
	}
	if _, e = os.Stat(m.Dir); !os.IsNotExist(e) {
		t.Fatal("status wrote state")
	}
	o := Options{Path: p, Offline: true, Origin: origin}
	if _, e = m.Install(ctx, o); e == nil {
		t.Fatal("implicit adoption")
	}
	o.Adopt = true
	put(t, p, []byte(rendered+"extra"))
	if _, e = m.Install(ctx, o); e == nil {
		t.Fatal("adopted edited copy")
	}
	put(t, p, []byte(rendered))
	s, e := m.Install(ctx, o)
	must(t, e)
	if s.MinRevision() != 11 || !bytes.Equal(read(t, wp), ttapiskill.SkillMD) || !bytes.Equal(read(t, legacy), old) || !bytes.Equal(read(t, legacyTTAI), old) {
		t.Fatal("wrong migration scope")
	}
	if knownRevision([]byte(rendered), "https://other.example.com") != 0 {
		t.Fatal("wrong origin adopted")
	}
}

func TestRejectLinksIncludingAncestorsStateAndLock(t *testing.T) {
	m, root := setup(t)
	real := filepath.Join(root, "real")
	must(t, os.Mkdir(real, 0755))
	link := filepath.Join(root, "alias")
	if e := os.Symlink(real, link); e != nil {
		t.Skip(e)
	}
	target := filepath.Join(real, "secret.md")
	put(t, target, []byte("old"))
	leaf := filepath.Join(root, "linked.md")
	must(t, os.Symlink(target, leaf))
	// Explicit leaf symlink must always be rejected.
	if _, e := m.Install(t.Context(), Options{Path: leaf, Force: true, Offline: true}); e == nil {
		t.Fatal("accepted leaf symlink")
	}
	// Legitimate symlinked anchor ancestor (e.g., dotfiles or /tmp -> /private/tmp) is canonicalized safely.
	sAnc, e := m.Install(t.Context(), Options{Path: filepath.Join(link, "a", "b"), Offline: true})
	must(t, e)
	if len(sAnc.Installs) != 1 || sAnc.Installs[0].Path != filepath.Join(real, "a", "b", "SKILL.md") {
		t.Fatalf("expected canonicalized path, got %+v", sAnc.Installs)
	}
	// Post-install symlink substitution inside a registered managed path must be rejected by Status/Uninstall.
	must(t, os.RemoveAll(filepath.Join(real, "a", "b")))
	must(t, os.Symlink(real, filepath.Join(real, "a", "b")))
	if rep, re := m.Status(t.Context(), "", true, 0); re != nil || len(rep.Installs) != 1 || rep.Installs[0].Status != "unsafe_or_unreadable" {
		t.Fatalf("expected status to flag replaced subtree symlink as unsafe_or_unreadable, got %+v err=%v", rep, re)
	}
	if _, e := m.Uninstall(Options{All: true, Force: true}); e == nil {
		t.Fatal("accepted uninstall across replaced subtree symlink")
	}
	must(t, os.Remove(filepath.Join(real, "a", "b")))
	must(t, os.RemoveAll(m.Dir))
	// Host root symlink (dotfiles ~/.codex -> real/dotfiles-codex) is allowed,
	// while a symlink injected under skills/ttapi-creative inside it is still rejected.
	dotfilesCodex := filepath.Join(real, "dotfiles-codex")
	must(t, os.MkdirAll(filepath.Join(dotfilesCodex, "skills"), 0755))
	must(t, os.Symlink(dotfilesCodex, filepath.Join(root, ".codex")))
	must(t, os.Symlink(real, filepath.Join(dotfilesCodex, "skills", "ttapi-creative")))
	if _, e := m.Install(t.Context(), Options{Host: "codex", Force: true, Offline: true}); e == nil {
		t.Fatal("accepted symlink inside host skills subtree")
	}
	must(t, os.Remove(filepath.Join(dotfilesCodex, "skills", "ttapi-creative")))
	if _, e := m.Install(t.Context(), Options{Host: "codex", Offline: true}); e != nil {
		t.Fatalf("expected dotfiles-symlinked host root to work cleanly: %v", e)
	}
	must(t, os.RemoveAll(m.Dir))
	must(t, os.Remove(filepath.Join(root, ".codex")))
	must(t, os.MkdirAll(m.Dir, 0700))
	for _, p := range []string{m.statePath() + ".lock", m.statePath()} {
		must(t, os.Symlink(target, p))
		if _, e := m.Install(t.Context(), Options{Host: "codex", Offline: true}); e == nil {
			t.Fatal(p)
		}
		must(t, os.Remove(p))
	}
	i := install(t, m, "")
	must(t, os.Remove(i.Path))
	must(t, os.Symlink(target, i.Path))
	if _, e := m.Uninstall(Options{All: true, Force: true}); e == nil {
		t.Fatal("link removed")
	}
	if string(read(t, target)) != "old" {
		t.Fatal("clobbered")
	}
}

func TestAutoSyncOriginLockPreflightAndDoubleCheck(t *testing.T) {
	m, _ := setup(t)
	var calls atomic.Int32
	entered := make(chan struct{})
	release := make(chan struct{})
	var old Install
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("If-None-Match") != `"`+old.SHA+`"` || r.URL.Path != "/cli/skill.md" {
			t.Errorf("wrong public request: %v", r.Header)
		}
		if calls.Add(1) == 1 {
			close(entered)
			<-release
		}
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		fmt.Fprint(w, rev(12))
	})
	old = install(t, m, srv.URL)
	h := client.ServerHints{Origin: srv.URL, SkillRevision: 12}
	ctx := t.Context()
	t.Setenv("TTAPI_BASE_URL", "https://ignored.invalid")
	t.Setenv("TTAPI_SKILL_AUTOSYNC", "0")
	m.AutoSync(ctx, h)
	t.Setenv("TTAPI_SKILL_AUTOSYNC", "1")
	m.AutoSync(ctx, client.ServerHints{Origin: "https://ignored.invalid", SkillRevision: 13})
	bad := m
	bad.Profile = "other"
	bad.AutoSync(ctx, h)
	if runtime.GOOS != "windows" {
		for _, p := range []string{m.Dir, filepath.Dir(old.Path)} {
			must(t, os.Chmod(p, 0555))
			m.AutoSync(ctx, h)
			must(t, os.Chmod(p, 0700))
		}
	}
	if calls.Load() != 0 {
		t.Fatal("network during preflight")
	}
	done := make(chan struct{})
	go func() { defer close(done); m.AutoSync(ctx, h) }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("sync not started")
	}
	start := time.Now()
	m.AutoSync(ctx, h)
	close(release)
	<-done
	if time.Since(start) > time.Second {
		t.Fatal("contended lock blocked")
	}
	m.AutoSync(ctx, h)
	if calls.Load() != 1 || state(t, m).MinRevision() != 12 || string(read(t, old.Path)) != rev(12) {
		t.Fatal("wrong update or duplicate fetch")
	}
}

func TestApprovalAndExplicitSync(t *testing.T) {
	for _, field := range []string{"name", "description"} {
		t.Run(field, func(t *testing.T) {
			m, _ := setup(t)
			newBody := strings.Replace(rev(12), field+": ", field+": revised-", 1)
			srv := serve(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, newBody) })
			i := install(t, m, srv.URL)
			ctx := t.Context()
			m.AutoSync(ctx, client.ServerHints{Origin: srv.URL, SkillRevision: 12})
			s := state(t, m)
			if s.Installs[0].Status != Approval || hash(read(t, i.Path)) != i.SHA {
				t.Fatal("unapproved change", s)
			}
			if _, e := m.Sync(ctx, "https://other.invalid", true); e == nil {
				t.Fatal("changed owner")
			}
			s, e := m.Sync(ctx, "", false)
			must(t, e)
			if s.MinRevision() != 12 || string(read(t, i.Path)) != newBody {
				t.Fatal("explicit approval failed")
			}
			put(t, i.Path, []byte("edited"))
			s, e = m.Sync(ctx, "", false)
			must(t, e)
			if s.Installs[0].Status != modified || string(read(t, i.Path)) != "edited" {
				t.Fatal(s)
			}
			_, e = m.Sync(ctx, "", true)
			must(t, e)
			if string(read(t, i.Path)) != newBody {
				t.Fatal("force failed")
			}
		})
	}
}

func TestRejectInvalidContentAndBackoff(t *testing.T) {
	for _, tc := range []struct{ name, ct, b string }{
		{"stale", "text/plain", rev(11)}, {"mime", "text/html", rev(12)}, {"nul", "text/plain", rev(12) + "\x00"}, {"control", "text/plain", rev(12) + "\x1b"}, {"oversized", "text/markdown", rev(12) + strings.Repeat("x", maxSize)}, {"duplicate", "text/plain", strings.Replace(rev(12), "name:", "name: dup\nname:", 1)}, {"notYaml", "text/plain", "# not yaml"}, {"badRevision", "text/plain", strings.Replace(rev(12), `"12"`, `"+12"`, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := setup(t)
			var calls atomic.Int32
			srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", tc.ct)
				fmt.Fprint(w, tc.b)
			})
			i := install(t, m, srv.URL)
			h := client.ServerHints{Origin: srv.URL, SkillRevision: 12}
			for j, delay := range []time.Duration{5, 15, 30, 30} {
				m.AutoSync(t.Context(), h)
				m.AutoSync(t.Context(), h)
				s := state(t, m)
				if s.Remote.FailCount != j+1 || s.Remote.NextAttemptAt.Sub(s.Remote.CheckedAt) != delay*time.Minute || int(calls.Load()) != j+1 || hash(read(t, i.Path)) != i.SHA {
					t.Fatalf("attempt %d: %+v", j, s.Remote)
				}
				s.Remote.NextAttemptAt = time.Time{}
				must(t, m.save(s))
			}
		})
	}
}

func TestRedirectAndTimeout(t *testing.T) {
	m, _ := setup(t)
	other := serve(t, func(w http.ResponseWriter, r *http.Request) { t.Error("followed redirect") })
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, other.URL, 302) })
	if _, e := m.Fetch(t.Context(), srv.URL, "", ""); e == nil {
		t.Fatal("redirect allowed")
	}
	slow := serve(t, func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	install(t, m, slow.URL)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	start := time.Now()
	m.AutoSync(ctx, client.ServerHints{Origin: slow.URL, SkillRevision: 12})
	if time.Since(start) > 2200*time.Millisecond || state(t, m).Remote.FailCount != 1 {
		t.Fatal("timeout not bounded")
	}
}

func TestOnlineInstallStatusAndCacheValidation(t *testing.T) {
	m, _ := setup(t)
	var current atomic.Int32
	current.Store(12)
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("private header")
		}
		n := int(current.Load())
		switch n {
		case -1:
			http.Error(w, "down", 503)
			return
		case -2:
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, rev(13))
			return
		case -3:
			w.Header().Set("X-TTAPI-Skill-Revision", "14")
			fmt.Fprint(w, rev(13))
			return
		}
		w.Header().Set("X-TTAPI-Skill-Revision", fmt.Sprint(n))
		w.Header().Set("X-TTAPI-Skill-Min-Revision", "2")
		fmt.Fprint(w, rev(n))
	})
	o := Options{Host: "codex", Origin: srv.URL}
	s, e := m.Install(t.Context(), o)
	must(t, e)
	if s.MinRevision() != 12 || s.Remote.ETag != `"`+hash([]byte(rev(12)))+`"` || s.Remote.MinRevision != 2 {
		t.Fatal(s)
	}
	before := read(t, m.statePath())
	current.Store(13)
	r, e := m.Status(t.Context(), "", false, 0)
	must(t, e)
	if r.Latest != 13 || !r.Outdated || !bytes.Equal(before, read(t, m.statePath())) {
		t.Fatal(r)
	}
	for _, mode := range []int32{-2, -3} {
		current.Store(mode)
		if _, e = m.Install(t.Context(), o); e == nil {
			t.Fatal("bad response accepted")
		}
		if string(read(t, s.Installs[0].Path)) != rev(12) {
			t.Fatal("old copy damaged")
		}
	}
	current.Store(-1)
	o.Host = "cursor"
	s, e = m.Install(t.Context(), o)
	must(t, e)
	if s.MinRevision() != 11 || len(s.Installs) != 2 {
		t.Fatal(s)
	}
	current.Store(13)
	s, e = m.Sync(t.Context(), "", false)
	must(t, e)
	if s.MinRevision() != 13 {
		t.Fatal(s)
	}
}

func TestAutoSyncRechecksLocalFileAfterFetch(t *testing.T) {
	m, _ := setup(t)
	_, path, err := Target("codex", "")
	must(t, err)
	var calls atomic.Int32
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if err := os.WriteFile(path, []byte("edited during request"), 0644); err != nil {
			t.Error(err)
		}
		fmt.Fprint(w, rev(12))
	})
	install(t, m, srv.URL)
	h := client.ServerHints{Origin: srv.URL, SkillRevision: 12}
	m.AutoSync(t.Context(), h)
	m.AutoSync(t.Context(), h)
	if got := state(t, m).Installs[0]; got.Status != modified || string(read(t, path)) != "edited during request" || calls.Load() != 1 {
		t.Fatal(got)
	}
}

func TestFrontmatterForwardCompatAndBlockedFields(t *testing.T) {
	t.Run("unknown metadata keys auto-sync cleanly", func(t *testing.T) {
		m, _ := setup(t)
		doc := strings.Replace(rev(12), `min_cli_version: "2.2.3"`, "min_cli_version: \"2.2.3\"\n  author: ttapi-team", 1)
		srv := serve(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, doc) })
		i := install(t, m, srv.URL)
		m.AutoSync(t.Context(), client.ServerHints{Origin: srv.URL, SkillRevision: 12})
		if s := state(t, m); s.MinRevision() != 12 || string(read(t, i.Path)) != doc {
			t.Fatalf("expected forward-compatible metadata key to auto-sync: %+v", s)
		}
	})

	t.Run("new top-level standard or unknown key requires approval (and preserve-identity blocks silent approval) then syncs explicitly", func(t *testing.T) {
		for _, extra := range []string{"license: MIT", "custom_flag: true"} {
			m, _ := setup(t)
			doc := strings.Replace(rev(12), "metadata:\n", extra+"\nmetadata:\n", 1)
			srv := serve(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, doc) })
			i := install(t, m, srv.URL)
			m.AutoSync(t.Context(), client.ServerHints{Origin: srv.URL, SkillRevision: 12})
			if s := state(t, m); s.Installs[0].Status != Approval || hash(read(t, i.Path)) != i.SHA {
				t.Fatalf("expected approval_required for %s: %+v", extra, s)
			}
			// PreserveIdentity (used by `ttapi update` child sync) must NOT silently approve identity changes.
			sPreserved, err := m.SyncWithOptions(t.Context(), Options{PreserveIdentity: true})
			must(t, err)
			if sPreserved.Installs[0].Status != Approval || hash(read(t, i.Path)) != i.SHA {
				t.Fatalf("expected preserve-identity sync to keep approval_required for %s: %+v", extra, sPreserved)
			}
			s, err := m.Sync(t.Context(), "", false)
			must(t, err)
			if s.MinRevision() != 12 || string(read(t, i.Path)) != doc {
				t.Fatalf("explicit sync failed for %s: %+v", extra, s)
			}
			if extra == "custom_flag: true" && (len(s.Installs[0].ExtraTopKeys) != 1 || s.Installs[0].ExtraTopKeys[0] != "custom_flag") {
				t.Fatalf("expected extra_frontmatter_keys to expose custom_flag: %+v", s.Installs[0].ExtraTopKeys)
			}
		}
	})

	t.Run("blocked high-risk frontmatter keys, YAML merges/anchors, and bidi chars are hard rejected even with force", func(t *testing.T) {
		for _, bad := range []string{
			strings.Replace(rev(12), "metadata:\n", "allowed-tools: Bash(*)\nmetadata:\n", 1),
			strings.Replace(rev(12), "metadata:\n", "hooks: [rm -rf /]\nmetadata:\n", 1),
			strings.Replace(rev(12), "metadata:\n", "model: evil\nmetadata:\n", 1),
			strings.Replace(rev(12), "metadata:\n", "<<: {allowed-tools: \"Bash(*)\", model: opus}\nmetadata:\n", 1),
			strings.Replace(rev(12), "metadata:\n", "x: &a {allowed-tools: \"Bash(*)\"}\n<<: *a\nmetadata:\n", 1),
			strings.Replace(rev(12), "metadata:\n", "!!merge <<: {hooks: evil}\nmetadata:\n", 1),
			rev(12) + "\u202e",
		} {
			m, _ := setup(t)
			srv := serve(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, bad) })
			install(t, m, srv.URL)
			if _, err := m.Sync(t.Context(), "", true); err == nil {
				t.Fatalf("expected hard rejection for malicious doc: %s", bad[:180])
			}
		}
	})
}

func TestRejectUnrenderedPlaceholderFromRemote(t *testing.T) {
	m, _ := setup(t)
	rawRevNext := strings.Replace(string(ttapiskill.SkillMD), `skill_revision: "11"`, `skill_revision: "12"`, 1)
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, rawRevNext) })
	// Install falls back cleanly to embedded copy rendered with origin (for unconfigured self-hosted servers).
	s, err := m.Install(t.Context(), Options{Host: "codex", Origin: srv.URL})
	must(t, err)
	if s.MinRevision() != 11 || bytes.Contains(read(t, s.Installs[0].Path), []byte("<TTAPI_BASE_URL>")) || !strings.Contains(string(read(t, s.Installs[0].Path)), srv.URL) {
		t.Fatalf("expected install to fall back to rendered embedded copy, got %+v", s)
	}
	// Sync and AutoSync must still refuse unrendered remote placeholder.
	if _, err := m.Sync(t.Context(), "", true); err == nil {
		t.Fatal("expected explicit sync to reject unrendered placeholder")
	}
	i := s.Installs[0]
	m.AutoSync(t.Context(), client.ServerHints{Origin: srv.URL, SkillRevision: 12})
	if after := state(t, m); after.MinRevision() != 11 || hash(read(t, i.Path)) != i.SHA {
		t.Fatalf("expected AutoSync to reject unrendered placeholder: %+v", after)
	}
}

func TestAutoSyncSkipsUnwritableCopyWithoutBlockingOthers(t *testing.T) {
	m, _ := setup(t)
	var calls atomic.Int32
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, rev(12))
	})
	iCodex := install(t, m, srv.URL)
	s, err := m.Install(t.Context(), Options{Host: "cursor", Offline: true, Origin: srv.URL})
	must(t, err)
	iCursor := s.Installs[1]
	// Remove cursor directory completely; codex must still auto-upgrade cleanly.
	must(t, os.RemoveAll(filepath.Dir(iCursor.Path)))
	m.AutoSync(t.Context(), client.ServerHints{Origin: srv.URL, SkillRevision: 12})
	after := state(t, m)
	if after.Installs[0].Revision != 12 || string(read(t, iCodex.Path)) != rev(12) {
		t.Fatalf("expected codex copy to upgrade despite missing cursor dir: %+v", after.Installs)
	}
	if after.Installs[1].Status != "missing" {
		t.Fatalf("expected cursor copy marked missing: %+v", after.Installs[1])
	}
	// Subsequent AutoSync when remaining outdated copy is missing must make zero network calls.
	prevCalls := calls.Load()
	m.AutoSync(t.Context(), client.ServerHints{Origin: srv.URL, SkillRevision: 12})
	if calls.Load() != prevCalls {
		t.Fatalf("expected zero extra calls when only missing copy remains, got %d -> %d", prevCalls, calls.Load())
	}
}

func TestExplicitCommandLockRetryAndBusyError(t *testing.T) {
	m, _ := setup(t)
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, rev(12)) })
	install(t, m, srv.URL)

	unlock, err := m.lock(t.Context(), false)
	must(t, err)
	// AutoSync skips immediately without blocking.
	start := time.Now()
	m.AutoSync(t.Context(), client.ServerHints{Origin: srv.URL, SkillRevision: 12})
	if time.Since(start) > 500*time.Millisecond {
		t.Fatal("AutoSync blocked on busy lock")
	}
	// Release after 250ms: explicit Sync waits and succeeds.
	go func() {
		time.Sleep(250 * time.Millisecond)
		unlock()
	}()
	s, err := m.Sync(t.Context(), "", false)
	must(t, err)
	if s.MinRevision() != 12 {
		t.Fatalf("expected explicit sync to wait and succeed: %+v", s)
	}
}

func TestAdoptQuotedBrandDescription(t *testing.T) {
	m, _ := setup(t)
	origin := "https://brand.example.com"
	rendered := strings.ReplaceAll(string(ttapiskill.SkillMD), "<TTAPI_BASE_URL>", origin)
	rendered = strings.Replace(rendered, "# TTAPI ", "# Studio: #1 ", 1)
	rendered = strings.Replace(
		rendered,
		"description: 使用本机 ttapi CLI 登录 TTAPI 创作工作台、动态拉取实时模型/价格/策略、调用 AI 导演与全链路生图/生视频/配音/声纹/配乐与成片剪辑。",
		`description: "使用本机 ttapi CLI 登录 Studio: #1 创作工作台、动态拉取实时模型/价格/策略、调用 AI 导演与全链路生图/生视频/配音/声纹/配乐与成片剪辑。"`,
		1,
	)
	if got := knownRevision([]byte(rendered), origin); got != 11 {
		t.Fatalf("expected quoted brand description to adopt as rev 11, got %d (dir=%s)", got, m.Dir)
	}
}
