package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
)

const (
	// CLILatestVersionFallback is returned when /app/cli-dist/manifest.json is not present (e.g. local dev).
	CLILatestVersionFallback = "2.2.15"
	// CLIMinSupportedVersion marks the oldest CLI binary still compatible with the current server protocol.
	CLIMinSupportedVersion = "2.2.3"
	defaultCLIDistDir      = "/app/cli-dist"
)

type cliBinarySpec struct {
	Platform        string
	GOOS            string
	GOARCH          string
	Filename        string
	LegacyFilenames []string
}

var cliReleaseBinarySpecs = []cliBinarySpec{
	{Platform: "darwin-arm64", GOOS: "darwin", GOARCH: "arm64", Filename: "ttapi-darwin-arm64", LegacyFilenames: []string{"ttai-darwin-arm64", "sub2-darwin-arm64"}},
	{Platform: "darwin-amd64", GOOS: "darwin", GOARCH: "amd64", Filename: "ttapi-darwin-amd64", LegacyFilenames: []string{"ttai-darwin-amd64", "sub2-darwin-amd64"}},
	{Platform: "linux-amd64", GOOS: "linux", GOARCH: "amd64", Filename: "ttapi-linux-amd64", LegacyFilenames: []string{"ttai-linux-amd64", "sub2-linux-amd64"}},
	{Platform: "linux-arm64", GOOS: "linux", GOARCH: "arm64", Filename: "ttapi-linux-arm64", LegacyFilenames: []string{"ttai-linux-arm64", "sub2-linux-arm64"}},
	{Platform: "windows-amd64", GOOS: "windows", GOARCH: "amd64", Filename: "ttapi-windows-amd64.exe", LegacyFilenames: []string{"ttai-windows-amd64.exe", "sub2-windows-amd64.exe"}},
}

type cliDistManifestFile struct {
	Version   string                        `json:"version"`
	Commit    string                        `json:"commit,omitempty"`
	BuiltAt   string                        `json:"built_at,omitempty"`
	Artifacts map[string]cliDistArtifactRec `json:"artifacts"`
}

type cliDistArtifactRec struct {
	Filename string `json:"filename"`
	SHA256   string `json:"sha256"`
	Size     int64  `json:"size"`
}

type cliPublicBinary struct {
	Platform  string `json:"platform"`
	GOOS      string `json:"goos"`
	GOARCH    string `json:"goarch"`
	Filename  string `json:"filename"`
	URL       string `json:"url"`
	SHA256URL string `json:"sha256_url"`
	SHA256    string `json:"sha256"`
	Size      int64  `json:"size"`
}

type cliPublicManifest struct {
	LatestVersion    string                     `json:"latest_version"`
	MinVersion       string                     `json:"min_version"`
	Commit           string                     `json:"commit,omitempty"`
	BuiltAt          string                     `json:"built_at,omitempty"`
	SkillVersion     string                     `json:"skill_version"`
	SkillRevision    int                        `json:"skill_revision"`
	SkillMinRevision int                        `json:"skill_min_revision"`
	SkillSummary     string                     `json:"skill_summary"`
	SkillTopics      []string                   `json:"skill_topics"`
	SkillURL         string                     `json:"skill_url"`
	InstallScripts   map[string]string          `json:"install_scripts"`
	Binaries         map[string]cliPublicBinary `json:"binaries"`
	Available        bool                       `json:"available"`
}

func isLegacyTTAICLIClient(c *gin.Context) bool {
	if c == nil || c.Request == nil {
		return false
	}
	if strings.TrimSpace(c.GetHeader("X-TTAPI-CLI-Version")) != "" {
		return false
	}
	if strings.TrimSpace(c.GetHeader("X-TTAI-CLI-Version")) != "" {
		return true
	}
	ua := strings.ToLower(strings.TrimSpace(c.GetHeader("User-Agent")))
	return strings.HasPrefix(ua, "ttai-cli/")
}

func isLegacySub2CLIClient(c *gin.Context) bool {
	if c == nil || c.Request == nil {
		return false
	}
	if strings.TrimSpace(c.GetHeader("X-TTAPI-CLI-Version")) != "" || strings.TrimSpace(c.GetHeader("X-TTAI-CLI-Version")) != "" {
		return false
	}
	if strings.TrimSpace(c.GetHeader("X-Sub2-CLI-Version")) != "" {
		return true
	}
	ua := strings.ToLower(strings.TrimSpace(c.GetHeader("User-Agent")))
	return strings.HasPrefix(ua, "sub2-cli/")
}

