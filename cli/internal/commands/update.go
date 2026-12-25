package commands

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/cli/internal/auth"
	"github.com/Wei-Shaw/sub2api/cli/internal/client"
	"github.com/Wei-Shaw/sub2api/cli/internal/skill"
)

type cliReleaseManifest struct {
	SkillRevision  int                           `json:"skill_revision"`
	LatestVersion  string                        `json:"latest_version"`
	MinVersion     string                        `json:"min_version"`
	Commit         string                        `json:"commit,omitempty"`
	BuiltAt        string                        `json:"built_at,omitempty"`
	SkillVersion   string                        `json:"skill_version"`
	SkillURL       string                        `json:"skill_url"`
	InstallScripts map[string]string             `json:"install_scripts"`
	Binaries       map[string]cliReleaseArtifact `json:"binaries"`
	Available      bool                          `json:"available"`
}

type cliReleaseArtifact struct {
	Platform  string `json:"platform"`
	GOOS      string `json:"goos"`
	GOARCH    string `json:"goarch"`
	Filename  string `json:"filename"`
	URL       string `json:"url"`
	SHA256URL string `json:"sha256_url"`
	SHA256    string `json:"sha256"`
	Size      int64  `json:"size"`
}

func (a *App) resolvePublicBaseURL(profile, flagValue string) (string, error) {
	if v := strings.TrimSpace(flagValue); v != "" {
		return auth.NormalizeBaseURL(v), nil
	}
	if v := auth.DefaultBaseURLFromEnv(); v != "" {
		return auth.NormalizeBaseURL(v), nil
	}
	if a.Auth != nil && a.Auth.Store != nil {
		creds, err := a.Auth.Store.Load(profile)
		if err == nil && strings.TrimSpace(creds.BaseURL) != "" {
			return auth.NormalizeBaseURL(creds.BaseURL), nil
		}
	}
	return "", errors.New("missing server base URL: pass --base-url <URL>, set TTAPI_BASE_URL, or run `ttapi login` first")
}

func (a *App) publicHTTPClient() *http.Client {
	if a.HTTPClient != nil {
		return a.HTTPClient
	}
	return &http.Client{Timeout: 60 * time.Second}
}

func (a *App) targetPlatform() string {
	if p := strings.TrimSpace(a.Platform); p != "" {
		return p
	}
	return runtime.GOOS + "-" + runtime.GOARCH
}

