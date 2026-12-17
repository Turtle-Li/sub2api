//go:build embed || unit

package web

import (
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	sharedAssetCacheEnvDir     = "SUB2API_FRONTEND_ASSET_CACHE_DIR"
	sharedAssetCacheDirName    = "frontend-assets-cache"
	sharedAssetCacheSubdir     = "assets"
	sharedAssetCacheTmpPrefix  = ".asset-"
	sharedAssetDefaultMaxAge   = 7 * 24 * time.Hour
	sharedAssetDefaultMaxBytes = 256 << 20 // 256 MiB cap for historical assets
	sharedAssetStaleTmpAge     = time.Hour
)

// sharedAssetCache maintains a cross-slot shared directory of immutable
// Vite content-hashed frontend assets (e.g. assets/index-BeI4Y7Ua.js).
//
// During blue/green canary releases (5% -> 25% -> 50% -> 100%) and after cutover,
// both slots share /app/data so either slot can serve the other slot's hashed
// JS/CSS/media chunks with HTTP 200 instead of 404, preventing SPA white screens.
type sharedAssetCache struct {
	baseDir  string
	maxAge   time.Duration
	maxBytes int64
}

func resolveDefaultSharedAssetCacheDir() string {
	if override := strings.TrimSpace(os.Getenv(sharedAssetCacheEnvDir)); override != "" {
		return filepath.Clean(override)
	}
	info, err := os.Stat("data")
	if err != nil || !info.IsDir() {
		return ""
	}
	return filepath.Join("data", sharedAssetCacheDirName)
}

func newSharedAssetCache(baseDir string) *sharedAssetCache {
	trimmed := strings.TrimSpace(baseDir)
	if trimmed == "" {
		return nil
	}
	return &sharedAssetCache{
		baseDir:  filepath.Clean(trimmed),
		maxAge:   sharedAssetDefaultMaxAge,
		maxBytes: sharedAssetDefaultMaxBytes,
	}
}

// isSafeSharedFingerprintedAssetPath strictly allows single-level fingerprinted
// files under assets/ (e.g. "assets/index-BeI4Y7Ua.js") and rejects traversal,
// nested paths, hidden files, index.html, and unhashed assets.
func isSafeSharedFingerprintedAssetPath(cleanPath string) bool {
	trimmed := strings.TrimPrefix(cleanPath, "/")
	if !strings.HasPrefix(trimmed, sharedAssetCacheSubdir+"/") {
		return false
	}
	if strings.Contains(trimmed, "\\") || strings.ContainsRune(trimmed, '\x00') {
		return false
	}
	name := strings.TrimPrefix(trimmed, sharedAssetCacheSubdir+"/")
	if name == "" || strings.Contains(name, "/") || strings.HasPrefix(name, ".") || strings.Contains(name, "..") {
		return false
	}
	if path.Clean(trimmed) != trimmed {
		return false
	}
	return isFingerprintedEmbeddedAssetPath(trimmed)
}

// SyncFromFS atomically copies fingerprinted assets from distFS into the shared
// cache directory, touches already-present files to refresh retention, and
// prunes expired or oversized historical assets from previous releases.
// Failures are logged and never block application startup.
func (c *sharedAssetCache) SyncFromFS(distFS fs.FS) (synced, skipped, pruned int) {
	if c == nil || c.baseDir == "" || distFS == nil {
		return 0, 0, 0
	}
	started := time.Now()
	assetsDir := filepath.Join(c.baseDir, sharedAssetCacheSubdir)
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		slog.Warn("frontend shared asset cache unavailable", "dir", assetsDir, "error", err)
		return 0, 0, 0
	}

	entries, err := fs.ReadDir(distFS, sharedAssetCacheSubdir)
	if err != nil {
		slog.Warn("frontend shared asset cache read embedded assets failed", "error", err)
		return 0, 0, 0
	}

	now := time.Now()
	activeSet := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		relPath := sharedAssetCacheSubdir + "/" + name
		if !isSafeSharedFingerprintedAssetPath(relPath) {
			continue
		}
		activeSet[name] = struct{}{}

		info, err := entry.Info()
		if err != nil {
			continue
		}

		dstPath := filepath.Join(assetsDir, name)
		if existing, statErr := os.Lstat(dstPath); statErr == nil && existing.Mode().IsRegular() && existing.Size() == info.Size() {
			_ = os.Chtimes(dstPath, now, now)
			skipped++
			continue
		}

		if err := copyEmbeddedAssetAtomic(distFS, relPath, assetsDir, dstPath, now); err != nil {
			slog.Warn("frontend shared asset cache sync file failed", "asset", relPath, "error", err)
			continue
		}
		synced++
	}

	pruned = c.pruneStale(assetsDir, activeSet, now)
	slog.Info("frontend shared asset cache synced",
		"dir", assetsDir,
		"synced", synced,
		"skipped", skipped,
		"pruned", pruned,
		"elapsed_ms", time.Since(started).Milliseconds(),
	)
	return synced, skipped, pruned
}