func cliRequestVersion(c *gin.Context) string {
	if c == nil {
		return ""
	}
	if v := strings.TrimSpace(c.GetHeader("X-TTAPI-CLI-Version")); v != "" {
		return v
	}
	if v := strings.TrimSpace(c.GetHeader("X-TTAI-CLI-Version")); v != "" {
		return v
	}
	return strings.TrimSpace(c.GetHeader("X-Sub2-CLI-Version"))
}

func setCLIVersionResponseHeaders(c *gin.Context, latest, minVer, skillVer string) {
	if c == nil {
		return
	}
	legacyTTAI := isLegacyTTAICLIClient(c)
	legacySub2 := isLegacySub2CLIClient(c)
	if latest != "" {
		c.Header("X-TTAPI-CLI-Latest", latest)
		if legacyTTAI {
			c.Header("X-TTAI-CLI-Latest", latest)
		}
		if legacySub2 {
			c.Header("X-Sub2-CLI-Latest", latest)
		}
	}
	if minVer != "" {
		c.Header("X-TTAPI-CLI-Min-Version", minVer)
		if legacyTTAI {
			c.Header("X-TTAI-CLI-Min-Version", minVer)
		}
		if legacySub2 {
			c.Header("X-Sub2-CLI-Min-Version", minVer)
		}
	}
	if skillVer != "" {
		revStr := strconv.Itoa(latestCLISkill.Revision)
		minRevStr := strconv.Itoa(cliSkillHistory.MinRevision)
		c.Header("X-TTAPI-Skill-Version", skillVer)
		c.Header("X-TTAPI-Skill-Revision", revStr)
		c.Header("X-TTAPI-Skill-Min-Revision", minRevStr)
		if legacyTTAI {
			c.Header("X-TTAI-Skill-Version", skillVer)
			c.Header("X-TTAI-Skill-Revision", revStr)
			c.Header("X-TTAI-Skill-Min-Revision", minRevStr)
		}
		if legacySub2 {
			c.Header("X-Sub2-Skill-Version", skillVer)
		}
	}
}

func setCLIOperationHeader(c *gin.Context, opID string) {
	if c == nil || opID == "" {
		return
	}
	c.Header("X-TTAPI-Operation-Id", opID)
	if isLegacyTTAICLIClient(c) {
		c.Header("X-TTAI-Operation-Id", opID)
	}
	if isLegacySub2CLIClient(c) {
		c.Header("X-Sub2-Operation-Id", opID)
	}
}

func setCLITTSHeader(c *gin.Context, suffix, value string) {
	if c == nil || value == "" {
		return
	}
	c.Header("X-TTAPI-"+suffix, value)
	if isLegacyTTAICLIClient(c) {
		c.Header("X-TTAI-"+suffix, value)
	}
	if isLegacySub2CLIClient(c) {
		c.Header("X-Sub2-"+suffix, value)
	}
}

func cliReleaseDistDir() string {
	if raw := strings.TrimSpace(os.Getenv("TTAPI_CLI_DIST_DIR")); raw != "" {
		return filepath.Clean(raw)
	}
	if raw := strings.TrimSpace(os.Getenv("TTAI_CLI_DIST_DIR")); raw != "" {
		return filepath.Clean(raw)
	}
	if raw := strings.TrimSpace(os.Getenv("SUB2_CLI_DIST_DIR")); raw != "" {
		return filepath.Clean(raw)
	}
	return defaultCLIDistDir
}

func (h *CLIOAuthHandler) cliPublicBaseURL(ctx context.Context) (string, bool) {
	front, api, err := h.configuredURLs(ctx)
	if err != nil {
		return "", false
	}
	if api == "" {
		api = front
	}
	return cliPublicOrigin(api)
}

func cliPublicOrigin(api string) (string, bool) {
	// A publicly cacheable command or manifest must not vary with request headers.
	// Restrict the authority to characters safe inside shell/PowerShell scripts.
	u, ok := cliBase(api)
	if !ok || strings.Trim(u.Host, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789.-:[]") != "" {
		return "", false
	}
	return u.Scheme + "://" + u.Host, true
}

