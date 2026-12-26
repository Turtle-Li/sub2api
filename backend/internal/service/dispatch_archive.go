package service

import (
	"maps"
	"slices"
	"strings"
	"time"
)

// Retention can be extended by the publisher, never shortened below the Core floor.
const minimumArchiveAge = 7 * 24 * time.Hour

func archiveCleanup(action string) bool {
	return action == "cleanup_tiers" || action == "archive_model"
}

func (m ccModelSpec) archivedPrice(key string) bool {
	res, _, _ := strings.Cut(key, ":")
	_, ok := m.ArchivedResolutions[res]
	return ok
}

func (m ccModelSpec) pricedSpec() ccModelSpec {
	if len(m.ArchivedResolutions) != 0 {
		m.Resolutions = append(slices.Clone(m.Resolutions), slices.Sorted(maps.Keys(m.ArchivedResolutions))...)
	}
	return m
}

func removedArchives(old, next ccModelSpec) []string {
	var removed []string
	for res := range old.ArchivedResolutions {
		if _, ok := next.ArchivedResolutions[res]; !ok {
			removed = append(removed, res)
		}
	}
	return removed
}

// Never trust a publisher's clock for retention. Validate the proposed transition
// against the active revision, then stamp the new rows together on Core's clock.
func validateTierLifecycle(old ccModelSpec, before []ccSKU, m *ccModelSpec, skus []ccSKU, action string, now time.Time) error {
	cleanup := action == "cleanup_tiers"
	removed := removedTiers(old, *m)
	ended := removedArchives(old, *m)
	if cleanup {
		base := *m
		base.ArchivedResolutions, base.SpecSHA256 = old.ArchivedResolutions, old.SpecSHA256
		if len(ended) == 0 || !old.orderable() || ccHash(base) != ccHash(old) {
			return invalidDispatch()
		}
	}
	for _, res := range ended {
		if cleanup {
			if now.Sub(old.ArchivedResolutions[res]) < minimumArchiveAge {
				return invalidDispatch()
			}
		} else if action != "upsert_model" || !slices.Contains(m.Resolutions, res) {
			return invalidDispatch()
		}
	}
	for _, res := range removed {
		if _, ok := m.ArchivedResolutions[res]; !ok || action != "upsert_model" {
			return invalidDispatch()
		}
	}
	m.ArchivedResolutions = maps.Clone(m.ArchivedResolutions)
	for res, at := range m.ArchivedResolutions {
		if prev, ok := old.ArchivedResolutions[res]; ok {
			if !prev.Equal(at) {
				return invalidDispatch()
			}
		} else if !slices.Contains(removed, res) {
			return invalidDispatch()
		}
	}
	// Compare every protected SKU, not just the count. A replacement, deletion,
	// or partial reactivation must not be smuggled in via update_price/upsert.
	expected := map[string]ccSKU{}
	for _, s := range before {
		switch {
		case slices.Contains(removed, s.Resolution):
			if s.Status != "active" && s.Status != "canary" && s.Status != "disabled" {
				return invalidDispatch()
			}
			at := m.ArchivedResolutions[s.Resolution]
			s.Status, s.ArchivedAt = "archived", &at
		case slices.Contains(ended, s.Resolution):
			if cleanup {
				continue
			}
			s.Status, s.ArchivedAt = "active", nil
		case !cleanup && s.Status != "archived":
			continue
		}
		expected[s.ID] = s
	}
	for i, s := range skus {
		want, ok := expected[s.ID]
		if !ok {
			if cleanup || s.Status == "archived" || s.ArchivedAt != nil || slices.Contains(ended, s.Resolution) {
				return invalidDispatch()
			}
			continue
		}
		if !cleanup && slices.Contains(ended, want.Resolution) {
			// Cost and verified baseline bounds updates are audited by the L2 plan against live routes and tariffs.
			want.UpstreamCost = s.UpstreamCost
			if s.MinSeconds >= m.MinSeconds && s.MaxSeconds <= m.MaxSeconds && s.MinSeconds <= s.MaxSeconds {
				want.MinSeconds, want.MaxSeconds = s.MinSeconds, s.MaxSeconds
			}
			if s.Material == "all" || s.Material == "nv" {
				want.Material = s.Material
			}
			if s.BaselineCostMin > 0 && s.BaselineCostMax >= s.BaselineCostMin &&
				s.UpstreamCost >= s.BaselineCostMin && s.UpstreamCost <= s.BaselineCostMax {
				want.BaselineCostMin = s.BaselineCostMin
				want.BaselineCostMax = s.BaselineCostMax
			}
			// Allow a per-second SKU that remains missing upstream during archive restoration
			// to be restored directly as disabled, provided the resolution keeps at least one active SKU.
			if s.Status == "disabled" && want.UpstreamUnit == "second" && s.ArchivedAt == nil {
				want.Status = "disabled"
			}
		}
		if ccHash(want) != ccHash(s) {
			return invalidDispatch()
		}
		delete(expected, s.ID)
		if slices.Contains(removed, s.Resolution) {
			skus[i].ArchivedAt = &now
		}
	}
	if len(expected) != 0 {
		return invalidDispatch()
	}
	if !cleanup {
		for _, res := range ended {
			if !slices.ContainsFunc(skus, func(s ccSKU) bool {
				return s.Resolution == res && (s.Status == "active" || s.Status == "canary")
			}) {
				return invalidDispatch()
			}
		}
	}
	for _, res := range removed {
		m.ArchivedResolutions[res] = now
	}
	return nil
}

