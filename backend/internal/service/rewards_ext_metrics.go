package service

import (
	"maps"
	"math"
	"sync"
)

type extRewardsMetrics struct {
	mu        sync.Mutex
	conflicts map[string]uint64
	dropped   map[string]uint64
}

type ExtRewardsMetricsSnapshot struct {
	IdempotencyConflictsTotal  map[string]uint64 `json:"ext_idempotency_conflicts_total"`
	CardDropEventsDroppedTotal map[string]uint64 `json:"ext_card_drop_events_dropped_total"`
	PolicySnapshotAgeSeconds   *float64          `json:"ext_policy_snapshot_age_seconds"`
}

func (m *extRewardsMetrics) conflict(scope string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.conflicts == nil {
		m.conflicts = make(map[string]uint64)
	}
	m.conflicts[scope]++
}

func (m *extRewardsMetrics) drop(reason string, n uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.dropped == nil {
		m.dropped = make(map[string]uint64)
	}
	m.dropped[reason] += n
}

func (s *RewardsService) ExtMetricsSnapshot() ExtRewardsMetricsSnapshot {
	s.extMetrics.mu.Lock()
	result := ExtRewardsMetricsSnapshot{IdempotencyConflictsTotal: maps.Clone(s.extMetrics.conflicts), CardDropEventsDroppedTotal: maps.Clone(s.extMetrics.dropped)}
	s.extMetrics.mu.Unlock()
	if p := s.extPolicy.Load(); p != nil {
		age := math.Max(0, s.now().Sub(p.receivedAt).Seconds())
		result.PolicySnapshotAgeSeconds = &age
	}
	return result
}