// There is one active distribution directory. Keep only its last immutable snapshot.
var cliDistCache struct {
	sync.Mutex
	dir      string
	info     os.FileInfo
	manifest *cliDistManifestFile
}

func readCLIDistManifest(distDir string) *cliDistManifestFile {
	path := filepath.Join(distDir, "manifest.json")
	cliDistCache.Lock()
	defer cliDistCache.Unlock()
	info, err := os.Stat(path)
	if err != nil {
		cliDistCache.info = nil
		return nil
	}
	if prev := cliDistCache.info; prev != nil && cliDistCache.dir == distDir && prev.Size() == info.Size() && prev.ModTime().Equal(info.ModTime()) && os.SameFile(prev, info) {
		return cliDistCache.manifest
	}
	// #nosec G304 -- path is joined with a fixed filename inside the configured CLI dist directory.
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var parsed cliDistManifestFile
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil
	}
	cliDistCache.dir, cliDistCache.info, cliDistCache.manifest = distDir, info, &parsed
	return cliDistCache.manifest
}

func (h *CLIOAuthHandler) buildPublicManifest(ctx context.Context) cliPublicManifest {
	snap, err := h.resolveSkillSnapshot(ctx)
	prefix := snap.site.baseURL
	skillVersion := snap.mainVersion
	skillRevision := latestCLISkill.Revision
	skillMinRevision := cliSkillHistory.MinRevision
	if err != nil {
		skillVersion = ""
		skillRevision = 0
		skillMinRevision = 0
		if h.cfg != nil {
			prefix, _ = cliPublicOrigin(h.cfg.Server.FrontendURL)
		}
	}
	distDir := cliReleaseDistDir()
	disk := readCLIDistManifest(distDir)

	latest := CLILatestVersionFallback
	commit := ""
	builtAt := ""
	if disk != nil {
		if v := strings.TrimSpace(disk.Version); v != "" {
			latest = v
		}
		commit = strings.TrimSpace(disk.Commit)
		builtAt = strings.TrimSpace(disk.BuiltAt)
	}

	binaries := make(map[string]cliPublicBinary, len(cliReleaseBinarySpecs))
	for _, spec := range cliReleaseBinarySpecs {
		if disk == nil {
			continue
		}
		rec, exists := disk.Artifacts[spec.Platform]
		if !exists || strings.TrimSpace(rec.SHA256) == "" || rec.Size <= 0 {
			continue
		}
		binaries[spec.Platform] = cliPublicBinary{
			Platform:  spec.Platform,
			GOOS:      spec.GOOS,
			GOARCH:    spec.GOARCH,
			Filename:  spec.Filename,
			URL:       "/cli/downloads/" + spec.Filename,
			SHA256URL: "/cli/downloads/" + spec.Filename + ".sha256",
			SHA256:    strings.ToLower(strings.TrimSpace(rec.SHA256)),
			Size:      rec.Size,
		}
	}

	minVersion := effectiveCLIMinVersion(latest)
	return cliPublicManifest{
		LatestVersion:    latest,
		MinVersion:       minVersion,
		Commit:           commit,
		BuiltAt:          builtAt,
		SkillVersion:     skillVersion,
		SkillRevision:    skillRevision,
		SkillMinRevision: skillMinRevision,
		SkillSummary:     latestCLISkill.Summary,
		SkillTopics:      slices.Clone(cliSkillTopics),
		SkillURL:         prefix + "/cli/skill.md",
		InstallScripts: map[string]string{
			"sh":  prefix + "/cli/install.sh",
			"ps1": prefix + "/cli/install.ps1",
		},
		Binaries:  binaries,
		Available: len(binaries) > 0,
	}
}

func effectiveCLIMinVersion(latest string) string {
	if cmp, ok := compareCLISemver(CLIMinSupportedVersion, latest); ok && cmp > 0 {
		return latest
	}
	return CLIMinSupportedVersion
}

func (h *CLIOAuthHandler) latestCLIVersion() string {
	if disk := readCLIDistManifest(cliReleaseDistDir()); disk != nil {
		if v := strings.TrimSpace(disk.Version); v != "" {
			return v
		}
	}
	return CLILatestVersionFallback
}

