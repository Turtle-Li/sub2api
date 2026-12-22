//go:build embed || unit

package web

import (
	"net/http"
	"path"
	"strings"
)

// Vite emits content-hashed filenames under assets/, so the backend can apply
// immutable caching without relying on a reverse proxy to classify paths.
const staticAssetsCacheControl = "public, max-age=31536000, immutable"

// missingAssetCacheControl prevents browsers and CDNs from caching a 404 for a
// missing file under assets/ during a blue-green or process-level version switch.
const missingAssetCacheControl = "no-store"

// Unhashed public media/icon assets (e.g. default SVG favicon or legacy public
// media URLs) can safely be cached at the browser and CDN edge (such as
// Cloudflare orange-cloud) with a 24h freshness window + 7d SWR revalidation.
const publicStaticMediaCacheControl = "public, max-age=86400, stale-while-revalidate=604800"

// isEmbeddedFrontendAssetPath reports whether a URL belongs to the frontend
// asset namespace. Missing files in this namespace must stay 404s instead of
// being rewritten to the SPA entrypoint, otherwise stale chunk URLs receive
// HTML with JavaScript cache headers.
func isEmbeddedFrontendAssetPath(cleanPath string) bool {
	cleanPath = strings.TrimPrefix(cleanPath, "/")
	return cleanPath == "assets" ||
		strings.HasPrefix(cleanPath, "assets/") ||
		cleanPath == "brand-media" ||
		strings.HasPrefix(cleanPath, "brand-media/") ||
		cleanPath == "cli-showcase" ||
		strings.HasPrefix(cleanPath, "cli-showcase/")
}

// isFingerprintedEmbeddedAssetPath reports whether a cleaned URL path refers to
// a Vite asset whose filename contains the default eight-character build hash.
func isFingerprintedEmbeddedAssetPath(cleanPath string) bool {
	cleanPath = strings.TrimPrefix(cleanPath, "/")
	if !strings.HasPrefix(cleanPath, "assets/") {
		return false
	}

	filename := path.Base(cleanPath)
	extension := path.Ext(filename)
	stem := strings.TrimSuffix(filename, extension)
	const fingerprintLength = 8
	delimiterIndex := len(stem) - fingerprintLength - 1
	if extension == "" || delimiterIndex < 1 || stem[delimiterIndex] != '-' {
		return false
	}

	// Vite hashes use URL-safe characters and are stable for immutable caching.
	fingerprint := stem[delimiterIndex+1:]
	for _, char := range fingerprint {
		if (char >= 'a' && char <= 'z') ||
			(char >= 'A' && char <= 'Z') ||
			(char >= '0' && char <= '9') ||
			char == '_' || char == '-' {
			continue
		}
		return false
	}
	return true
}

// isCacheablePublicStaticMediaPath reports whether an unhashed embedded file is
// a stable public icon/media asset suitable for medium-TTL browser + CDN caching.
func isCacheablePublicStaticMediaPath(cleanPath string) bool {
	cleanPath = strings.TrimPrefix(cleanPath, "/")
	if cleanPath == "logo.svg" {
		return true
	}
	return strings.HasPrefix(cleanPath, "cli-showcase/") ||
		strings.HasPrefix(cleanPath, "brand-media/")
}

// applyStaticAssetCacheHeaders sets Cache-Control for long-cacheable static paths.
// index.html / SPA routes must keep no-cache and are not handled here.
func applyStaticAssetCacheHeaders(header http.Header, cleanPath string) {
	if header == nil {
		return
	}
	if isFingerprintedEmbeddedAssetPath(cleanPath) {
		header.Set("Cache-Control", staticAssetsCacheControl)
		return
	}
	if isCacheablePublicStaticMediaPath(cleanPath) {
		header.Set("Cache-Control", publicStaticMediaCacheControl)
	}
}
