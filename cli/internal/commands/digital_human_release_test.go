package commands

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDigitalHumanLegacyAliases(t *testing.T) {
	for alias, id := range map[string]string{
		"dh-latentsync-lite":   "echo",
		"dh-infinitetalk-fast": "pulse",
		"dh-infinitetalk-pro":  "aura",
		"dh-nova":              "nova",
		"dh-aria":              "aria",
	} {
		if canonicalDigitalHumanModel(alias) != id || legacyVideoLimits(alias) != legacyVideoLimits(id) {
			t.Errorf("legacy model must resolve to %s with identical limits", id)
		}
	}
	for _, id := range []string{"pulse-plus", "tts-echo", "nova-voice", "muse-video"} {
		if isDigitalHumanCLIModel(id) || canonicalDigitalHumanModel(id) != id {
			t.Errorf("unexpected digital human match: %s", id)
		}
	}
}

func TestDigitalHumanOfflineVideoLimits(t *testing.T) {
	for _, id := range []string{"echo", "pulse", "aura", "nova", "aria"} {
		lim := legacyVideoLimits(id)
		if id == "nova" && (lim.images != 1 || lim.audios != 1 || lim.videos != 0 || !lim.promptOptional) {
			t.Fatalf("unexpected portrait-only limits for %s: %+v", id, lim)
		}
		if id == "aria" && (lim.images != 1 || lim.audios != 1 || lim.videos != 1 || !lim.promptOptional) {
			t.Fatalf("unexpected portrait/animated-video limits for %s: %+v", id, lim)
		}
		if lim.minSeconds != 5 || lim.maxSeconds != 180 || lim.requireSeconds {
			t.Fatalf("unexpected offline limits for %s: %+v", id, lim)
		}
	}
}

func TestVersionGuardRejectsUnknownBaseline(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	if _, err := os.Stat(filepath.Join(root, ".git")); os.IsNotExist(err) {
		t.Skip("requires Git checkout")
	}
	cmd := exec.Command("bash", "cli/check-version-bump.sh", "invalid-cli-baseline-do-not-create")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "missing CLI baseline") {
		t.Fatalf("expected invalid baseline failure, got %v: %s", err, out)
	}
}

// Use an isolated Git index backed by the current checkout's read-only objects.
// No temporary commits, remotes or repository worktrees are required.
func TestVersionGuardDetectsUntrackedAndReleaseOnlyEdits(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, ".git")); os.IsNotExist(err) {
		t.Skip("requires Git checkout")
	}
	gitDirCmd := exec.Command("git", "rev-parse", "--absolute-git-dir")
	gitDirCmd.Dir = root
	gitDir, err := gitDirCmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	env := append(os.Environ(), "GIT_DIR="+strings.TrimSpace(string(gitDir)), "GIT_INDEX_FILE="+filepath.Join(t.TempDir(), "index"), "GIT_WORK_TREE="+work, "GIT_OPTIONAL_LOCKS=0")
	run := func(input string, argv ...string) (string, error) {
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Dir, cmd.Env = work, env
		cmd.Stdin = strings.NewReader(input)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	git := func(input string, args ...string) string {
		t.Helper()
		out, err := run(input, append([]string{"git"}, args...)...)
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return out
	}
	git("", "read-tree", "HEAD")
	files := git("", "ls-tree", "-rz", "--name-only", "HEAD", "--", "cli/", "backend/internal/handler/cli_release.go")
	git(files, "checkout-index", "--stdin", "-z")
	script := filepath.Join(root, "cli", "check-version-bump.sh")
	if out, err := run("", "bash", script, "HEAD"); err != nil {
		t.Fatalf("clean fixture: %v %s", err, out)
	}
	for _, name := range []string{"cli/guard-untracked.md", "backend/internal/handler/cli_release.go"} {
		path := filepath.Join(work, name)
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.WriteString("\n// local release change\n"); err != nil {
			t.Fatal(err)
		}
		if err = f.Close(); err != nil {
			t.Fatal(err)
		}
		if out, err := run("", "bash", script); err == nil || !strings.Contains(out, "not bumped") || !strings.Contains(out, name) {
			t.Fatalf("missed %s: %v %s", name, err, out)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
}