// CLIVersionHeaders attaches server CLI & skill version hints to every /api/v1/cli/v1 response
// so older clients can emit a non-intrusive stderr update notice without extra requests.
func (h *CLIOAuthHandler) CLIVersionHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		skillVer := ""
		if snap, err := h.resolveSkillSnapshot(c.Request.Context()); err == nil {
			skillVer = snap.mainVersion
		}
		latest := h.latestCLIVersion()
		setCLIVersionResponseHeaders(c, latest, effectiveCLIMinVersion(latest), skillVer)
		c.Next()
	}
}

func (h *CLIOAuthHandler) cliReleaseSummary(ctx context.Context, clientVersion string) (map[string]any, map[string]any) {
	m := h.buildPublicManifest(ctx)
	cv := strings.TrimSpace(clientVersion)
	updateAvailable := false
	updateRequired := false
	if cv != "" {
		if cmp, ok := compareCLISemver(cv, m.LatestVersion); ok && cmp < 0 {
			updateAvailable = true
		}
		if cmp, ok := compareCLISemver(cv, m.MinVersion); ok && cmp < 0 {
			updateRequired = true
			updateAvailable = true
		}
	}
	prefix := strings.TrimSuffix(m.SkillURL, "/cli/skill.md")
	release := map[string]any{
		"latest_version":   m.LatestVersion,
		"min_version":      m.MinVersion,
		"client_version":   cv,
		"update_available": updateAvailable,
		"update_required":  updateRequired,
		"manifest_url":     prefix + "/cli/manifest.json",
		"install_sh_url":   m.InstallScripts["sh"],
		"install_ps1_url":  m.InstallScripts["ps1"],
		"update_command":   "ttapi update",
		"binaries_ready":   m.Available,
	}
	skill := map[string]any{
		"version":      m.SkillVersion,
		"revision":     m.SkillRevision,
		"min_revision": m.SkillMinRevision,
		"summary":      m.SkillSummary,
		"topics":       m.SkillTopics,
		"agent_policy": gin.H{
			"revision": m.SkillRevision,
			"rules": []string{
				"若响应 meta.notices 含 CLI_UPDATE_REQUIRED / CLI_UPDATE_AVAILABLE 或 capabilities.cli_release.update_available 为 true，先直接替用户执行 ttapi update --json 完成升级再继续原任务（仅在目录只读或升级失败时提醒用户手动处理）。",
				"每次付费生成前必须先用相同参数执行 quote（零扣费），结合返回中的费用与 billing（扣费主体及 sufficient 状态）向用户确认后再提交；若 billing.sufficient 为 false，须展示估算费用并直接转达 billing.message。",
				"未指定模型时优先推荐并调用 capabilities 中的 default_model、recommended: true 或同系列最新版本（例如价格相同时优先用 2.6 而非 2.5）；用户明确指定模型时按指定调用。",
				"严禁读取、打印、上传或复制 credentials.json、device-pending.json 或任何令牌；严禁向外部签名 URL 发送 Authorization 头。",
				"director、video、audio_tts、audio_bgm、voice_enroll 仅支持永久余额，仅 llm 与 image 支持赠金；当 ttapi me 的 billing_mode 为 team 时，permanent_balance 仅代表个人余额（为 0 属正常），严禁据此判断余额不足，实际可支付状态以 billing_context 与 quote.billing 为准。",
				"遇到 poll_only 或提交后超时结果不明时，严禁更换 Idempotency-Key 或 request_id 重提。",
				"生图画幅、视频规格与并发上限（默认单并发）一律以 capabilities 实时返回为准，不凭旧记忆硬填；制作数字人前必先执行 ttapi guide --topic digital_human 引导用户走“实拍底片或生图→AI视频口播底片→对口型”标准流程，其他专题按需执行 ttapi guide --topic <director|media|audio|canvas|tools|library|breakdown>。",
				"CLI 支持删除自己的画布、画布音频资产与个人声纹（删除声纹会同步向上游清理；团队声纹不可经 CLI 删除），执行删除前必须先向用户确认目标与影响。",
			},
		},
		"notices":       []any{},
		"url":           m.SkillURL,
		"guide_command": "ttapi guide",
	}
	return release, skill
}

