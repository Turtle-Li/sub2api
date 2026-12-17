//go:build embed || unit

package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSharedAssetCache_BlueGreenCrossVersionFallback(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cacheDir := filepath.Join(t.TempDir(), "frontend-assets-cache")

	v1FS := fstest.MapFS{
		"index.html":                {Data: []byte("<html>v1</html>")},
		"logo.svg":                  {Data: []byte("<svg>v1</svg>")},
		"assets/index-AAA11111.js":  {Data: []byte("console.log('v1');")},
		"assets/vendor-SHARED01.js": {Data: []byte("console.log('shared');")},
		"assets/plain.js":           {Data: []byte("plain")},
	}
	v2FS := fstest.MapFS{
		"index.html":                {Data: []byte("<html>v2</html>")},
		"assets/index-BBB22222.js":  {Data: []byte("console.log('v2');")},
		"assets/style-CCC33333.css": {Data: []byte("body{color:#fff}")},
		"assets/vendor-SHARED01.js": {Data: []byte("console.log('shared');")},
	}

	// Blue (v1) starts first and populates the shared cache.
	blueCache := newSharedAssetCache(cacheDir)
	synced, skipped, pruned := blueCache.SyncFromFS(v1FS)
	require.Equal(t, 2, synced)
	require.Equal(t, 0, skipped)
	require.Equal(t, 0, pruned)

	// Green (v2) starts before traffic shift and populates v2 assets while
	// keeping v1 assets and skipping identical shared vendor chunks.
	greenCache := newSharedAssetCache(cacheDir)
	synced, skipped, pruned = greenCache.SyncFromFS(v2FS)
	require.Equal(t, 2, synced)
	require.Equal(t, 1, skipped)
	require.Equal(t, 0, pruned)

	// Unhashed files and index.html must never be copied into shared cache.
	_, err := os.Stat(filepath.Join(cacheDir, "assets", "plain.js"))
	require.True(t, os.IsNotExist(err))

	// During 50/50 canary, Blue (v1) receives a request for Green's (v2) JS chunk.
	serve := func(cache *sharedAssetCache, method, reqPath string) *httptest.ResponseRecorder {
		r := gin.New()
		r.Any("/*filepath", func(c *gin.Context) {
			clean := c.Request.URL.Path[1:]
			if cache.TryServe(c, clean) {
				return
			}
			c.Status(http.StatusNotFound)
		})
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, reqPath, nil)
		r.ServeHTTP(w, req)
		return w
	}

	w := serve(blueCache, http.MethodGet, "/assets/index-BBB22222.js")
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "console.log('v2');", w.Body.String())
	assert.Equal(t, staticAssetsCacheControl, w.Header().Get("Cache-Control"))
	assert.Contains(t, w.Header().Get("Content-Type"), "javascript")

	// After 100% cutover, Green (v2) receives a lazy-chunk request from an older open tab.
	w = serve(greenCache, http.MethodGet, "/assets/index-AAA11111.js")
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "console.log('v1');", w.Body.String())
	assert.Equal(t, staticAssetsCacheControl, w.Header().Get("Cache-Control"))

	// HEAD requests are supported too.
	w = serve(greenCache, http.MethodHead, "/assets/style-CCC33333.css")
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Empty(t, w.Body.String())
	assert.Contains(t, w.Header().Get("Content-Type"), "text/css")

	// Non-GET/HEAD requests are rejected.
	w = serve(greenCache, http.MethodPost, "/assets/index-AAA11111.js")
	assert.Equal(t, http.StatusNotFound, w.Code)
}

