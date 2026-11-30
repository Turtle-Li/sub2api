//go:build embed

package web

import (
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"time"
)

// A peer node or an operator can update settings without this process's local
// callback. Bound injected-config staleness so checkout enablement converges.
const injectedSettingsCacheTTL = 30 * time.Second

// HTMLCache manages the cached index.html with injected settings
type HTMLCache struct {
	mu              sync.RWMutex
	cachedHTML      []byte
	etag            string
	baseHTMLHash    string // Hash of the original index.html (immutable after build)
	settingsVersion uint64 // Incremented when settings change
	expiresAt       time.Time
}

// CachedHTML represents the cache state
type CachedHTML struct {
	Content []byte
	ETag    string
}

// NewHTMLCache creates a new HTML cache instance
func NewHTMLCache() *HTMLCache {
	return &HTMLCache{}
}

// SetBaseHTML initializes the cache with the base HTML template
func (c *HTMLCache) SetBaseHTML(baseHTML []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()

	hash := sha256.Sum256(baseHTML)
	c.baseHTMLHash = hex.EncodeToString(hash[:8]) // First 8 bytes for brevity
}

// Invalidate marks the cache as stale
func (c *HTMLCache) Invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.settingsVersion++
	c.cachedHTML = nil
	c.etag = ""
}

// Get returns the cached HTML or nil if cache is stale
func (c *HTMLCache) Get() *CachedHTML {
	cached, _ := c.snapshot()
	return cached
}

func (c *HTMLCache) snapshot() (*CachedHTML, uint64) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if c.cachedHTML == nil || !time.Now().Before(c.expiresAt) {
		return nil, c.settingsVersion
	}
	return &CachedHTML{
		Content: c.cachedHTML,
		ETag:    c.etag,
	}, c.settingsVersion
}

// store publishes only a render started in the current cache generation.
func (c *HTMLCache) store(version uint64, html []byte, settingsJSON []byte) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if version != c.settingsVersion {
		return ""
	}

	c.cachedHTML = html
	c.etag = c.generateETag(settingsJSON)
	c.expiresAt = time.Now().Add(injectedSettingsCacheTTL)
	return c.etag
}

// generateETag creates an ETag from base HTML hash + settings hash
func (c *HTMLCache) generateETag(settingsJSON []byte) string {
	settingsHash := sha256.Sum256(settingsJSON)
	return `"` + c.baseHTMLHash + "-" + hex.EncodeToString(settingsHash[:8]) + `"`
}