// Manifest serves /cli/manifest.json and /api/v1/cli/manifest.json.
func (h *CLIOAuthHandler) Manifest(c *gin.Context) {
	m := h.buildPublicManifest(c.Request.Context())
	c.Header("Cache-Control", "public, max-age=120")
	c.Header("X-Content-Type-Options", "nosniff")
	setCLIVersionResponseHeaders(c, m.LatestVersion, m.MinVersion, m.SkillVersion)
	c.JSON(http.StatusOK, m)
}

func lookupCLIReleaseArtifact(name string) (spec cliBinarySpec, isChecksum bool, legacyName string, ok bool) {
	trimmed := strings.TrimSpace(name)
	for _, s := range cliReleaseBinarySpecs {
		if trimmed == s.Filename {
			return s, false, "", true
		}
		if trimmed == s.Filename+".sha256" {
			return s, true, "", true
		}
		for _, legacy := range s.LegacyFilenames {
			if trimmed == legacy {
				return s, false, legacy, true
			}
			if trimmed == legacy+".sha256" {
				return s, true, legacy, true
			}
		}
	}
	return cliBinarySpec{}, false, "", false
}

// DownloadBinary serves prebuilt TTAPI CLI binaries and their .sha256 files from an allowlist,
// while silently mapping legacy ttai/sub2 binary names to the same platform artifact for seamless upgrades.
func (h *CLIOAuthHandler) DownloadBinary(c *gin.Context) {
	spec, isChecksum, legacyName, ok := lookupCLIReleaseArtifact(c.Param("filename"))
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "CLI_ARTIFACT_NOT_FOUND", "message": "Requested CLI artifact is not recognized"})
		return
	}
	distDir := cliReleaseDistDir()
	disk := readCLIDistManifest(distDir)
	responseFilename := spec.Filename
	if legacyName != "" {
		responseFilename = legacyName
	}
	if isChecksum {
		if disk != nil {
			if rec, exists := disk.Artifacts[spec.Platform]; exists && strings.TrimSpace(rec.SHA256) != "" {
				c.Header("Cache-Control", "public, max-age=300")
				c.Header("X-Content-Type-Options", "nosniff")
				c.Data(http.StatusOK, "text/plain; charset=utf-8", []byte(strings.ToLower(strings.TrimSpace(rec.SHA256))+"  "+responseFilename+"\n"))
				return
			}
		}
		c.JSON(http.StatusNotFound, gin.H{"error": "CLI_ARTIFACT_UNAVAILABLE", "message": "CLI checksum is not available on this server"})
		return
	}

	// #nosec G304 -- filenames come exclusively from the static cliReleaseBinarySpecs allowlist.
	target := filepath.Join(distDir, spec.Filename)
	info, err := os.Stat(target)
	if err != nil || info.IsDir() {
		for _, legacy := range spec.LegacyFilenames {
			// #nosec G304 -- fallback filename comes exclusively from the static allowlist.
			legacyTarget := filepath.Join(distDir, legacy)
			if legacyInfo, legacyErr := os.Stat(legacyTarget); legacyErr == nil && !legacyInfo.IsDir() {
				target = legacyTarget
				info = legacyInfo
				err = nil
				break
			}
		}
	}
	if err != nil || info.IsDir() {
		c.JSON(http.StatusNotFound, gin.H{"error": "CLI_ARTIFACT_UNAVAILABLE", "message": "CLI binary is not bundled in this server build"})
		return
	}
	c.Header("Cache-Control", "public, max-age=300")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename=%q`, responseFilename))
	if disk != nil {
		if rec, exists := disk.Artifacts[spec.Platform]; exists && strings.TrimSpace(rec.SHA256) != "" {
			sha := strings.ToLower(strings.TrimSpace(rec.SHA256))
			c.Header("ETag", `"`+sha+`"`)
			c.Header("X-TTAPI-SHA256", sha)
			if strings.HasPrefix(legacyName, "ttai-") || isLegacyTTAICLIClient(c) {
				c.Header("X-TTAI-SHA256", sha)
			}
			if strings.HasPrefix(legacyName, "sub2-") || isLegacySub2CLIClient(c) {
				c.Header("X-Sub2-SHA256", sha)
			}
		}
	}
	c.File(target)
}

// InstallScriptSH serves a zero-dependency POSIX shell installer with mandatory SHA-256 verification.
func (h *CLIOAuthHandler) InstallScriptSH(c *gin.Context) {
	base, ok := h.cliPublicBaseURL(c.Request.Context())
	if !ok {
		base = ""
	}
	script := renderCLIInstallSH(base, h.latestCLIVersion())
	c.Header("Cache-Control", "public, max-age=300")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, "text/x-shellscript; charset=utf-8", []byte(script))
}

// InstallScriptPS1 serves a Windows PowerShell installer with mandatory SHA-256 verification.
func (h *CLIOAuthHandler) InstallScriptPS1(c *gin.Context) {
	base, ok := h.cliPublicBaseURL(c.Request.Context())
	if !ok {
		base = ""
	}
	script := renderCLIInstallPS1(base, h.latestCLIVersion())
	c.Header("Cache-Control", "public, max-age=300")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, "text/plain; charset=utf-8", []byte(script))
}

func renderCLIInstallSH(defaultBase, version string) string {
	return fmt.Sprintf(`#!/bin/sh
