package handler

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestCompareCLISemver(t *testing.T) {
	cases := []struct {
		a, b string
		want int
		ok   bool
	}{
		{"1.0.0", "1.1.0", -1, true},
		{"1.1.0", "1.1.0", 0, true},
		{"v1.2.0", "1.1.9", 1, true},
		{"1.1.0-rc1", "1.1.0", 0, true},
		{"invalid", "1.1.0", 0, false},
		{"", "1.1.0", 0, false},
	}
	for _, tc := range cases {
		got, ok := compareCLISemver(tc.a, tc.b)
		require.Equal(t, tc.ok, ok, "a=%q b=%q", tc.a, tc.b)
		require.Equal(t, tc.want, got, "a=%q b=%q", tc.a, tc.b)
	}
}

func TestCLIReleaseManifestDownloadAndInstallScripts(t *testing.T) {
	gin.SetMode(gin.TestMode)

	distDir := t.TempDir()
	binPayload := []byte("fake-ttapi-darwin-arm64-binary-payload")
	sum := sha256.Sum256(binPayload)
	sumHex := hex.EncodeToString(sum[:])

	require.NoError(t, os.WriteFile(filepath.Join(distDir, "ttapi-darwin-arm64"), binPayload, 0o600))
	manifestBytes, err := json.Marshal(cliDistManifestFile{
		Version: "2.3.0",
		Commit:  "abc12345",
		BuiltAt: "2026-12-14T12:00:00Z",
		Artifacts: map[string]cliDistArtifactRec{
			"darwin-arm64": {
				Filename: "ttapi-darwin-arm64",
				SHA256:   sumHex,
				Size:     int64(len(binPayload)),
			},
		},
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(distDir, "manifest.json"), manifestBytes, 0o600))
	t.Setenv("TTAPI_CLI_DIST_DIR", distDir)

	cfg := &config.Config{}
	cfg.Server.FrontendURL = "https://www.example.com"
	h := NewCLIOAuthHandler(nil, nil, nil, cfg)
	skillSum := sha256.Sum256([]byte(strings.ReplaceAll(cliSkillMarkdown, "<TTAPI_BASE_URL>", cfg.Server.FrontendURL)))
	wantSkillVersion := hex.EncodeToString(skillSum[:6])

	r := gin.New()
	r.GET("/cli/manifest.json", h.Manifest)
	r.GET("/cli/install.sh", h.InstallScriptSH)
	r.GET("/cli/install.ps1", h.InstallScriptPS1)
	r.GET("/cli/downloads/:filename", h.DownloadBinary)

	t.Run("manifest reflects dist artifacts and skill fingerprint without legacy headers", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/cli/manifest.json", nil)
		req.Host = "evil.invalid"
		r.ServeHTTP(w, req)

		require.Equal(t, http.StatusOK, w.Code)
		require.Equal(t, "2.3.0", w.Header().Get("X-TTAPI-CLI-Latest"))
		require.Equal(t, "2.2.3", w.Header().Get("X-TTAPI-CLI-Min-Version"))
		require.Equal(t, wantSkillVersion, w.Header().Get("X-TTAPI-Skill-Version"))
		require.Empty(t, w.Header().Get("X-TTAI-CLI-Latest"))
		require.Empty(t, w.Header().Get("X-Sub2-CLI-Latest"))
		require.Empty(t, w.Header().Get("X-Sub2-Skill-Version"))

		var got cliPublicManifest
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		require.True(t, got.Available)
		require.Equal(t, "2.3.0", got.LatestVersion)
		require.Equal(t, "2.2.3", got.MinVersion)
		require.Equal(t, "https://www.example.com/cli/skill.md", got.SkillURL)
		require.Equal(t, "https://www.example.com/cli/install.sh", got.InstallScripts["sh"])
		bin, ok := got.Binaries["darwin-arm64"]
		require.True(t, ok)
		require.Equal(t, sumHex, bin.SHA256)
		require.Equal(t, "/cli/downloads/ttapi-darwin-arm64", bin.URL)
		require.Equal(t, "/cli/downloads/ttapi-darwin-arm64.sha256", bin.SHA256URL)
		require.NotContains(t, w.Body.String(), "evil.invalid")
		require.NotContains(t, w.Body.String(), "sub2")
	})

	t.Run("manifest emits legacy headers for legacy ttai and sub2 clients", func(t *testing.T) {
		wTTAI := httptest.NewRecorder()
		reqTTAI := httptest.NewRequest(http.MethodGet, "/cli/manifest.json", nil)
		reqTTAI.Header.Set("X-TTAI-CLI-Version", "2.2.0")
		r.ServeHTTP(wTTAI, reqTTAI)
		require.Equal(t, http.StatusOK, wTTAI.Code)
		require.Equal(t, "2.3.0", wTTAI.Header().Get("X-TTAPI-CLI-Latest"))
		require.Equal(t, "2.3.0", wTTAI.Header().Get("X-TTAI-CLI-Latest"))
		require.Equal(t, "2.2.3", wTTAI.Header().Get("X-TTAI-CLI-Min-Version"))
		require.Equal(t, wantSkillVersion, wTTAI.Header().Get("X-TTAI-Skill-Version"))
		require.Empty(t, wTTAI.Header().Get("X-Sub2-CLI-Latest"))

		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/cli/manifest.json", nil)
		req.Header.Set("X-Sub2-CLI-Version", "1.0.0")
		r.ServeHTTP(w, req)

		require.Equal(t, http.StatusOK, w.Code)
		require.Equal(t, "2.3.0", w.Header().Get("X-TTAPI-CLI-Latest"))
		require.Equal(t, "2.3.0", w.Header().Get("X-Sub2-CLI-Latest"))
		require.Equal(t, "2.2.3", w.Header().Get("X-Sub2-CLI-Min-Version"))
		require.Equal(t, wantSkillVersion, w.Header().Get("X-Sub2-Skill-Version"))
	})

	t.Run("binary and sha256 download honor allowlist and legacy aliases", func(t *testing.T) {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/cli/downloads/ttapi-darwin-arm64", nil))
		require.Equal(t, http.StatusOK, w.Code)
		require.Equal(t, binPayload, w.Body.Bytes())
		require.Equal(t, sumHex, w.Header().Get("X-TTAPI-SHA256"))
		require.Empty(t, w.Header().Get("X-TTAI-SHA256"))
		require.Empty(t, w.Header().Get("X-Sub2-SHA256"))

		wSum := httptest.NewRecorder()
		r.ServeHTTP(wSum, httptest.NewRequest(http.MethodGet, "/cli/downloads/ttapi-darwin-arm64.sha256", nil))
		require.Equal(t, http.StatusOK, wSum.Code)
		require.Contains(t, wSum.Body.String(), sumHex+"  ttapi-darwin-arm64")

		// Legacy ttai download alias seamlessly serves the new TTAPI binary.
		wLegacyTTAI := httptest.NewRecorder()
		r.ServeHTTP(wLegacyTTAI, httptest.NewRequest(http.MethodGet, "/cli/downloads/ttai-darwin-arm64", nil))
		require.Equal(t, http.StatusOK, wLegacyTTAI.Code)
		require.Equal(t, binPayload, wLegacyTTAI.Body.Bytes())
		require.Equal(t, sumHex, wLegacyTTAI.Header().Get("X-TTAPI-SHA256"))
		require.Equal(t, sumHex, wLegacyTTAI.Header().Get("X-TTAI-SHA256"))

		wLegacyTTAISum := httptest.NewRecorder()
		r.ServeHTTP(wLegacyTTAISum, httptest.NewRequest(http.MethodGet, "/cli/downloads/ttai-darwin-arm64.sha256", nil))
		require.Equal(t, http.StatusOK, wLegacyTTAISum.Code)
		require.Contains(t, wLegacyTTAISum.Body.String(), sumHex+"  ttai-darwin-arm64")

		// Legacy sub2 download alias seamlessly serves the new TTAPI binary for old installers/clients.
		wLegacy := httptest.NewRecorder()
		r.ServeHTTP(wLegacy, httptest.NewRequest(http.MethodGet, "/cli/downloads/sub2-darwin-arm64", nil))
		require.Equal(t, http.StatusOK, wLegacy.Code)
		require.Equal(t, binPayload, wLegacy.Body.Bytes())
		require.Equal(t, sumHex, wLegacy.Header().Get("X-Sub2-SHA256"))

		wLegacySum := httptest.NewRecorder()
		r.ServeHTTP(wLegacySum, httptest.NewRequest(http.MethodGet, "/cli/downloads/sub2-darwin-arm64.sha256", nil))
		require.Equal(t, http.StatusOK, wLegacySum.Code)
		require.Contains(t, wLegacySum.Body.String(), sumHex+"  sub2-darwin-arm64")

		wBad := httptest.NewRecorder()
		r.ServeHTTP(wBad, httptest.NewRequest(http.MethodGet, "/cli/downloads/manifest.json", nil))
		require.Equal(t, http.StatusNotFound, wBad.Code)
	})

	t.Run("install scripts embed trusted base URL, sha256 verification, and zero sub2 text", func(t *testing.T) {
		wSH := httptest.NewRecorder()
		r.ServeHTTP(wSH, httptest.NewRequest(http.MethodGet, "/cli/install.sh", nil))
		require.Equal(t, http.StatusOK, wSH.Code)
		require.Contains(t, wSH.Body.String(), "https://www.example.com")
		require.Contains(t, wSH.Body.String(), "SHA-256 mismatch")
		require.NotContains(t, wSH.Body.String(), "sub2")
		require.NotContains(t, wSH.Body.String(), "SUB2")

		wPS1 := httptest.NewRecorder()
		r.ServeHTTP(wPS1, httptest.NewRequest(http.MethodGet, "/cli/install.ps1", nil))
		require.Equal(t, http.StatusOK, wPS1.Code)
		require.Contains(t, wPS1.Body.String(), "https://www.example.com")
		require.Contains(t, wPS1.Body.String(), "Get-FileHash")
		require.NotContains(t, wPS1.Body.String(), "sub2")
		require.NotContains(t, wPS1.Body.String(), "SUB2")
	})

	t.Run("cliReleaseSummary flags update when client is behind", func(t *testing.T) {
		relRequired, skill := h.cliReleaseSummary(t.Context(), "2.2.2")
		require.Equal(t, true, relRequired["update_available"])
		require.Equal(t, true, relRequired["update_required"])
		require.Equal(t, "2.2.3", relRequired["min_version"])
		require.Equal(t, "2.3.0", relRequired["latest_version"])
		require.Equal(t, "ttapi update", relRequired["update_command"])
		require.Equal(t, "ttapi guide", skill["guide_command"])
		require.Equal(t, wantSkillVersion, skill["version"])

		relOptional, _ := h.cliReleaseSummary(t.Context(), "2.2.3")
		require.Equal(t, true, relOptional["update_available"])
		require.Equal(t, false, relOptional["update_required"])

		relCurrent, _ := h.cliReleaseSummary(t.Context(), "2.3.0")
		require.Equal(t, false, relCurrent["update_available"])
		require.Equal(t, false, relCurrent["update_required"])
	})
}

func TestCLILatestVersionFallbackMatchesCLIVersionFile(t *testing.T) {
	versionPath := filepath.Join("..", "..", "..", "cli", "VERSION")
	raw, err := os.ReadFile(versionPath)
	if os.IsNotExist(err) {
		t.Skip("cli/VERSION not present in isolated backend checkout")
	}
	require.NoError(t, err)
	cliVersion := strings.TrimSpace(string(raw))
	require.Equal(t, cliVersion, CLILatestVersionFallback, "CLILatestVersionFallback must stay synced with cli/VERSION")

	cmp, ok := compareCLISemver(CLILatestVersionFallback, CLIMinSupportedVersion)
	require.True(t, ok, "invalid CLI semver constants")
	require.GreaterOrEqual(t, cmp, 0, "CLILatestVersionFallback must be >= CLIMinSupportedVersion")
}
