//go:build unit

package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLibraryEnvironment(t *testing.T) {
	resetViperWithJWTSecret(t)
	t.Setenv("LIBRARY_ENABLED", "true")
	t.Setenv("LIBRARY_CATALOG_BASE_URL", "https://example.org/catalog")
	t.Setenv("LIBRARY_MEDIA_BASE_URL", "https://example.org/media")
	t.Setenv("LIBRARY_LOCAL_DIR", "fixtures")
	t.Setenv("LIBRARY_CACHE_TTL_SECONDS", "45")
	t.Setenv("LIBRARY_HTTP_TIMEOUT_SEC", "9")
	cfg, err := Load()
	require.NoError(t, err)
	require.Equal(t, LibraryConfig{Enabled: true, CatalogBaseURL: "https://example.org/catalog", MediaBaseURL: "https://example.org/media", LocalDir: "fixtures", CacheTTLSeconds: 45, HTTPTimeoutSec: 9}, cfg.Library)
}