func (a *App) cmdUpdate(ctx context.Context, profile string, jsonOut bool, args []string) (any, error) {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	baseFlag := fs.String("base-url", "", "TTAPI server base URL (defaults to logged-in profile or TTAPI_BASE_URL)")
	noSkillSync := fs.Bool("no-skill-sync", false, "Do not run skill sync with the newly installed binary")
	checkOnly := fs.Bool("check", false, "Only check for updates without modifying the binary")
	force := fs.Bool("force", false, "Re-download and replace even if already on the latest version")
	if h, shown, err := parseFlagSet(fs, args, "ttapi update [--base-url URL] [--check] [--force] [--no-skill-sync] [--json]"); shown || err != nil {
		return h, err
	}
	if fs.NArg() != 0 {
		return nil, fmt.Errorf("unexpected positional arguments %v (check flag order so --check is not ignored)", fs.Args())
	}

	baseURL, err := a.resolvePublicBaseURL(profile, *baseFlag)
	if err != nil {
		return nil, err
	}
	baseURL, err = auth.ValidateTrustedBaseURL(baseURL)
	if err != nil {
		return nil, err
	}
	manifestURL := baseURL + "/cli/manifest.json"

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, manifestURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-TTAPI-CLI-Version", Version)
	resp, err := a.strictPublicHTTPClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch CLI manifest: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, fmt.Errorf("read CLI manifest: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("manifest request failed with HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var manifest cliReleaseManifest
	if err := json.Unmarshal(body, &manifest); err != nil {
		return nil, fmt.Errorf("parse CLI manifest: %w", err)
	}
	platform := a.targetPlatform()
	art, hasArt := manifest.Binaries[platform]

	updateAvailable := false
	updateRequired := false
	isDowngrade := false
	latestCmp, latestOK := client.CompareSemver(Version, manifest.LatestVersion)
	if latestOK {
		if latestCmp < 0 {
			updateAvailable = true
		} else if latestCmp > 0 {
			isDowngrade = true
		}
	}
	minCmp, minOK := client.CompareSemver(Version, manifest.MinVersion)
	if minOK && minCmp < 0 {
		updateRequired = true
		if !isDowngrade {
			updateAvailable = true
		}
	}

	if *checkOnly {
		return map[string]any{
			"current_version":  Version,
			"latest_version":   manifest.LatestVersion,
			"min_version":      manifest.MinVersion,
			"update_available": updateAvailable,
			"update_required":  updateRequired,
			"platform":         platform,
			"binary_available": hasArt,
			"skill_version":    manifest.SkillVersion,
			"manifest_url":     manifestURL,
		}, nil
	}

	if !latestOK {
		return nil, fmt.Errorf("manifest returned invalid latest_version %q", manifest.LatestVersion)
	}
	if strings.TrimSpace(manifest.MinVersion) != "" {
		if !minOK {
			return nil, fmt.Errorf("manifest returned invalid min_version %q", manifest.MinVersion)
		}
		if minVsLatest, ok := client.CompareSemver(manifest.MinVersion, manifest.LatestVersion); ok && minVsLatest > 0 {
			return nil, fmt.Errorf("contradictory manifest: min_version %s exceeds latest_version %s", manifest.MinVersion, manifest.LatestVersion)
		}
	}
	if isDowngrade {
		return nil, fmt.Errorf("refusing to downgrade ttapi from %s to %s (download manually if a downgrade is truly intended)", Version, manifest.LatestVersion)
	}
	if !updateAvailable && !*force {
		return map[string]any{
			"updated":         false,
			"already_latest":  true,
			"current_version": Version,
			"latest_version":  manifest.LatestVersion,
			"platform":        platform,
		}, nil
	}

	expectedSHA := strings.ToLower(strings.TrimSpace(art.SHA256))
	if !hasArt || !isValidSHA256Hex(expectedSHA) || strings.TrimSpace(art.URL) == "" {
		return nil, fmt.Errorf("no valid downloadable CLI binary available for platform %q at %s", platform, manifestURL)
	}

	downloadURL, err := resolveArtifactURL(baseURL, art.URL)
	if err != nil {
		return nil, err
	}

	execPath, err := a.resolveExecutablePath()
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(execPath)
	tmp, err := os.CreateTemp(dir, ".ttapi-update-*.tmp")
	if err != nil {
		return nil, fmt.Errorf("cannot write update in %s (if running in a read-only container or system path, reinstall into a user-writable dir or rebuild image): %w", dir, err)
	}
	tmpPath := tmp.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	if !jsonOut && a.Stderr != nil {
		_, _ = fmt.Fprintf(a.Stderr, "Downloading ttapi %s (%s) from %s...\n", manifest.LatestVersion, platform, downloadURL)
	}

	dlReq, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		_ = tmp.Close()
		return nil, err
	}
	dlReq.Header.Set("X-TTAPI-CLI-Version", Version)
	dlResp, err := a.strictPublicHTTPClient().Do(dlReq)
	if err != nil {
		_ = tmp.Close()
		return nil, fmt.Errorf("download CLI binary: %w", err)
	}
	defer func() { _ = dlResp.Body.Close() }()
	if dlResp.StatusCode < 200 || dlResp.StatusCode >= 300 {
		_ = tmp.Close()
		return nil, fmt.Errorf("download CLI binary failed with HTTP %d", dlResp.StatusCode)
	}

	const maxBinaryBytes = 128 << 20
	hasher := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(tmp, hasher), io.LimitReader(dlResp.Body, maxBinaryBytes+1))
	closeErr := tmp.Close()
	if copyErr != nil {
		return nil, fmt.Errorf("write downloaded binary: %w", copyErr)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("close downloaded binary: %w", closeErr)
	}
	if written > maxBinaryBytes {
		return nil, fmt.Errorf("downloaded binary exceeds %d MiB safety limit", maxBinaryBytes>>20)
	}
	if art.Size > 0 && written != art.Size {
		return nil, fmt.Errorf("downloaded binary size mismatch: expected %d bytes, got %d", art.Size, written)
	}

	actualSHA := hex.EncodeToString(hasher.Sum(nil))
	if actualSHA != expectedSHA {
		return nil, fmt.Errorf("SHA-256 verification failed: expected %s, got %s", expectedSHA, actualSHA)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(tmpPath, 0o755); err != nil {
			return nil, fmt.Errorf("chmod downloaded binary: %w", err)
		}
	}

	if err := replaceBinaryAtomically(tmpPath, execPath); err != nil {
		return nil, err
	}
	cleanupTmp = false

	result := map[string]any{
		"updated":          true,
		"previous_version": Version,
		"latest_version":   manifest.LatestVersion,
		"platform":         platform,
		"binary_path":      execPath,
		"sha256":           actualSHA,
		"bytes":            written,
	}
	if !*noSkillSync {
		if state, e := a.skills(profile).Load(); e == nil && len(state.Installs) > 0 && state.Owner.Profile == profile {
			result["skill_sync"] = a.syncAfterUpdate(ctx, execPath, profile)
		}
	}
	return result, nil
}

