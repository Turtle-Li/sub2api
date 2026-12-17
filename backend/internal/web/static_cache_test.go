//go:build unit

package web

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsFingerprintedEmbeddedAssetPath(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		path string
		want bool
	}{
		{name: "fingerprinted_js", path: "assets/index-AbCd1234.js", want: true},
		{name: "fingerprinted_css", path: "assets/app-a1B2c3D4.css", want: true},
		{name: "fingerprinted_url_safe_hash", path: "assets/app-aB1-2_Cd.css", want: true},
		{name: "nested_fingerprinted_asset", path: "assets/vendor/chunk-AbCd1234.js", want: true},
		{name: "leading_slash_fingerprinted_asset", path: "/assets/index-AbCd1234.js", want: true},
		{name: "unhashed_asset", path: "assets/index.js", want: false},
		{name: "short_suffix", path: "assets/index-abc123.js", want: false},
		{name: "logo", path: "logo.png", want: false},
		{name: "favicon", path: "favicon.ico", want: false},
		{name: "fingerprint_outside_assets", path: "downloads/index-AbCd1234.js", want: false},
		{name: "index_html", path: "index.html", want: false},
		{name: "spa_route", path: "dashboard", want: false},
		{name: "assets_prefix_only", path: "assets", want: false},
		{name: "similar_name", path: "assets-backup/x.js", want: false},
		{name: "empty", path: "", want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, isFingerprintedEmbeddedAssetPath(tc.path))
		})
	}
}

func TestIsEmbeddedFrontendAssetPath(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		path string
		want bool
	}{
		{name: "asset_file", path: "assets/index-AbCd1234.js", want: true},
		{name: "nested_asset_file", path: "/assets/vendor/chunk.js", want: true},
		{name: "asset_directory", path: "assets", want: true},
		{name: "asset_directory_with_slash", path: "/assets/", want: true},
		{name: "legacy_brand_media_path", path: "brand-media/dashboard-hero-bg.webp", want: true},
		{name: "legacy_cli_showcase_path", path: "/cli-showcase/scene-video.webp", want: true},
		{name: "spa_route", path: "subscriptions", want: false},
		{name: "similar_prefix", path: "assets-backup/chunk.js", want: false},
		{name: "empty", path: "", want: false},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, isEmbeddedFrontendAssetPath(tc.path))
		})
	}
}

func TestApplyStaticAssetCacheHeaders(t *testing.T) {
	t.Parallel()

	t.Run("sets_immutable_cache_for_fingerprinted_asset", func(t *testing.T) {
		t.Parallel()
		header := make(http.Header)
		applyStaticAssetCacheHeaders(header, "assets/index-AbCd1234.js")
		assert.Equal(t, staticAssetsCacheControl, header.Get("Cache-Control"))
	})

	t.Run("sets_immutable_cache_for_fingerprinted_media", func(t *testing.T) {
		t.Parallel()
		for _, path := range []string{"assets/scene-video-AbCd1234.webp", "assets/auth-ambient-a1B2c3D4.mp4", "assets/brand-mark-9zY8x7W6.svg"} {
			header := make(http.Header)
			applyStaticAssetCacheHeaders(header, path)
			assert.Equal(t, staticAssetsCacheControl, header.Get("Cache-Control"), path)
		}
	})

	t.Run("sets_medium_ttl_cache_for_public_static_media", func(t *testing.T) {
		t.Parallel()
		for _, path := range []string{"logo.svg", "/logo.svg", "cli-showcase/scene-video.webp", "brand-media/dashboard-hero-bg.webp"} {
			header := make(http.Header)
			applyStaticAssetCacheHeaders(header, path)
			assert.Equal(t, publicStaticMediaCacheControl, header.Get("Cache-Control"), path)
		}
	})

	for _, path := range []string{"assets/index.js", "logo.png", "favicon.ico", "index.html"} {
		path := path
		t.Run("skips_"+path, func(t *testing.T) {
			t.Parallel()
			header := make(http.Header)
			applyStaticAssetCacheHeaders(header, path)
			assert.Empty(t, header.Get("Cache-Control"))
		})
	}

	t.Run("nil_header_is_noop", func(t *testing.T) {
		t.Parallel()
		assert.NotPanics(t, func() {
			applyStaticAssetCacheHeaders(nil, "assets/index-AbCd1234.js")
		})
	})
}