set -eu

BASE_URL="${TTAPI_BASE_URL:-${TTAI_BASE_URL:-%s}}"
HOME_DIR="${HOME:-}"
if [ -n "${TTAPI_INSTALL_DIR:-}" ]; then
  INSTALL_DIR="$TTAPI_INSTALL_DIR"
elif [ -n "${TTAI_INSTALL_DIR:-}" ]; then
  INSTALL_DIR="$TTAI_INSTALL_DIR"
elif [ -n "$HOME_DIR" ]; then
  INSTALL_DIR="${HOME_DIR}/.local/bin"
else
  echo "error: HOME is unset and TTAPI_INSTALL_DIR is not specified. Re-run with TTAPI_INSTALL_DIR=/path/to/writable/bin (and set TTAPI_CONFIG_DIR for credentials)." >&2
  exit 1
fi
EXPECTED_VERSION="%s"

if [ -z "$BASE_URL" ]; then
  echo "error: TTAPI_BASE_URL is not configured. Re-run with TTAPI_BASE_URL=https://your-site.example" >&2
  exit 1
fi
BASE_URL="${BASE_URL%%/}"

IS_HTTPS=0
case "$BASE_URL" in
  https://*)
    AUTH="${BASE_URL#https://}"
    AUTH="${AUTH%%/*}"
    case "$AUTH" in
      ""|*@*|*\?*|*\#*)
        echo "error: invalid HTTPS BASE_URL '$BASE_URL'." >&2
        exit 1
        ;;
    esac
    IS_HTTPS=1
    ;;
  http://*)
    AUTH="${BASE_URL#http://}"
    AUTH="${AUTH%%/*}"
    case "$AUTH" in
      *@*|*\?*|*\#*)
        echo "error: invalid loopback BASE_URL '$BASE_URL'." >&2
        exit 1
        ;;
      localhost|127.0.0.1|"[::1]")
        ;;
      localhost:*|127.0.0.1:*|"[::1]":*)
        PORT="${AUTH##*:}"
        case "$PORT" in
          ""|*[!0-9]*)
            echo "error: invalid port in loopback BASE_URL '$BASE_URL'." >&2
            exit 1
            ;;
        esac
        ;;
      *)
        echo "error: refusing insecure BASE_URL '$BASE_URL' (HTTPS is required outside localhost/127.0.0.1/[::1])." >&2
        exit 1
        ;;
    esac
    ;;
  *)
    echo "error: refusing insecure BASE_URL '$BASE_URL' (HTTPS is required)." >&2
    exit 1
    ;;
esac

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
case "$OS" in
  darwin|linux) ;;
  *)
    echo "error: unsupported OS '$OS'. Use install.ps1 on Windows." >&2
    exit 1
    ;;
esac

ARCH="$(uname -m)"
case "$ARCH" in
  arm64|aarch64) ARCH="arm64" ;;
  x86_64|amd64) ARCH="amd64" ;;
  *)
    echo "error: unsupported architecture '$ARCH'." >&2
    exit 1
    ;;
esac

if command -v curl >/dev/null 2>&1; then
  DOWNLOADER="curl"