func TestSharedAssetCache_PrunesExpiredAndOversizedHistory(t *testing.T) {
	cacheDir := filepath.Join(t.TempDir(), "frontend-assets-cache")
	assetsDir := filepath.Join(cacheDir, "assets")
	require.NoError(t, os.MkdirAll(assetsDir, 0o755))

	now := time.Now()
	oldExpired := filepath.Join(assetsDir, "expired-OLD11111.js")
	oldKeep := filepath.Join(assetsDir, "recent-KEEP2222.js")
	olderOverCap := filepath.Join(assetsDir, "overcap-OLD33333.js")
	staleTmp := filepath.Join(assetsDir, ".asset-leftover")

	require.NoError(t, os.WriteFile(oldExpired, []byte("expired-data"), 0o644))
	require.NoError(t, os.Chtimes(oldExpired, now.Add(-10*24*time.Hour), now.Add(-10*24*time.Hour)))

	require.NoError(t, os.WriteFile(olderOverCap, []byte("12345678901234567890"), 0o644)) // 20 bytes, older
	require.NoError(t, os.Chtimes(olderOverCap, now.Add(-48*time.Hour), now.Add(-48*time.Hour)))

	require.NoError(t, os.WriteFile(oldKeep, []byte("1234567890"), 0o644)) // 10 bytes, newer
	require.NoError(t, os.Chtimes(oldKeep, now.Add(-12*time.Hour), now.Add(-12*time.Hour)))

	require.NoError(t, os.WriteFile(staleTmp, []byte("tmp"), 0o644))
	require.NoError(t, os.Chtimes(staleTmp, now.Add(-2*time.Hour), now.Add(-2*time.Hour)))

	cache := &sharedAssetCache{
		baseDir:  cacheDir,
		maxAge:   7 * 24 * time.Hour,
		maxBytes: 15, // forces oldest historical file (olderOverCap) to be evicted while keeping oldKeep
	}
	curFS := fstest.MapFS{
		"assets/current-CUR44444.js": {Data: []byte("current-release-bundle-very-large-active-file")},
	}

	synced, skipped, pruned := cache.SyncFromFS(curFS)
	assert.Equal(t, 1, synced)
	assert.Equal(t, 0, skipped)
	assert.Equal(t, 3, pruned) // oldExpired + olderOverCap + staleTmp

	_, err := os.Stat(oldExpired)
	assert.True(t, os.IsNotExist(err))
	_, err = os.Stat(olderOverCap)
	assert.True(t, os.IsNotExist(err))
	_, err = os.Stat(staleTmp)
	assert.True(t, os.IsNotExist(err))
	_, err = os.Stat(oldKeep)
	assert.NoError(t, err)
	_, err = os.Stat(filepath.Join(assetsDir, "current-CUR44444.js"))
	assert.NoError(t, err)
}

func TestSharedAssetCache_SecurityGuards(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tmp := t.TempDir()
	cacheDir := filepath.Join(tmp, "frontend-assets-cache")
	assetsDir := filepath.Join(cacheDir, "assets")
	require.NoError(t, os.MkdirAll(assetsDir, 0o755))

	secretFile := filepath.Join(tmp, "secret.txt")
	require.NoError(t, os.WriteFile(secretFile, []byte("top-secret"), 0o644))

	// Place a symlink masquerading as a fingerprinted JS asset.
	symlinkAsset := filepath.Join(assetsDir, "evil-ABCD1234.js")
	require.NoError(t, os.Symlink(secretFile, symlinkAsset))

	// Place an unhashed file directly in assetsDir.
	unhashed := filepath.Join(assetsDir, "plain.js")
	require.NoError(t, os.WriteFile(unhashed, []byte("plain"), 0o644))

	cache := newSharedAssetCache(cacheDir)
	for _, tc := range []struct {
		name      string
		cleanPath string
	}{
		{"symlink rejected", "assets/evil-ABCD1234.js"},
		{"unhashed rejected", "assets/plain.js"},
		{"index html rejected", "index.html"},
		{"traversal rejected", "assets/../secret.txt"},
		{"nested path rejected", "assets/sub/index-ABCD1234.js"},
		{"hidden file rejected", "assets/.asset-ABCD1234.js"},
		{"backslash rejected", `assets\index-ABCD1234.js`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodGet, "/"+tc.cleanPath, nil)
			assert.False(t, cache.TryServe(c, tc.cleanPath))
		})
	}
}

func TestResolveDefaultSharedAssetCacheDir(t *testing.T) {
	t.Run("env override wins", func(t *testing.T) {
		t.Setenv(sharedAssetCacheEnvDir, "/tmp/custom-assets-cache/")
		assert.Equal(t, "/tmp/custom-assets-cache", resolveDefaultSharedAssetCacheDir())
	})

	t.Run("empty when data dir absent", func(t *testing.T) {
		t.Setenv(sharedAssetCacheEnvDir, "")
		origWD, err := os.Getwd()
		require.NoError(t, err)
		t.Cleanup(func() { _ = os.Chdir(origWD) })

		emptyDir := t.TempDir()
		require.NoError(t, os.Chdir(emptyDir))
		assert.Empty(t, resolveDefaultSharedAssetCacheDir())

		require.NoError(t, os.Mkdir(filepath.Join(emptyDir, "data"), 0o755))
		assert.Equal(t, filepath.Join("data", sharedAssetCacheDirName), resolveDefaultSharedAssetCacheDir())
	})
}