func (a *App) syncAfterUpdate(ctx context.Context, path, profile string) any {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	run := a.ExecSyncHook
	if run == nil {
		run = func(ctx context.Context, path string, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, path, args...).Output()
		}
	}
	b, err := run(ctx, path, "--profile", profile, "skill", "sync", "--preserve-identity", "--json")
	var reply struct {
		OK *bool `json:"ok"`
	}
	if json.Unmarshal(b, &reply) == nil && reply.OK != nil && (err == nil || !*reply.OK) {
		return json.RawMessage(b)
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err == nil {
		err = errors.New("invalid skill sync response")
	}
	return map[string]any{"ok": false, "error": err.Error()}
}

func (a *App) cmdGuide(ctx context.Context, profile string, jsonOut bool, args []string) (any, error) {
	fs := flag.NewFlagSet("guide", flag.ContinueOnError)
	baseFlag := fs.String("base-url", "", "TTAPI server base URL (defaults to logged-in profile or TTAPI_BASE_URL)")
	topic := fs.String("topic", "", "Topic: director, media, digital_human, audio, canvas, tools")
	list := fs.Bool("list-topics", false, "List available offline topics")
	offline := fs.Bool("offline", false, "Use only the embedded copy")
	outPath := fs.String("out", "", "Optional local file path to save the latest skill guide")
	if h, shown, err := parseFlagSet(fs, args, "ttapi guide [--topic NAME | --list-topics] [--offline] [--base-url URL] [--out FILE] [--json]"); shown || err != nil {
		return h, err
	}
	if fs.NArg() != 0 {
		return nil, fmt.Errorf("unexpected positional arguments: %v", fs.Args())
	}

	if *list {
		if *topic != "" || *outPath != "" {
			return nil, errors.New("--list-topics cannot be combined with --topic or --out")
		}
		return map[string]any{"topics": skill.Topics}, nil
	}
	if *topic != "" && !slices.Contains(skill.Topics, *topic) {
		return nil, fmt.Errorf("invalid topic %q; choose %s", *topic, strings.Join(skill.Topics, ", "))
	}
	baseURL, _ := a.resolvePublicBaseURL(profile, *baseFlag)
	var doc skill.Document
	var err error
	if baseURL != "" {
		validated, valErr := auth.ValidateTrustedBaseURL(baseURL)
		if valErr != nil {
			if !*offline || strings.TrimSpace(*baseFlag) != "" {
				return nil, valErr
			}
			baseURL = ""
		} else {
			baseURL = validated
			if !*offline {
				doc, err = a.skills(profile).Fetch(ctx, baseURL, *topic, "")
				// Old servers that ignore ?topic return the main guide without X-TTAPI-Skill-Revision.
				if err == nil && *topic != "" && doc.Hints.SkillRevision == 0 {
					err = errors.New("server does not advertise topic-capable skill revision")
				}
				if err != nil && *topic == "" {
					return nil, err
				}
			}
		}
	}
	if *offline || baseURL == "" || err != nil {
		doc, err = skill.Embedded(*topic, baseURL)
		if err != nil {
			return nil, err
		}
	}
	body, guideURL, skillVersion, latestCLI := doc.Bytes, doc.URL, doc.Hints.SkillVersion, doc.Hints.Latest
	if target := strings.TrimSpace(*outPath); target != "" {
		if err := writeTextAtomic(target, body); err != nil {
			return nil, err
		}
		return map[string]any{
			"written":            true,
			"path":               target,
			"bytes":              len(body),
			"url":                guideURL,
			"skill_version":      skillVersion,
			"latest_cli_version": latestCLI,
		}, nil
	}

	if !jsonOut {
		return plainTextOutput{text: string(body)}, nil
	}
	return map[string]any{
		"url":                guideURL,
		"skill_version":      skillVersion,
		"latest_cli_version": latestCLI,
		"content":            string(body),
	}, nil
}

func (a *App) resolveExecutablePath() (string, error) {
	if p := strings.TrimSpace(a.ExecutablePath); p != "" {
		return p, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("locate current ttapi binary: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != "" {
		return resolved, nil
	}
	return exe, nil
}

func resolveArtifactURL(baseURL, rawURL string) (string, error) {
	return validSameOriginDownloadURL(baseURL, rawURL)
}

func isValidSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func replaceBinaryAtomically(tmpPath, targetPath string) error {
	if err := os.Rename(tmpPath, targetPath); err == nil {
		return nil
	} else if runtime.GOOS != "windows" {
		return fmt.Errorf("replace %s: %w", targetPath, err)
	}
	// Windows cannot rename over a running executable; move old binary aside first.
	backupPath := targetPath + ".old"
	_ = os.Remove(backupPath)
	if err := os.Rename(targetPath, backupPath); err != nil {
		return fmt.Errorf("move running binary aside: %w", err)
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		_ = os.Rename(backupPath, targetPath)
		return fmt.Errorf("install updated binary: %w", err)
	}
	return nil
}

func writeTextAtomic(targetPath string, content []byte) error {
	dir := filepath.Dir(targetPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create directory %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".ttapi-guide-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}
