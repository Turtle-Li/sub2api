//go:build unit

package service

import (
	"crypto/sha256"
	"testing"
	"time"
)

// A manual refresh (force=true) must not be answered from the antigravity usage cache: an
// account upgraded or reset upstream otherwise keeps showing old figures for the cache TTL.
func TestCachedAntigravityUsage_ForceSkipsFreshCache(t *testing.T) {
	s := &AccountUsageService{cache: NewUsageCache()}
	resetsAt := time.Now().Add(2 * time.Hour)
	stored := &UsageInfo{FiveHour: &UsageProgress{ResetsAt: &resetsAt}}
	tokenHash := sha256.Sum256([]byte("test-token"))
	s.cache.antigravityCache.Store(int64(6), &antigravityUsageCache{accessTokenHash: tokenHash, usageInfo: stored, timestamp: time.Now()})

	usage, ok := s.cachedAntigravityUsage(6, tokenHash, false)
	if !ok || usage == nil || usage.FiveHour == nil {
		t.Fatal("fresh cache should answer a normal query")
	}
	if usage == stored || usage.FiveHour == stored.FiveHour {
		t.Fatal("cache reads must not share the mutable usage or window")
	}
	if usage.FiveHour.ResetsAt == nil || !usage.FiveHour.ResetsAt.Equal(resetsAt) {
		t.Fatal("cache read must retain the reset time")
	}
	if usage.FiveHour.RemainingSeconds <= 0 {
		t.Fatalf("remaining seconds should be recalculated, got %d", usage.FiveHour.RemainingSeconds)
	}
	if stored.FiveHour.RemainingSeconds != 0 {
		t.Fatal("recalculating remaining seconds must not mutate the cached window")
	}
	if usage, ok := s.cachedAntigravityUsage(6, tokenHash, true); ok || usage != nil {
		t.Fatalf("a forced query must skip the cache")
	}
}

func TestCachedAntigravityUsage_ExpiredOrMissing(t *testing.T) {
	s := &AccountUsageService{cache: NewUsageCache()}
	if _, ok := s.cachedAntigravityUsage(7, [sha256.Size]byte{}, false); ok {
		t.Fatalf("missing entry must miss")
	}
	s.cache.antigravityCache.Store(int64(7), &antigravityUsageCache{usageInfo: &UsageInfo{}, timestamp: time.Now().Add(-time.Hour)})
	if _, ok := s.cachedAntigravityUsage(7, [sha256.Size]byte{}, false); ok {
		t.Fatalf("expired entry must miss")
	}
}

func TestCachedAntigravityUsage_TokenRotationIsolatesFreshAndStaleReads(t *testing.T) {
	s := &AccountUsageService{cache: NewUsageCache()}
	const accountID = int64(8)
	oldHash := sha256.Sum256([]byte("previous-token"))
	newHash := sha256.Sum256([]byte("rotated-token"))
	resetsAt := time.Now().Add(time.Hour)
	stored := &UsageInfo{Source: "upstream", FiveHour: &UsageProgress{ResetsAt: &resetsAt}}
	s.cache.antigravityCache.Store(accountID, &antigravityUsageCache{accessTokenHash: oldHash, usageInfo: stored, timestamp: time.Now()})

	if got, ok := s.cachedAntigravityUsage(accountID, newHash, false); ok || got != nil {
		t.Fatal("rotated token must miss the fresh cache")
	}
	if got, ok := s.staleAntigravityUsage(accountID, newHash, "refreshing"); ok || got != nil {
		t.Fatal("rotated token must not see stale data from the old credentials")
	}
	fresh, ok := s.cachedAntigravityUsage(accountID, oldHash, false)
	if !ok {
		t.Fatal("matching token should see a fresh hit")
	}
	fresh.FiveHour.RemainingSeconds = -999
	stale, ok := s.staleAntigravityUsage(accountID, oldHash, "refreshing")
	if !ok || stale.Source != "snapshot" || stale.SnapshotRefreshState != "refreshing" || stale.FiveHour.RemainingSeconds <= 0 {
		t.Fatalf("unexpected snapshot: %+v", stale)
	}
	if stored.Source != "upstream" || stored.SnapshotRefreshState != "" || stored.FiveHour.RemainingSeconds != 0 {
		t.Fatal("fresh and stale copy-on-read mutations must not modify shared cache state")
	}
}
