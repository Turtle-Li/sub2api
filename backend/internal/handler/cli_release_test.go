package handler

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	binPayload := []byte("fake-sub2-darwin-arm64-binary-payload")
	sum := sha256.Sum256(binPayload)
	sumHex := hex.EncodeToString(sum[:])

	require.NoError(t, os.WriteFile(filepath.Join(distDir, "sub2-darwin-arm64"), binPayload, 0o600))
	manifestBytes, err := json.Marshal(cliDistManifestFile{
		Version: "1.2.0",
		Commit:  "abc12345",
		BuiltAt: "2026-12-14T12:00:00Z",
		Artifacts: map[string]cliDistArtifactRec{
			"darwin-arm64": {
				Filename: "sub2-darwin-arm64",
				SHA256:   sumHex,
				Size:     int64(len(binPayload)),
			},
		},
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(distDir, "manifest.json"), manifestBytes, 0o600))
	t.Setenv("SUB2_CLI_DIST_DIR", distDir)

	cfg := &config.Config{}
	cfg.Server.FrontendURL = "https://www.example.com"
	h := NewCLIOAuthHandler(nil, nil, nil, cfg)

	r := gin.New()
	r.GET("/cli/manifest.json", h.Manifest)
	r.GET("/cli/install.sh", h.InstallScriptSH)
	r.GET("/cli/install.ps1", h.InstallScriptPS1)
	r.GET("/cli/downloads/:filename", h.DownloadBinary)

	t.Run("manifest reflects dist artifacts and skill fingerprint", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/cli/manifest.json", nil)
		req.Host = "evil.invalid"
		r.ServeHTTP(w, req)

		require.Equal(t, http.StatusOK, w.Code)
		require.Equal(t, "1.2.0", w.Header().Get("X-Sub2-CLI-Latest"))
		require.Equal(t, CLISkillVersion(), w.Header().Get("X-Sub2-Skill-Version"))

		var got cliPublicManifest
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		require.True(t, got.Available)
		require.Equal(t, "1.2.0", got.LatestVersion)
		require.Equal(t, "https://www.example.com/cli/skill.md", got.SkillURL)
		require.Equal(t, "https://www.example.com/cli/install.sh", got.InstallScripts["sh"])
		bin, ok := got.Binaries["darwin-arm64"]
		require.True(t, ok)
		require.Equal(t, sumHex, bin.SHA256)
		require.Equal(t, "/cli/downloads/sub2-darwin-arm64", bin.URL)
		require.Equal(t, "/cli/downloads/sub2-darwin-arm64.sha256", bin.SHA256URL)
		require.NotContains(t, w.Body.String(), "evil.invalid")
	})

	t.Run("binary and sha256 download honor allowlist", func(t *testing.T) {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/cli/downloads/sub2-darwin-arm64", nil))
		require.Equal(t, http.StatusOK, w.Code)
		require.Equal(t, binPayload, w.Body.Bytes())
		require.Equal(t, sumHex, w.Header().Get("X-Sub2-SHA256"))

		wSum := httptest.NewRecorder()
		r.ServeHTTP(wSum, httptest.NewRequest(http.MethodGet, "/cli/downloads/sub2-darwin-arm64.sha256", nil))
		require.Equal(t, http.StatusOK, wSum.Code)
		require.Contains(t, wSum.Body.String(), sumHex+"  sub2-darwin-arm64")

		wBad := httptest.NewRecorder()
		r.ServeHTTP(wBad, httptest.NewRequest(http.MethodGet, "/cli/downloads/manifest.json", nil))
		require.Equal(t, http.StatusNotFound, wBad.Code)
	})

	t.Run("install scripts embed trusted base URL and sha256 verification", func(t *testing.T) {
		wSH := httptest.NewRecorder()
		r.ServeHTTP(wSH, httptest.NewRequest(http.MethodGet, "/cli/install.sh", nil))
		require.Equal(t, http.StatusOK, wSH.Code)
		require.Contains(t, wSH.Body.String(), "https://www.example.com")
		require.Contains(t, wSH.Body.String(), "SHA-256 mismatch")

		wPS1 := httptest.NewRecorder()
		r.ServeHTTP(wPS1, httptest.NewRequest(http.MethodGet, "/cli/install.ps1", nil))
		require.Equal(t, http.StatusOK, wPS1.Code)
		require.Contains(t, wPS1.Body.String(), "https://www.example.com")
		require.Contains(t, wPS1.Body.String(), "Get-FileHash")
	})

	t.Run("cliReleaseSummary flags update when client is behind", func(t *testing.T) {
		rel, skill := h.cliReleaseSummary(t.Context(), "1.0.0")
		require.Equal(t, true, rel["update_available"])
		require.Equal(t, false, rel["update_required"])
		require.Equal(t, "1.2.0", rel["latest_version"])
		require.Equal(t, CLISkillVersion(), skill["version"])

		relCurrent, _ := h.cliReleaseSummary(t.Context(), "1.2.0")
		require.Equal(t, false, relCurrent["update_available"])
	})
}