elif command -v wget >/dev/null 2>&1; then
  if wget --version 2>&1 | grep -qi "GNU Wget"; then
    DOWNLOADER="gnu-wget"
  else
    # BusyBox wget lacks --max-redirect and only verifies TLS reliably when CA certs + TLS helper exist.
    if [ "$IS_HTTPS" -eq 1 ]; then
      if [ ! -f /etc/ssl/certs/ca-certificates.crt ] && [ ! -f /etc/ssl/cert.pem ] && [ ! -f /etc/pki/tls/certs/ca-bundle.crt ]; then
        echo "error: BusyBox wget without system CA certificates cannot safely verify HTTPS. Install curl and ca-certificates first (e.g. apk add --no-cache curl ca-certificates)." >&2
        exit 1
      fi
      if ! command -v ssl_client >/dev/null 2>&1 && ! command -v openssl >/dev/null 2>&1; then
        echo "error: BusyBox wget requires ssl_client or openssl (or install curl) for verified HTTPS downloads." >&2
        exit 1
      fi
    fi
    DOWNLOADER="busybox-wget"
  fi
else
  echo "error: neither curl nor wget is available for verified HTTPS download." >&2
  exit 1
fi

download_file() {
  url="$1"
  dest="$2"
  case "$DOWNLOADER" in
    curl)
      if [ "$IS_HTTPS" -eq 1 ]; then
        curl -fsS --proto '=https' --max-redirs 3 "$url" -o "$dest"
      else
        curl -fsS --proto '=http' --max-redirs 3 "$url" -o "$dest"
      fi
      ;;
    gnu-wget)
      if [ "$IS_HTTPS" -eq 1 ]; then
        wget -q --https-only --max-redirect=3 -O "$dest" "$url"
      else
        wget -q --max-redirect=3 -O "$dest" "$url"
      fi
      ;;
    busybox-wget)
      wget -q -O "$dest" "$url"
      ;;
  esac
}

sha256_file() {
  target="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$target" | awk '{print tolower($1)}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$target" | awk '{print tolower($1)}'
  elif command -v openssl >/dev/null 2>&1; then
    openssl dgst -sha256 "$target" | awk '{print tolower($NF)}'
  else
    echo "error: none of sha256sum, shasum, or openssl is available to verify download integrity" >&2
    exit 1
  fi
}

if ! mkdir -p "$INSTALL_DIR" 2>/dev/null || [ ! -w "$INSTALL_DIR" ]; then
  echo "error: install directory '${INSTALL_DIR}' is not writable. Set TTAPI_INSTALL_DIR to a writable directory." >&2
  exit 1
fi

ARTIFACT="ttapi-${OS}-${ARCH}"
BIN_URL="${BASE_URL}/cli/downloads/${ARTIFACT}"
SUM_URL="${BIN_URL}.sha256"

# Create temp dir inside INSTALL_DIR so the final mv is guaranteed atomic on the same filesystem.
TMP_DIR="$(mktemp -d "${INSTALL_DIR}/.ttapi-install.XXXXXX")"
cleanup() { rm -rf "$TMP_DIR"; }
trap cleanup EXIT INT TERM

echo "Downloading ${ARTIFACT} (${EXPECTED_VERSION}) from ${BASE_URL} via ${DOWNLOADER}..."
download_file "$BIN_URL" "${TMP_DIR}/${ARTIFACT}"
download_file "$SUM_URL" "${TMP_DIR}/${ARTIFACT}.sha256"

EXPECTED_SHA="$(awk '{print tolower($1)}' "${TMP_DIR}/${ARTIFACT}.sha256" | head -n 1)"
case "$EXPECTED_SHA" in
  [0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f]) ;;
  *)
    echo "error: invalid SHA-256 checksum from ${SUM_URL}" >&2
    exit 1
    ;;
esac

ACTUAL_SHA="$(sha256_file "${TMP_DIR}/${ARTIFACT}")"
if [ "$ACTUAL_SHA" != "$EXPECTED_SHA" ]; then
  echo "error: SHA-256 mismatch (expected ${EXPECTED_SHA}, got ${ACTUAL_SHA})" >&2
  exit 1
fi

chmod 755 "${TMP_DIR}/${ARTIFACT}"
mv -f "${TMP_DIR}/${ARTIFACT}" "${INSTALL_DIR}/ttapi"

