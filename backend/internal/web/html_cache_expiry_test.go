//go:build embed

package web

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestHTMLCacheRejectsRenderStartedBeforeEntryWrite(t *testing.T) {
	cache := NewHTMLCache()
	_, before := cache.snapshot()
	cache.Invalidate()
	_, after := cache.snapshot()
	require.NotEmpty(t, cache.store(after, []byte("new page"), []byte(`{"shop_entry_enabled":false}`)))
	require.Empty(t, cache.store(before, []byte("old page"), []byte(`{"shop_entry_enabled":true}`)))
	require.Equal(t, "new page", string(cache.Get().Content))
}

func TestHTMLCacheExpiresInjectedSettingsFromPeerUpdates(t *testing.T) {
	cache := NewHTMLCache()
	cache.SetBaseHTML([]byte("app"))
	cache.store(0, []byte("checkout disabled"), []byte(`{"payment_enabled":false}`))
	old := cache.Get()
	require.NotNil(t, old)
	// Advance the stored deadline without a wall-clock sleep or local callback.
	cache.expiresAt = time.Now().Add(-time.Second)
	require.Nil(t, cache.Get())
	cache.store(0, []byte("checkout enabled"), []byte(`{"payment_enabled":true}`))
	fresh := cache.Get()
	require.NotNil(t, fresh)
	require.Equal(t, "checkout enabled", string(fresh.Content))
	require.NotEqual(t, old.ETag, fresh.ETag)
}
