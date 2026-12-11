// Ported from this fork’s Core monitor (b6d6426d01), derived from ranxi2001/Sub2API (LGPL-3.0).
package monitorv3

import (
	"context"
	"slices"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/coreclient"
)

const (
	ChannelMonitorV3GroupWindowMinutes         = 180
	ChannelMonitorV3GroupFallbackWindowMinutes = 24 * 60
	ChannelMonitorV3GroupMinRequests           = 20
	ChannelMonitorV3GroupMinProbes             = 6
	channelMonitorV3GroupCells                 = 72
	channelMonitorV3GroupInterval              = ChannelMonitorV3ProbeInterval
	channelMonitorV3CacheLookbackHours         = 24

	// Public group status cards require both a meaningful failure ratio and a
	// minimum number of attributable failures so isolated transient errors do
	// not paint otherwise healthy traffic amber or red.
	channelMonitorV3PublicDegradedErrorRate = 0.50
	channelMonitorV3PublicDownErrorRate     = 0.95
	channelMonitorV3PublicMinErrors         = 3
)

func publicGroupScoreConfig(cfg ChannelMonitorV3Config) ChannelMonitorV3Config {
	out := cfg
	ignored := make([]string, 0, len(cfg.IgnoredErrorCategories)+1)
	ignored = append(ignored, cfg.IgnoredErrorCategories...)
	if !slices.Contains(ignored, "invalid_request") {
		ignored = append(ignored, "invalid_request")
	}
	out.IgnoredErrorCategories = ignored
	return out
}

func publicGroupCellStatus(acc channelMonitorV3Acc) string {
	counted := acc.counted()
	if counted <= 0 {
		return ChannelMonitorV3StatusUnknown
	}
	errorRate := float64(acc.errors) / float64(counted)
	switch {
	case acc.errors >= channelMonitorV3PublicMinErrors && errorRate >= channelMonitorV3PublicDownErrorRate:
		return ChannelMonitorV3StatusDown
	case acc.errors >= channelMonitorV3PublicMinErrors && errorRate >= channelMonitorV3PublicDegradedErrorRate:
		return ChannelMonitorV3StatusDegraded
	default:
		return ChannelMonitorV3StatusOperational
	}
}

func applyGroupRequestMetrics(item *ChannelMonitorV3GroupStatus, total channelMonitorV3Acc, windowMinutes int) bool {
	if total.incomplete || total.counted() < int64(item.MinRequests) {
		return false
	}
	item.WindowMinutes = windowMinutes
	item.RequestSampleState = "ready"
	rate := 100 * float64(total.success) / float64(total.counted())
	item.RequestSuccessRate = &rate
	var latencySamples int64
	for _, n := range total.ttft {
		latencySamples += n
	}
	if latencySamples >= int64(item.MinRequests) {
		item.TTFTP50Ms = channelMonitorV3P50(total.ttft)
	}
	return true
}

// Token buckets match the dashboard's usage_logs contract and are never public.
type ChannelMonitorV3RequestCache struct {
	HourStart                                                   time.Time
	Requests, InputTokens, CacheCreationTokens, CacheReadTokens int64
}

