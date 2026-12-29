package commands

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

const libraryPrefix = "/api/v1/cli/v1/library/"

func libraryApp(t *testing.T, reply func(*http.Request) any) *App {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer s2cli_at_test" {
			t.Error("expected OAuth GET")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": reply(r)})
	}))
	t.Cleanup(srv.Close)
	a, _, _ := newTestAppWithServer(t, srv.URL)
	return a
}

func TestLibraryReadCommands(t *testing.T) {
	a := libraryApp(t, func(r *http.Request) any {
		switch r.URL.Path {
		case libraryPrefix + "meta", libraryPrefix + "items/skill:demo":
		case libraryPrefix + "items":
			q := r.URL.Query()
			if q.Get("tab") == "ads" {
				if q.Get("badge") != "worth" || q.Get("kind") != "video" || q.Get("q") != "Run" {
					t.Error(q)
				}
			} else {
				for k, v := range map[string]string{"tab": "skills", "q": "UI + 中文", "tag": "App", "cat": "界面", "tier": "T1", "ab_only": "1", "badge": "值得装", "page": "3", "page_size": "7"} {
					if q.Get(k) != v {
						t.Errorf("%s: %v", k, q)
					}
				}
			}
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
		}
		return map[string]bool{"enabled": true}
	})
	for _, args := range [][]string{{"meta"}, {"show", "skill:demo"}, {"search", "UI + 中文", "--tag", "App", "--cat", "界面", "--tier", "T1", "--worth", "--ab", "--limit", "7", "--page", "3"}, {"search", "--tab", "ads", "--kind", "video", "--worth", "Run"}} {
		out, _ := runSkillCLI(t, a, 0, append(append([]string{"library"}, args...), "--json")...)
		if !strings.Contains(out, `"enabled": true`) {
			t.Fatal(out)
		}
	}
	out, _ := runSkillCLI(t, a, 0, "guide", "--offline", "--topic", "library")
	if !strings.Contains(out, "ttapi library fetch") {
		t.Fatal(out)
	}
}