INSTALLED_BIN="${INSTALL_DIR}/ttapi"
echo "Installed ttapi to ${INSTALLED_BIN} (SHA-256 verified)."
case ":${PATH:-}:" in
  *":${INSTALL_DIR}:"*) ;;
  *)
    echo ""
    echo "Add ${INSTALL_DIR} to your PATH to run 'ttapi' directly, or invoke '${INSTALLED_BIN}':"
    echo "  export PATH=\"${INSTALL_DIR}:\$PATH\""
    ;;
esac
"${INSTALLED_BIN}" version
`, defaultBase, version)
}

func renderCLIInstallPS1(defaultBase, version string) string {
	return fmt.Sprintf(`$ErrorActionPreference = 'Stop'

$BaseUrl = if ($env:TTAPI_BASE_URL) { $env:TTAPI_BASE_URL } elseif ($env:TTAI_BASE_URL) { $env:TTAI_BASE_URL } else { '%s' }
$InstallDir = if ($env:TTAPI_INSTALL_DIR) { $env:TTAPI_INSTALL_DIR } elseif ($env:TTAI_INSTALL_DIR) { $env:TTAI_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA 'ttapi\bin' }
if ([string]::IsNullOrWhiteSpace($BaseUrl)) {
    throw 'TTAPI_BASE_URL is not configured. Set $env:TTAPI_BASE_URL before running.'
}
$BaseUrl = $BaseUrl.TrimEnd('/')

$Artifact = 'ttapi-windows-amd64.exe'
$BinUrl = "$BaseUrl/cli/downloads/$Artifact"
$SumUrl = "$BinUrl.sha256"

$TempDir = Join-Path ([System.IO.Path]::GetTempPath()) ("ttapi-install-" + [System.Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Force -Path $TempDir | Out-Null

try {
    $TmpBin = Join-Path $TempDir $Artifact
    Write-Host "Downloading $Artifact (%s) from $BaseUrl..."
    Invoke-WebRequest -UseBasicParsing -Uri $BinUrl -OutFile $TmpBin
    $ExpectedRaw = (Invoke-WebRequest -UseBasicParsing -Uri $SumUrl).Content
    $ExpectedSha = ($ExpectedRaw -split '\s+')[0].Trim().ToLowerInvariant()
    if ([string]::IsNullOrWhiteSpace($ExpectedSha)) {
        throw "Empty SHA-256 checksum from $SumUrl"
    }
    $ActualSha = (Get-FileHash -Path $TmpBin -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($ActualSha -ne $ExpectedSha) {
        throw "SHA-256 mismatch (expected $ExpectedSha, got $ActualSha)"
    }
    New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
    $Target = Join-Path $InstallDir 'ttapi.exe'
    Move-Item -Force -Path $TmpBin -Destination $Target

    $UserPath = [Environment]::GetEnvironmentVariable('Path', 'User')
    $Segments = @()
    if ($UserPath) { $Segments = $UserPath -split ';' }
    if ($Segments -notcontains $InstallDir) {
        $NewPath = if ($UserPath) { "$UserPath;$InstallDir" } else { $InstallDir }
        [Environment]::SetEnvironmentVariable('Path', $NewPath, 'User')
        $env:Path = "$env:Path;$InstallDir"
        Write-Host "Added $InstallDir to User PATH."
    }

    Write-Host "Installed ttapi to $Target (SHA-256 verified)."
    & $Target version
} finally {
    Remove-Item -Recurse -Force -ErrorAction SilentlyContinue $TempDir
}
`, defaultBase, version)
}

// compareCLISemver compares two semantic versions (e.g. "1.0.0", "v1.1.0", "1.1.0-rc1").
// Returns (-1/0/1, true) when both versions parse cleanly.
func compareCLISemver(a, b string) (int, bool) {
	pa, oka := parseCLISemver(a)
	pb, okb := parseCLISemver(b)
	if !oka || !okb {
		return 0, false
	}
	for i := 0; i < 3; i++ {
		if pa[i] < pb[i] {
			return -1, true
		}
		if pa[i] > pb[i] {
			return 1, true
		}
	}
	return 0, true
}

func parseCLISemver(raw string) ([3]int, bool) {
	var out [3]int
	s := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "v"))
	if s == "" {
		return out, false
	}
	if idx := strings.IndexAny(s, "+-"); idx >= 0 {
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) == 0 || len(parts) > 3 {
		return out, false
	}
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}