// PlazaStatuses uses the groups already authorized for public card publication;
// their catalog platform, not the display name or probe model, selects the scoring policy.
// Success/history stay group-scoped; cache has an explicit account-pool scope.
func (s *ChannelMonitorV3Service) plazaStatuses(ctx context.Context, groups []Group, cfg *ChannelMonitorV3Config) (map[int64]*ChannelMonitorV3GroupStatus, error) {
	out := map[int64]*ChannelMonitorV3GroupStatus{}
	if len(groups) == 0 {
		return out, nil
	}
	groupIDs := make([]int64, len(groups))
	for i := range groups {
		groupIDs[i] = groups[i].ID
	}
	now := s.now().UTC()
	interval := channelMonitorV3GroupInterval
	last := now.Truncate(interval)
	first := last.Add(-time.Duration(channelMonitorV3GroupCells-1) * interval)
	metricsFirst := last.Add(-time.Duration(ChannelMonitorV3GroupWindowMinutes/int(interval/time.Minute)-1) * interval)
	fallbackFirst := last.Add(-time.Duration(ChannelMonitorV3GroupFallbackWindowMinutes/int(interval/time.Minute)-1) * interval)
	facts24h, err := s.repo.SlotFacts(ctx, groupIDs, fallbackFirst, last.Add(interval), interval, true)
	if err != nil {
		return nil, err
	}
	facts := channelMonitorV3FactsSince(facts24h, first)
	metricFacts := channelMonitorV3FactsSince(facts24h, metricsFirst)
	publicCfg := publicGroupScoreConfig(*cfg)
	through, err := s.repo.DataThrough(ctx)
	if err != nil {
		return nil, err
	}
	passiveFresh := through != nil && !through.After(now) && now.Sub(*through) <= 10*time.Minute
	cacheTo := now.Truncate(time.Hour)
	cacheFrom := cacheTo.Add(-channelMonitorV3CacheLookbackHours * time.Hour)
	requestCache, err := s.repo.GroupRequestCache(ctx, groupIDs, cacheFrom, cacheTo)
	if err != nil {
		return nil, err
	}
	var probes []ChannelMonitorV3GroupProbeResult
	if repo, ok := s.repo.(ChannelMonitorV3GroupProbeRepository); ok {
		probes, err = repo.GroupProbes(ctx, groupIDs, now.Add(-24*time.Hour), now.Add(time.Nanosecond))
		if err != nil {
			return nil, err
		}
	}
	targets := map[int64]ChannelMonitorV3GroupProbeTarget{}
	for _, target := range cfg.GroupProbe.Groups {
		targets[target.GroupID] = target
	}
	sharedSources := s.sharedProbeSources(ctx, cfg.GroupProbe, groupIDs)
	byGroup := map[int64][]ChannelMonitorV3GroupProbeResult{}
	for _, probe := range probes {
		byGroup[probe.GroupID] = append(byGroup[probe.GroupID], probe)
	}
	for i := range groups {
		id := groups[i].ID
		policy := channelMonitorV3Diagnostic
		if groups[i].Platform == PlatformOpenAI {
			policy = channelMonitorV3OpenAIFaults
		}
		target := targets[id]
		probeTarget, probeSource, groupProbes := target, "probe", byGroup[id]
		shared := target.SourceGroupID > 0
		probeEnabled := cfg.GroupProbe.Enabled && target.Enabled && !shared
		sharedName := ""
		if shared {
			groupProbes = nil
			if source, ok := sharedSources[id]; ok {
				probeTarget, probeSource, groupProbes = source.target, "shared_probe", byGroup[source.target.GroupID]
				probeEnabled, sharedName = true, source.name
			}
		}
		item := &ChannelMonitorV3GroupStatus{Status: ChannelMonitorV3StatusUnknown, Source: "none", ProbeEnabled: probeEnabled, SharedProbe: shared, SharedProbeSourceName: sharedName, ProbeModel: target.Model, ProbeMetricsVersion: 1,
			DisplayName: target.DisplayName, RequestSampleState: "none", ProbeSampleState: "none", ProbeCacheState: "none", ProbeCacheScope: "group_probe", ProbeCacheStatistic: "weighted_tokens", CacheSampleState: "none", CacheScope: "shared_account_pool", CacheStatistic: "best_complete_hour", CacheLookbackHours: channelMonitorV3CacheLookbackHours, WindowMinutes: ChannelMonitorV3GroupWindowMinutes, MinRequests: max(ChannelMonitorV3GroupMinRequests, cfg.MinRequests), Cells: make([]ChannelMonitorV3GroupCell, channelMonitorV3GroupCells)}
		item.HistoryWindowMinutes = int(time.Duration(channelMonitorV3GroupCells) * interval / time.Minute)
		item.ProbeCacheVerificationVersion, item.ProbeCacheVerificationWindowHours = 1, 24
		group := groups[i]
		if group.PoolQuotaObservedAt != nil && !group.PoolQuotaObservedAt.After(now) && now.Sub(*group.PoolQuotaObservedAt) <= 10*time.Minute && (group.PoolQuotaResetsAt == nil || group.PoolQuotaResetsAt.After(now)) {
			item.PoolQuotaState, item.PoolQuotaResetsAt, item.PoolQuotaObservedAt = group.PoolQuotaState, group.PoolQuotaResetsAt, group.PoolQuotaObservedAt
		}
		for _, cache := range requestCache[id] {
			start := cache.HourStart.UTC()
			if start.Before(cacheFrom) || !start.Before(cacheTo) || !start.Equal(start.Truncate(time.Hour)) || cache.Requests <= 0 || cache.InputTokens < 0 || cache.CacheCreationTokens < 0 || cache.CacheReadTokens < 0 {
				continue
			}
			input := float64(cache.InputTokens) + float64(cache.CacheCreationTokens) + float64(cache.CacheReadTokens)
			if input == 0 {
				continue
			}
			if item.CacheSampleState == "none" {
				item.CacheSampleState = "insufficient"
			}
			if cache.Requests < int64(item.MinRequests) {
				continue
			}
			rate := 100 * float64(cache.CacheReadTokens) / input
			if item.CachePeakHourRate == nil || rate > *item.CachePeakHourRate || (rate == *item.CachePeakHourRate && start.After(*item.CacheHourStart)) {
				end := start.Add(time.Hour)
				item.CacheSampleState, item.CachePeakHourRate = "ready", &rate
				item.CacheHourStart, item.CacheHourEnd = &start, &end
			}
		}
		component := ChannelMonitorV3Component{GroupID: id}
		total := policy.accumulate(publicCfg, component, metricFacts, time.Time{}, 0)[0]
		if !passiveFresh {
			item.RequestSampleState = "stale"
		} else if !applyGroupRequestMetrics(item, total, ChannelMonitorV3GroupWindowMinutes) {
			total24h := policy.accumulate(publicCfg, component, facts24h, time.Time{}, 0)[0]
			if !applyGroupRequestMetrics(item, total24h, ChannelMonitorV3GroupFallbackWindowMinutes) {
				if total.counted() > 0 || total.incomplete || total24h.counted() > 0 || total24h.incomplete {
					item.RequestSampleState = "insufficient"
				}
			}
		}
		observations := policy.accumulate(publicCfg, component, facts, first, channelMonitorV3GroupCells, interval)
		for idx := range item.Cells {
			item.Cells[idx] = ChannelMonitorV3GroupCell{Start: first.Add(time.Duration(idx) * interval), Status: ChannelMonitorV3StatusUnknown, Source: "none"}
			if observations[idx].incomplete {
				// A successful probe cannot certify a missing real outcome. Preserve significant known faults.
				item.Cells[idx].Source = "requests"
				if observations[idx].errors >= channelMonitorV3PublicMinErrors {
					item.Cells[idx].Status = ChannelMonitorV3StatusDegraded
				}
			} else if observations[idx].counted() > 0 {
				item.Cells[idx].Status = publicGroupCellStatus(observations[idx])
				item.Cells[idx].Source = "requests"
			}
		}
		var successes, count, latencySamples, ttftSamples, cacheSamples int
		var probeCacheInput, probeCacheRead float64
		probeLatency, probeTTFT := map[int64]int64{}, map[int64]int64{}
		var latestProbeAt *time.Time
		for _, probe := range groupProbes {
			if probe.Model != probeTarget.Model || probe.Slot.Before(now.Add(-24*time.Hour)) || probe.Slot.After(now) || probe.FinishedAt == nil || probe.FinishedAt.Before(probe.Slot) || probe.FinishedAt.After(now) || (probe.Outcome != "success" && probe.Outcome != "failure") {
				continue
			}
			if !shared && item.ProbeEnabled && probe.Outcome == "success" && probe.CacheInputTokens != nil && probe.CacheReadTokens != nil && *probe.CacheInputTokens > 0 && *probe.CacheReadTokens > 0 && *probe.CacheReadTokens <= *probe.CacheInputTokens && (item.ProbeCacheVerifiedAt == nil || probe.FinishedAt.After(*item.ProbeCacheVerifiedAt)) {
				at := *probe.FinishedAt
				item.ProbeCacheVerifiedAt = &at
			}
			if !probe.Slot.Before(first) {
				index := int(probe.Slot.Sub(first) / interval)
				if index >= 0 && index < len(item.Cells) && (item.Cells[index].Source != "requests" || (observations[index].incomplete && probe.Outcome == "failure")) {
					state := ChannelMonitorV3StatusDown
					if probe.Outcome == "success" {
						state = ChannelMonitorV3StatusOperational
					}
					item.Cells[index].Status, item.Cells[index].Source = state, probeSource
				}
			}
			if probe.Slot.Before(metricsFirst) {
				continue
			}
			count++
			if latestProbeAt == nil || probe.FinishedAt.After(*latestProbeAt) {
				latestProbeAt = probe.FinishedAt
			}
			if probe.Outcome == "success" {
				successes++
				if !shared && probe.LatencyMs > 0 {
					probeLatency[probe.LatencyMs]++
					latencySamples++
				}
				if !shared && probe.FirstTokenMs != nil && *probe.FirstTokenMs >= 0 && *probe.FirstTokenMs <= probe.LatencyMs {
					probeTTFT[*probe.FirstTokenMs]++
					ttftSamples++
				}
				if !shared && probe.CacheInputTokens != nil && probe.CacheReadTokens != nil && *probe.CacheInputTokens > 0 && *probe.CacheReadTokens >= 0 && *probe.CacheReadTokens <= *probe.CacheInputTokens {
					cacheSamples++
					probeCacheInput += float64(*probe.CacheInputTokens)
					probeCacheRead += float64(*probe.CacheReadTokens)
				}
			}
		}
		if count > 0 {
			item.ProbeSampleState = "insufficient"
		}
		if !item.ProbeEnabled {
			item.ProbeSampleState = "disabled"
		} else if latestProbeAt != nil && now.Sub(*latestProbeAt) > 15*time.Minute {
			item.ProbeSampleState = "stale"
		} else if count >= ChannelMonitorV3GroupMinProbes {
			rate := 100 * float64(successes) / float64(count)
			item.ProbeSuccessRate, item.ProbeSampleState = &rate, "ready"
			if latencySamples >= ChannelMonitorV3GroupMinProbes {
				item.ProbeLatencyP50Ms = channelMonitorV3P50(probeLatency)
			}
			if ttftSamples >= ChannelMonitorV3GroupMinProbes {
				item.ProbeTTFTP50Ms = channelMonitorV3P50(probeTTFT)
			}
		}
		if cacheSamples > 0 {
			item.ProbeCacheState = "insufficient"
		}
		if item.ProbeSampleState == "disabled" || item.ProbeSampleState == "stale" {
			item.ProbeCacheState = item.ProbeSampleState
		} else if item.ProbeSampleState == "ready" && cacheSamples >= ChannelMonitorV3GroupMinProbes {
			rate := 100 * probeCacheRead / probeCacheInput
			item.ProbeCacheReadRate, item.ProbeCacheState = &rate, "ready"
		}
		for idx := len(item.Cells) - 1; idx >= 0; idx-- {
			cell := item.Cells[idx]
			if cell.Source == "none" || cell.Status == ChannelMonitorV3StatusInsufficient {
				continue
			}
			if now.Sub(cell.Start) > 15*time.Minute {
				break
			}
			if cell.Source == "requests" && !passiveFresh || (cell.Source == "probe" || cell.Source == "shared_probe") && !item.ProbeEnabled {
				continue
			}
			item.Status, item.Source = cell.Status, cell.Source
			at := cell.Start
			item.CheckedAt = &at
			if cell.Source == "probe" || cell.Source == "shared_probe" {
				for _, probe := range groupProbes {
					if probe.Model == probeTarget.Model && probe.Slot.Equal(cell.Start) && probe.FinishedAt != nil && !probe.FinishedAt.After(now) {
						item.CheckedAt = probe.FinishedAt
					}
				}
			}
			break
		}
		// A fresh check remains useful when the real-traffic collector is stale.
		if item.Source == "none" && item.ProbeEnabled {
			for _, probe := range groupProbes {
				if probe.Model != probeTarget.Model || probe.FinishedAt == nil || now.Sub(*probe.FinishedAt) > 15*time.Minute || probe.FinishedAt.After(now) || (probe.Outcome != "success" && probe.Outcome != "failure") {
					continue
				}
				if item.CheckedAt != nil && !probe.FinishedAt.After(*item.CheckedAt) {
					continue
				}
				item.Source, item.CheckedAt = probeSource, probe.FinishedAt
				item.Status = ChannelMonitorV3StatusDown
				if probe.Outcome == "success" {
					item.Status = ChannelMonitorV3StatusOperational
				}
			}
		}
		// When passive collection is healthy and no fault was observed in an idle
		// slot, render operational without fabricating request or probe sources.
		if item.Source == "none" && passiveFresh {
			item.Status = ChannelMonitorV3StatusOperational
			at := *through
			item.CheckedAt = &at
		}
		if passiveFresh {
			for idx := range item.Cells {
				if item.Cells[idx].Source == "none" {
					item.Cells[idx].Status = ChannelMonitorV3StatusOperational
				}
			}
		}
		channelMonitorV3PreferOwnSharedErrors(item, now, passiveFresh)
		out[id] = item
	}
	return out, nil
}

type ChannelMonitorV3GroupCell = coreclient.ChannelMonitorV3GroupCell
type ChannelMonitorV3GroupStatus = coreclient.ChannelMonitorV3GroupStatus
