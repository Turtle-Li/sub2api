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
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/cli/internal/auth"
	"github.com/Wei-Shaw/sub2api/cli/internal/client"
)

type cliReleaseManifest struct {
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
	if v := strings.TrimSpace(os.Getenv("SUB2_BASE_URL")); v != "" {
		return auth.NormalizeBaseURL(v), nil
	}
	if a.Auth != nil && a.Auth.Store != nil {
		creds, err := a.Auth.Store.Load(profile)
		if err == nil && strings.TrimSpace(creds.BaseURL) != "" {
			return auth.NormalizeBaseURL(creds.BaseURL), nil
		}
	}
	return "", errors.New("missing server base URL: pass --base-url <URL>, set SUB2_BASE_URL, or run `sub2 login` first")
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

func (a *App) cmdUpdate(ctx context.Context, profile string, args []string) (any, error) {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	baseFlag := fs.String("base-url", "", "Sub2 server base URL (defaults to logged-in profile or SUB2_BASE_URL)")
	checkOnly := fs.Bool("check", false, "Only check for updates without modifying the binary")
	force := fs.Bool("force", false, "Re-download and replace even if already on the latest version")
	if h, shown, err := parseFlagSet(fs, args, "sub2 update [--base-url URL] [--check] [--force] [--json]"); shown || err != nil {
		return h, err
	}
	if fs.NArg() != 0 {
		return nil, fmt.Errorf("unexpected positional arguments %v (check flag order so --check is not ignored)", fs.Args())
	}

	baseURL, err := a.resolvePublicBaseURL(profile, *baseFlag)
	if err != nil {
		return nil, err
	}
	manifestURL := baseURL + "/cli/manifest.json"

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, manifestURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Sub2-CLI-Version", Version)
	resp, err := a.publicHTTPClient().Do(req)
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
	if cmp, ok := client.CompareSemver(Version, manifest.LatestVersion); ok && cmp < 0 {
		updateAvailable = true
	}
	if cmp, ok := client.CompareSemver(Version, manifest.MinVersion); ok && cmp < 0 {
		updateRequired = true
		updateAvailable = true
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

	if !updateAvailable && !*force {
		return map[string]any{
			"updated":         false,
			"already_latest":  true,
			"current_version": Version,
			"latest_version":  manifest.LatestVersion,
			"platform":        platform,
		}, nil
	}

	if !hasArt || strings.TrimSpace(art.SHA256) == "" || strings.TrimSpace(art.URL) == "" {
		return nil, fmt.Errorf("no downloadable CLI binary available for platform %q at %s", platform, manifestURL)
	}

	downloadURL, err := resolveArtifactURL(baseURL, art.URL)
	if err != nil {
		return nil, err
	}
	if a.Stderr != nil {
		_, _ = fmt.Fprintf(a.Stderr, "Downloading sub2 %s (%s) from %s...\n", manifest.LatestVersion, platform, downloadURL)
	}

	dlReq, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		return nil, err
	}
	dlReq.Header.Set("X-Sub2-CLI-Version", Version)
	dlResp, err := a.publicHTTPClient().Do(dlReq)
	if err != nil {
		return nil, fmt.Errorf("download CLI binary: %w", err)
	}
	defer func() { _ = dlResp.Body.Close() }()
	if dlResp.StatusCode < 200 || dlResp.StatusCode >= 300 {
		return nil, fmt.Errorf("download CLI binary failed with HTTP %d", dlResp.StatusCode)
	}

	execPath, err := a.resolveExecutablePath()
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(execPath)
	tmp, err := os.CreateTemp(dir, ".sub2-update-*.tmp")
	if err != nil {
		return nil, fmt.Errorf("create temp file in %s: %w", dir, err)
	}
	tmpPath := tmp.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(tmp, hasher), io.LimitReader(dlResp.Body, 128<<20))
	closeErr := tmp.Close()
	if copyErr != nil {
		return nil, fmt.Errorf("write downloaded binary: %w", copyErr)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("close downloaded binary: %w", closeErr)
	}

	actualSHA := hex.EncodeToString(hasher.Sum(nil))
	expectedSHA := strings.ToLower(strings.TrimSpace(art.SHA256))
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

	return map[string]any{
		"updated":          true,
		"previous_version": Version,
		"latest_version":   manifest.LatestVersion,
		"platform":         platform,
		"binary_path":      execPath,
		"sha256":           actualSHA,
		"bytes":            written,
	}, nil
}

func (a *App) cmdGuide(ctx context.Context, profile string, jsonOut bool, args []string) (any, error) {
	fs := flag.NewFlagSet("guide", flag.ContinueOnError)
	baseFlag := fs.String("base-url", "", "Sub2 server base URL (defaults to logged-in profile or SUB2_BASE_URL)")
	outPath := fs.String("out", "", "Optional local file path to save the latest skill guide")
	if h, shown, err := parseFlagSet(fs, args, "sub2 guide [--base-url URL] [--out FILE] [--json]"); shown || err != nil {
		return h, err
	}
	if fs.NArg() != 0 {
		return nil, fmt.Errorf("unexpected positional arguments: %v", fs.Args())
	}

	baseURL, err := a.resolvePublicBaseURL(profile, *baseFlag)
	if err != nil {
		return nil, err
	}
	guideURL := baseURL + "/cli/skill.md"

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, guideURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "text/markdown, text/plain")
	req.Header.Set("X-Sub2-CLI-Version", Version)
	resp, err := a.publicHTTPClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch CLI guide: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("read CLI guide: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("guide request failed with HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	skillVersion := strings.TrimSpace(resp.Header.Get("X-Sub2-Skill-Version"))
	latestCLI := strings.TrimSpace(resp.Header.Get("X-Sub2-CLI-Latest"))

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
		return "", fmt.Errorf("locate current sub2 binary: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != "" {
		return resolved, nil
	}
	return exe, nil
}

func resolveArtifactURL(baseURL, rawURL string) (string, error) {
	raw := strings.TrimSpace(rawURL)
	if strings.HasPrefix(raw, "/") {
		return baseURL + raw, nil
	}
	baseParsed, err := url.Parse(baseURL)
	if err != nil {
		return "", err
	}
	artParsed, err := url.Parse(raw)
	if err != nil || (artParsed.Scheme != "https" && artParsed.Scheme != "http") || artParsed.Host == "" {
		return "", fmt.Errorf("invalid artifact URL %q", raw)
	}
	if !strings.EqualFold(baseParsed.Host, artParsed.Host) {
		return "", fmt.Errorf("refusing to download CLI binary from untrusted host %q (expected %q)", artParsed.Host, baseParsed.Host)
	}
	return artParsed.String(), nil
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
	tmp, err := os.CreateTemp(dir, ".sub2-guide-*.tmp")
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
