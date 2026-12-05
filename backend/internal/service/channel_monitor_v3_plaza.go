package service

import (
	"context"
	"errors"
	"sort"
	"time"
)

type ChannelMonitorV3GroupCell struct {
	Start  time.Time `json:"start"`
	Status string    `json:"status"`
	Source string    `json:"source"`
}

// Published metrics contain no traffic volumes. Real requests and inexpensive
// scheduled checks always retain independent denominators.
type ChannelMonitorV3GroupStatus struct {
	Status                            string     `json:"status"`
	Source                            string     `json:"source"`
	CheckedAt                         *time.Time `json:"checked_at"`
	ProbeEnabled                      bool       `json:"probe_enabled"`
	SharedProbe                       bool       `json:"shared_probe,omitempty"`
	SharedProbeSourceName             string     `json:"shared_probe_source_name,omitempty"`
	ProbeModel                        string     `json:"-"`
	DisplayName                       string     `json:"-"`
	RequestSuccessRate                *float64   `json:"request_success_rate"`
	ProbeSuccessRate                  *float64   `json:"probe_success_rate"`
	ProbeMetricsVersion               int        `json:"probe_metrics_version"`
	ProbeTTFTP50Ms                    *int64     `json:"probe_ttft_p50_ms"`
	ProbeLatencyP50Ms                 *int64     `json:"probe_latency_p50_ms"`
	ProbeCacheReadRate                *float64   `json:"probe_cache_read_rate"`
	ProbeCacheState                   string     `json:"probe_cache_sample_state"`
	ProbeCacheScope                   string     `json:"probe_cache_scope"`
	ProbeCacheStatistic               string     `json:"probe_cache_statistic"`
	ProbeCacheVerifiedAt              *time.Time `json:"probe_cache_verified_at"`
	ProbeCacheVerificationVersion     int        `json:"probe_cache_verification_version"`
	ProbeCacheVerificationWindowHours int        `json:"probe_cache_verification_window_hours"`
	PoolQuotaState                    string     `json:"pool_quota_state,omitempty"`
	PoolQuotaResetsAt                 *time.Time `json:"pool_quota_resets_at,omitempty"`
	PoolQuotaObservedAt               *time.Time `json:"pool_quota_observed_at,omitempty"`
	HistoryWindowMinutes              int        `json:"history_window_minutes"`
	// Retired rolling-rate field stays null so older clients cannot mislabel a peak.
	CacheReadRate      *float64                    `json:"cache_read_rate"`
	CachePeakHourRate  *float64                    `json:"cache_peak_hour_rate"`
	CacheSampleState   string                      `json:"cache_sample_state"`
	CacheScope         string                      `json:"cache_scope"`
	CacheStatistic     string                      `json:"cache_statistic"`
	CacheLookbackHours int                         `json:"cache_lookback_hours"`
	CacheHourStart     *time.Time                  `json:"cache_hour_start"`
	CacheHourEnd       *time.Time                  `json:"cache_hour_end"`
	TTFTP50Ms          *int64                      `json:"ttft_p50_ms"`
	RequestSampleState string                      `json:"request_sample_state"`
	ProbeSampleState   string                      `json:"probe_sample_state"`
	WindowMinutes      int                         `json:"window_minutes"`
	MinRequests        int                         `json:"min_requests"`
	Cells              []ChannelMonitorV3GroupCell `json:"cells"`
}

// Token buckets match the dashboard's usage_logs contract and are never public.
type ChannelMonitorV3RequestCache struct {
	HourStart                                                   time.Time
	Requests, InputTokens, CacheCreationTokens, CacheReadTokens int64
}

// PlazaStatuses projects group availability from the Redis snapshot written by
// sub2-ext. When ext mode is not active or no fresh snapshot exists, it safely
// returns an empty map.
func (s *ChannelMonitorV3Service) PlazaStatuses(ctx context.Context, groups []Group, anonymous bool) (map[int64]*ChannelMonitorV3GroupStatus, error) {
	out := map[int64]*ChannelMonitorV3GroupStatus{}
	if len(groups) == 0 || s == nil || s.ext == nil || s.ext.ModuleState() != "ext" {
		return out, nil
	}
	snap, err := s.ext.readStatus(ctx)
	if err != nil || snap == nil || (anonymous && !snap.PublicEnabled) {
		return out, err
	}
	selected := make(map[int64]bool, len(snap.ListedGroupIDs))
	for _, id := range snap.ListedGroupIDs {
		selected[id] = true
	}
	visible := make(map[int64]bool, len(groups))
	for _, group := range groups {
		visible[group.ID] = selected[group.ID] && group.Status == StatusActive && !group.IsExclusive
	}
	for _, entry := range snap.Groups {
		if visible[entry.GroupID] && entry.Status != nil {
			status := *entry.Status
			status.DisplayName, status.ProbeModel = entry.DisplayName, entry.ProbeModel
			out[entry.GroupID] = &status
		}
	}
	return out, nil
}

// PublicStatusGroups returns active public groups listed in the current
// sub2-ext Redis status snapshot. When ext mode is inactive or no snapshot is
// available, it returns an empty slice.
func (s *ChannelMonitorV3Service) PublicStatusGroups(ctx context.Context, anonymous bool) ([]Group, error) {
	if s == nil || s.ext == nil || s.ext.ModuleState() != "ext" {
		return []Group{}, nil
	}
	snap, err := s.ext.readStatus(ctx)
	if err != nil {
		return nil, err
	}
	if snap == nil {
		return []Group{}, nil
	}
	if anonymous && !snap.PublicEnabled {
		return nil, ErrChannelMonitorV3NotFound
	}
	selected := make(map[int64]bool, len(snap.ListedGroupIDs))
	for _, id := range snap.ListedGroupIDs {
		selected[id] = true
	}
	catalog, ok := s.groups.(interface {
		ListActive(context.Context) ([]Group, error)
	})
	if !ok {
		return nil, errors.New("status group catalog unavailable")
	}
	groups, err := catalog.ListActive(ctx)
	if err != nil {
		return nil, err
	}
	public := make([]Group, 0, len(groups))
	for _, g := range groups {
		if selected[g.ID] && g.Status == StatusActive && !g.IsExclusive {
			public = append(public, g)
		}
	}
	sort.SliceStable(public, func(i, j int) bool {
		if public[i].Platform != public[j].Platform {
			return public[i].Platform < public[j].Platform
		}
		return public[i].Name < public[j].Name
	})
	return public, nil
}