// A cleanup may only remove the retired price keys. All unrelated publications
// must carry forward every archived price, including on dispatch-owned cards.
func validArchivePrices(action string, old, next ccModelSpec, before, after map[string]float64) bool {
	if len(after) == 0 {
		return action != "cleanup_tiers"
	}
	if action == "cleanup_tiers" {
		kept := maps.Clone(before)
		for k := range kept {
			if old.archivedPrice(k) && !next.archivedPrice(k) {
				delete(kept, k)
			}
		}
		return maps.Equal(kept, after)
	}
	for k, v := range before {
		if next.archivedPrice(k) && after[k] != v {
			return false
		}
	}
	for k, v := range after {
		if next.archivedPrice(k) && before[k] != v {
			return false
		}
	}
	return true
}

func cleanupEvidence(r *registrySnapshot, next ccModelSpec, action string) bool {
	old := r.models[next.ID]
	if action == "archive_model" {
		return old.Status == "delisted" && old.DelistedAt != nil && time.Since(*old.DelistedAt) >= minimumArchiveAge && delistEvidence(r, next.ID)
	}
	removed := removedArchives(old, next)
	if len(removed) == 0 {
		return false
	}
	for _, res := range removed {
		if time.Since(old.ArchivedResolutions[res]) < minimumArchiveAge {
			return false
		}
	}
	return tierShrinkEvidence(r, next.ID, removed)
}

func discoveredInScope(id, model string, removed []string) bool {
	i := strings.LastIndexByte(id, '-')
	if i < 0 {
		return false
	}
	res := strings.TrimSuffix(id[i+1:], "p")
	if res == "2160" || res == "4k" {
		res = "4k"
	} else {
		res += "p"
	}
	if !slices.Contains(registryResolutions, res) || removed != nil && !slices.Contains(removed, res) {
		return false
	}
	stem := strings.TrimSuffix(id[:i], "-t")
	switch {
	case strings.HasPrefix(stem, "cc-sd"):
		name := strings.TrimPrefix(stem, "cc-sd")
		if name == "2" || strings.HasPrefix(name, "2-") {
			name = "2.0" + strings.TrimPrefix(name, "2")
		}
		return model == "seedance-"+name
	case strings.HasPrefix(stem, "cc-kling"):
		return model == "kling-"+strings.TrimPrefix(strings.TrimPrefix(stem, "cc-kling"), "-")
	case stem == "happywan" || stem == "cc-happywan" || strings.HasPrefix(stem, "happywan-") || strings.HasPrefix(stem, "cc-happywan-"):
		rest := strings.TrimPrefix(strings.TrimPrefix(stem, "cc-"), "happywan")
		rest = strings.TrimPrefix(rest, "-")
		if rest == "" {
			return model == "happywan-1.0"
		}
		// Reject malformed dual-resolution stems such as cc-happywan-t-480 (from cc-happywan-t-480-720).
		if strings.HasPrefix(rest, "t-") {
			return false
		}
		if rest[0] >= '0' && rest[0] <= '9' {
			return model == "happywan-"+rest
		}
		return model == "happywan-1.0-"+rest
	}
	return false
}