func copyEmbeddedAssetAtomic(distFS fs.FS, relPath, assetsDir, dstPath string, modTime time.Time) error {
	src, err := distFS.Open(relPath)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()

	tmpFile, err := os.CreateTemp(assetsDir, sharedAssetCacheTmpPrefix+"*")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := io.Copy(tmpFile, src); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Chmod(0o644); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	_ = os.Chtimes(tmpPath, modTime, modTime)
	if err := os.Rename(tmpPath, dstPath); err != nil {
		return err
	}
	cleanupTmp = false
	return nil
}

type staleAssetEntry struct {
	path    string
	size    int64
	modTime time.Time
}

func (c *sharedAssetCache) pruneStale(assetsDir string, activeSet map[string]struct{}, now time.Time) int {
	entries, err := os.ReadDir(assetsDir)
	if err != nil {
		return 0
	}

	maxAge := c.maxAge
	if maxAge <= 0 {
		maxAge = sharedAssetDefaultMaxAge
	}
	maxBytes := c.maxBytes
	if maxBytes <= 0 {
		maxBytes = sharedAssetDefaultMaxBytes
	}

	pruned := 0
	var retained []staleAssetEntry
	var retainedBytes int64

	for _, entry := range entries {
		name := entry.Name()
		fullPath := filepath.Join(assetsDir, name)
		info, err := os.Lstat(fullPath)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}

		if strings.HasPrefix(name, sharedAssetCacheTmpPrefix) {
			if now.Sub(info.ModTime()) > sharedAssetStaleTmpAge {
				if os.Remove(fullPath) == nil {
					pruned++
				}
			}
			continue
		}

		if _, active := activeSet[name]; active {
			continue
		}

		if now.Sub(info.ModTime()) > maxAge {
			if os.Remove(fullPath) == nil {
				pruned++
			}
			continue
		}

		retained = append(retained, staleAssetEntry{
			path:    fullPath,
			size:    info.Size(),
			modTime: info.ModTime(),
		})
		retainedBytes += info.Size()
	}

	if retainedBytes > maxBytes {
		sort.Slice(retained, func(i, j int) bool {
			return retained[i].modTime.Before(retained[j].modTime)
		})
		for _, item := range retained {
			if retainedBytes <= maxBytes {
				break
			}
			if os.Remove(item.path) == nil {
				retainedBytes -= item.size
				pruned++
			}
		}
	}

	return pruned
}

// TryServe serves a fingerprinted asset from the shared multi-release cache when
// it is absent from the current container's embedded distFS.
func (c *sharedAssetCache) TryServe(ctx *gin.Context, cleanPath string) bool {
	if c == nil || c.baseDir == "" || ctx == nil {
		return false
	}
	if ctx.Request.Method != http.MethodGet && ctx.Request.Method != http.MethodHead {
		return false
	}
	if !isSafeSharedFingerprintedAssetPath(cleanPath) {
		return false
	}

	name := strings.TrimPrefix(strings.TrimPrefix(cleanPath, "/"), sharedAssetCacheSubdir+"/")
	fullPath := filepath.Join(c.baseDir, sharedAssetCacheSubdir, name)
	info, err := os.Lstat(fullPath)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}

	file, err := os.Open(fullPath)
	if err != nil {
		return false
	}
	defer func() { _ = file.Close() }()

	fileInfo, err := file.Stat()
	if err != nil || !fileInfo.Mode().IsRegular() {
		return false
	}

	applyStaticAssetCacheHeaders(ctx.Writer.Header(), cleanPath)
	http.ServeContent(ctx.Writer, ctx.Request, fileInfo.Name(), fileInfo.ModTime(), file)
	ctx.Abort()
	return true
}