func TestLibraryRecommend(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != libraryPrefix+"recommend" || r.Header.Get("Authorization") != "Bearer s2cli_at_test" {
			t.Error("expected authenticated recommendation POST")
		}
		var body struct {
			Idea, Tab string
			Limit     int
			Stack     []string
			Exclude   []string `json:"exclude_flags"`
			AI        bool     `json:"use_ai"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body.Idea != "Vue 项目" {
			t.Error(body)
		}
		switch calls.Add(1) {
		case 1:
			if body.Tab != "all" || body.Limit != 6 || body.AI || len(body.Stack)+len(body.Exclude) != 0 {
				t.Error(body)
			}
		case 2:
			if body.Tab != "skills" || body.Limit != 3 || !body.AI || strings.Join(body.Stack, ",") != "vue,tailwind" || strings.Join(body.Exclude, ",") != "paid-api,gpu" {
				t.Error(body)
			}
		default:
			t.Error("unexpected retry")
		}
		_, _ = fmt.Fprint(w, `{"code":0,"data":{"compare_ids":["skill:a","skill:b"]}}`)
	}))
	defer srv.Close()
	a, _, _ := newTestAppWithServer(t, srv.URL)
	for _, extra := range [][]string{nil, {"--stack", "vue, tailwind", "--tab", "skills", "--exclude-flag", "paid-api", "--exclude-flag", "gpu", "--limit", "3", "--use-ai"}} {
		out, _ := runSkillCLI(t, a, 0, append([]string{"library", "recommend", "Vue 项目", "--json"}, extra...)...)
		if !strings.Contains(out, "skill:b") {
			t.Fatal(out)
		}
	}
	if calls.Load() != 2 {
		t.Fatal(calls.Load())
	}
}

func TestLibraryExcludedListAndHelp(t *testing.T) {
	a := libraryApp(t, func(r *http.Request) any {
		if r.URL.Path != libraryPrefix+"excluded" || r.URL.RawQuery != "" {
			t.Error(r.URL)
		}
		return map[string]any{"count": 0, "items": []any{}}
	})
	out, _ := runSkillCLI(t, a, 0, "library", "excluded", "--json")
	if !strings.Contains(out, `"items": []`) {
		t.Fatal(out)
	}
	help, _ := runSkillCLI(t, a, 0, "library", "--help")
	for _, want := range []string{"library recommend", "library excluded", "--use-ai", "canvas:director"} {
		if !strings.Contains(help, want) {
			t.Errorf("missing help for %q", want)
		}
	}
}

func TestLibraryExcludedAndInvalidRequests(t *testing.T) {
	a := libraryApp(t, func(r *http.Request) any {
		if r.URL.Path != libraryPrefix+"excluded" || r.URL.Query().Get("q") != "owner/中文 + demo" {
			t.Error(r.URL)
		}
		return map[string]int{"count": 1}
	})
	out, _ := runSkillCLI(t, a, 0, "library", "excluded", "owner/中文 + demo", "--json")
	if !strings.Contains(out, `"count": 1`) {
		t.Fatal(out)
	}
	a = libraryApp(t, func(*http.Request) any { t.Error("unexpected API request"); return nil })
	for _, args := range [][]string{
		{"excluded", "one", "two"}, {"excluded", "--unknown"},
		{"recommend"}, {"recommend", "a"}, {"recommend", strings.Repeat("文", 401)},
		{"recommend", "ui", "--tab", "bad"}, {"recommend", "ui", "--limit", "11"},
		{"recommend", "ui", "--limit", "0"}, {"recommend", "ui", "--stack", "vue, "},
		{"recommend", "ui", "--exclude-flag", ""}, {"recommend", "ui", "extra"},
	} {
		runSkillCLI(t, a, 1, append([]string{"library"}, args...)...)
	}
}

func TestLibraryLocalValidation(t *testing.T) {
	a := libraryApp(t, func(*http.Request) any { t.Error("invalid command reached API"); return nil })
	for _, args := range [][]string{{"show", "skill:../bad"}, {"show", "ad:%2Fbad"}, {"install", "ad:a"}, {"install", "skill:a", "--host", "invalid"}, {"fetch", "skill:a"}, {"search", "--tab", "bad"}, {"search", "--limit", "101"}, {"search", "--page", "0"}} {
		runSkillCLI(t, a, 1, append(append([]string{"library"}, args...), "--json")...)
	}
	for _, cmd := range []string{"npx skills add a/b --skill demo;ls", "npx skills add a/b --skill demo\n", "npx skills add ../b --skill demo", "npx skills add a/b --skill --all", "npx skills add a/b --skill $DEMO", "npx skills add https://example.org/a/b --skill demo", "npx skills add a/b --skill demo -y"} {
		if libraryInstall.MatchString(cmd) {
			t.Errorf("accepted %q", cmd)
		}
	}
}

func TestLibraryInstall(t *testing.T) {
	a := libraryApp(t, func(r *http.Request) any {
		id := strings.TrimPrefix(r.URL.Path, libraryPrefix+"items/")
		cmd := "npx skills add demo-owner/project --skill demo-kit"
		switch id {
		case "skill:bad":
			cmd += " && echo bad"
		case "skill:repo-only":
			cmd = "npx skills add demo-owner/project"
		case "skill:latest":
			cmd = "npx skills@latest add demo-owner/project"
		case "skill:evil-pkg":
			cmd = "npx evil-pkg add demo-owner/project"
		}
		return map[string]any{"item": map[string]string{"id": id}, "handoff": map[string]string{"ref_id": id, "upstream_install": cmd, "zero_install_prompt": "零安装提示词"}}
	})
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	file := filepath.Join(dir, "prompt.txt")
	runSkillCLI(t, a, 1, "library", "install", "skill:bad", "--dry-run", "--json")
	runSkillCLI(t, a, 1, "library", "install", "skill:evil-pkg", "--dry-run", "--json")
	out, _ := runSkillCLI(t, a, 0, "library", "install", "skill:repo-only", "--dry-run", "--json")
	if !strings.Contains(out, `"command": "npx skills add demo-owner/project"`) {
		t.Fatal(out)
	}
	out, _ = runSkillCLI(t, a, 0, "library", "install", "skill:latest", "--host", "cursor", "--dry-run", "--json")
	if !strings.Contains(out, `"command": "npx skills@latest add demo-owner/project --agent cursor"`) {
		t.Fatal(out)
	}
	out, _ = runSkillCLI(t, a, 0, "library", "install", "skill:bad", "--zero-prompt")
	if out != "零安装提示词\n" {
		t.Fatal(out)
	}
	runSkillCLI(t, a, 0, "library", "install", "skill:demo", "--zero-prompt", "--out", file, "--dry-run", "--json")
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("dry run wrote a file")
	}
	runSkillCLI(t, a, 0, "library", "install", "skill:demo", "--zero-prompt", "--out", file, "--json")
	if b, err := os.ReadFile(file); err != nil || string(b) != "零安装提示词" {
		t.Fatal(err, string(b))
	}
	runSkillCLI(t, a, 1, "library", "install", "skill:demo", "--zero-prompt", "--out", file, "--json")
	out, _ = runSkillCLI(t, a, 0, "library", "install", "skill:demo", "--host", "claude", "--dry-run", "--json")
	if !strings.Contains(out, "npx skills add demo-owner/project --skill demo-kit --agent claude-code") {
		t.Fatal(out)
	}
	if runtime.GOOS == "windows" {
		return
	}
	// Stand-in for npx: record argv only, with an isolated PATH and no network.
	t.Setenv("ARG_FILE", filepath.Join(dir, "argv"))
	if err := os.WriteFile(filepath.Join(dir, "npx"), []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$ARG_FILE\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	runSkillCLI(t, a, 0, "library", "install", "skill:demo", "--host", "codex", "--json")
	if b, err := os.ReadFile(os.Getenv("ARG_FILE")); err != nil || string(b) != "skills\nadd\ndemo-owner/project\n--skill\ndemo-kit\n--agent\ncodex\n" {
		t.Fatal(err, string(b))
	}
}

func TestLibraryFetch(t *testing.T) {
	var videos, images atomic.Int32
	media := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("media request carried credentials")
		}
		switch r.URL.Path {
		case "/media/a.jpg":
			images.Add(1)
		case "/media/a.mp4":
			videos.Add(1)
		case "/media/redirect.jpg":
			http.Redirect(w, r, "/media/a.jpg", 302)
			return
		default:
			t.Error(r.URL.Path)
		}
		fmt.Fprint(w, "reference")
	}))
	defer media.Close()
	base := media.URL + "/media"
	a := libraryApp(t, func(r *http.Request) any {
		id := strings.TrimPrefix(r.URL.Path, libraryPrefix+"items/")
		thumb := base + "/a.jpg"
		switch id {
		case "ad:redirect":
			thumb = base + "/redirect.jpg"
		case "ad:external":
			thumb = "https://example.org/media/x.jpg"
		case "ad:escape":
			thumb = base + "/%2e%2e/a.jpg"
		}
		return map[string]any{"media_base_url": base, "content_markdown": "# Report", "handoff": map[string]string{"ref_id": id}, "item": map[string]any{"id": id, "media_urls": map[string]any{"thumb": thumb, "video": base + "/a.mp4", "slides": []string{thumb}}}}
	})
	a.HTTPClient = media.Client()
	for _, id := range []string{"ad:redirect", "ad:external", "ad:escape"} {
		dir := t.TempDir()
		runSkillCLI(t, a, 1, "library", "fetch", id, "--out", dir, "--json")
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Fatal(entries, err)
		}
	}
	if images.Load() != 0 {
		t.Fatal("followed redirect")
	}
	dir := t.TempDir()
	runSkillCLI(t, a, 0, "library", "fetch", "ad:demo", "--out", dir, "--json")
	for name, want := range map[string]string{"meta.json": "ad:demo", "report.md": "# Report", "thumb.jpg": "reference"} {
		if b, err := os.ReadFile(filepath.Join(dir, name)); err != nil || !strings.Contains(string(b), want) {
			t.Fatal(name, err, string(b))
		}
	}
	if videos.Load() != 0 || images.Load() != 1 {
		t.Fatal("unexpected media requests")
	}
	runSkillCLI(t, a, 0, "library", "fetch", "ad:demo", "--out", t.TempDir(), "--include-video", "--json")
	if videos.Load() != 1 {
		t.Fatal("video missing")
	}
	other := t.TempDir()
	if err := os.Symlink(filepath.Join(dir, "report.md"), filepath.Join(other, "meta.json")); err == nil {
		runSkillCLI(t, a, 1, "library", "fetch", "ad:demo", "--out", other, "--json")
		if b, _ := os.ReadFile(filepath.Join(dir, "report.md")); string(b) != "# Report" {
			t.Fatal("followed symlink")
		}
	}
}

func TestLibraryMediaOrigin(t *testing.T) {
	base := "https://cdn.example.org/media"
	for _, raw := range []string{base + "/ok.jpg", "http://cdn.example.org/media/x.jpg", "https://cdn.example.org:8443/media/x.jpg", "https://cdn.example.org.evil.invalid/media/x.jpg", base + "/../x.jpg", base + "/%252e%252e/x.jpg", base + "/a%2fb.jpg", base + "-other/x.jpg", "https://user@cdn.example.org/media/x.jpg"} {
		u, err := url.Parse(raw)
		if err != nil || libraryMediaAllowed(base, u, false) != (raw == base+"/ok.jpg") {
			t.Error(raw, err)
		}
	}
	for _, host := range []string{"https://127.0.0.1", "http://127.0.0.1:8000", "https://169.254.169.254", "https://localhost"} {
		u, _ := url.Parse(host + "/x.jpg")
		if libraryMediaAllowed(host, u, false) {
			t.Error(host)
		}
	}
}
