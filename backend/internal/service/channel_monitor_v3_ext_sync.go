package service

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"slices"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	ExtMonitorV3MaxBuckets     = 60
	ExtMonitorV3DefaultBuckets = 15
	extMonitorProbeLimit       = 500
	extMonitorGroupLimit       = 100
)

var errExtMonitorSyncTooLarge = infraerrors.New(413, "SYNC_ITEM_TOO_LARGE", "A single monitor sync item exceeds the page budget")

type ExtMonitorSyncQuery struct {
	Watermark    *time.Time
	BucketLimit  int
	FactsCursor  string
	ProbeAfterID int64
	GroupAfterID int64
	IncludeCache bool
}

type ExtMonitorSyncPage struct {
	Mode                   string                             `json:"mode"`
	V3Active               bool                               `json:"v3_active"`
	DataThrough            *time.Time                         `json:"data_through"`
	ServerTime             time.Time                          `json:"server_time"`
	Metrics                []ExtMonitorMetricFact             `json:"metrics"`
	Errors                 []ExtMonitorErrorFact              `json:"errors"`
	Latency                []ExtMonitorLatencyFact            `json:"latency"`
	NextWatermark          *time.Time                         `json:"next_watermark"`
	NextFactsCursor        string                             `json:"next_facts_cursor"`
	HasMoreFacts           bool                               `json:"has_more_facts"`
	RequestCache           map[int64][]ExtMonitorRequestCache `json:"request_cache"`
	Probes                 []ExtMonitorDesensitizedProbe      `json:"probes"`
	NextProbeID            int64                              `json:"next_probe_id"`
	HasMoreProbes          bool                               `json:"has_more_probes"`
	ActiveGroupIDs         []int64                            `json:"active_group_ids"`
	ActiveGroupIDsComplete bool                               `json:"active_group_ids_complete"`
	Groups                 []ExtMonitorGroup                  `json:"groups"`
	NextGroupID            int64                              `json:"next_group_id"`
	HasMoreGroups          bool                               `json:"has_more_groups"`
}

type ExtMonitorMetricFact struct {
	GroupID               int64     `json:"group_id"`
	Model                 string    `json:"model"`
	Slot                  time.Time `json:"slot"`
	Success               int64     `json:"success"`
	Errors                int64     `json:"errors"`
	OpenAIFaults          int64     `json:"openai_faults"`
	OpenAICoverageMissing bool      `json:"openai_coverage_missing"`
	InputTokens           int64     `json:"input_tokens"`
	CacheCreationTokens   int64     `json:"cache_creation_tokens"`
	CacheReadTokens       int64     `json:"cache_read_tokens"`
}

type ExtMonitorErrorFact struct {
	GroupID  int64     `json:"group_id"`
	Model    string    `json:"model"`
	Slot     time.Time `json:"slot"`
	Category string    `json:"category"`
	Errors   int64     `json:"errors"`
}

type ExtMonitorLatencyFact struct {
	GroupID    int64     `json:"group_id"`
	Model      string    `json:"model"`
	Slot       time.Time `json:"slot"`
	UpperBound int64     `json:"upper_bound_ms"`
	Count      int64     `json:"count"`
}

type ExtMonitorRequestCache struct {
	HourStart           time.Time `json:"hour_start"`
	Requests            int64     `json:"requests"`
	InputTokens         int64     `json:"input_tokens"`
	CacheCreationTokens int64     `json:"cache_creation_tokens"`
	CacheReadTokens     int64     `json:"cache_read_tokens"`
}

type ExtMonitorDesensitizedProbe struct {
	ID                   int64     `json:"id"`
	GroupID              int64     `json:"group_id"`
	Model                string    `json:"model"`
	Slot                 time.Time `json:"slot"`
	FinishedAt           time.Time `json:"finished_at"`
	Outcome              string    `json:"outcome"`
	LatencyMs            int64     `json:"latency_ms"`
	TTFTMs               *int64    `json:"ttft_ms"`
	CacheInputTokens     *int64    `json:"cache_input_tokens"`
	CacheReadTokens      *int64    `json:"cache_read_tokens"`
	InputTokens          int64     `json:"input_tokens"`
	OutputTokens         int64     `json:"output_tokens"`
	AttemptCount         *int      `json:"attempt_count"`
	MissingUsageAttempts int       `json:"missing_usage_attempts"`
	ProbeMetricsVersion  int       `json:"probe_metrics_version"`
}

type ExtMonitorGroup struct {
	ID                  int64               `json:"id"`
	Name                string              `json:"name"`
	Description         string              `json:"description"`
	Platform            string              `json:"platform"`
	RateMultiplier      float64             `json:"rate_multiplier"`
	IsExclusive         bool                `json:"is_exclusive"`
	Status              string              `json:"status"`
	I18n                GroupI18n           `json:"i18n"`
	ModelAllowlist      GroupModelAllowlist `json:"model_allowlist"`
	ProbeSupported      bool                `json:"probe_supported"`
	PoolFingerprint     string              `json:"pool_fingerprint"`
	PoolQuotaState      string              `json:"pool_quota_state"`
	PoolQuotaResetsAt   *time.Time          `json:"pool_quota_resets_at"`
	PoolQuotaObservedAt *time.Time          `json:"pool_quota_observed_at"`
}

type extMonitorSyncRepo interface {
	channelMonitorV3ProbePoolReader
	channelMonitorV3QuotaReader
	ExtMonitorProbesAfter(context.Context, int64, int) ([]ExtMonitorDesensitizedProbe, error)
}

// Reserve independent budgets so large fact or probe backlogs can't starve
// group metadata. Allow room for the envelope and JSON delimiters as well.
const (
	extMonitorFactsBytes     = 192 << 10
	extMonitorProbesBytes    = 112 << 10
	extMonitorGroupsBytes    = 158 << 10
	extMonitorActiveIDsBytes = 40 << 10
)

func (s *ChannelMonitorV3Service) ExtSync(ctx context.Context, runtime ChannelMonitorRuntime, q ExtMonitorSyncQuery) (*ExtMonitorSyncPage, error) {
	if q.BucketLimit == 0 {
		q.BucketLimit = ExtMonitorV3DefaultBuckets
	}
	if q.BucketLimit < 1 || q.BucketLimit > ExtMonitorV3MaxBuckets || q.ProbeAfterID < 0 || q.GroupAfterID < 0 || len(q.FactsCursor) > 4096 || q.FactsCursor != "" && q.Watermark == nil {
		return nil, channelMonitorV3Invalid("Invalid monitor sync cursors or bucket_limit")
	}
	catalog, groupsOK := s.groups.(interface {
		ListActiveWithoutCounts(context.Context) ([]Group, error)
	})
	repo, repoOK := s.repo.(extMonitorSyncRepo)
	if !groupsOK || !repoOK {
		return nil, infraerrors.ServiceUnavailable("MONITOR_SYNC_UNAVAILABLE", "Monitor sync data source is unavailable")
	}
	out := &ExtMonitorSyncPage{
		Mode: runtime.Mode, V3Active: runtime.V3Active(), ServerTime: s.now().UTC(),
		Metrics: []ExtMonitorMetricFact{}, Errors: []ExtMonitorErrorFact{}, Latency: []ExtMonitorLatencyFact{},
		Probes: []ExtMonitorDesensitizedProbe{}, NextProbeID: q.ProbeAfterID,
		Groups: []ExtMonitorGroup{}, NextGroupID: q.GroupAfterID, ActiveGroupIDs: []int64{},
		RequestCache: map[int64][]ExtMonitorRequestCache{},
	}
	var err error
	out.DataThrough, err = s.repo.DataThrough(ctx)
	if err != nil {
		return nil, err
	}
	groups, err := catalog.ListActiveWithoutCounts(ctx)
	if err != nil {
		return nil, err
	}
	groups = slices.DeleteFunc(groups, func(g Group) bool { return g.Status != StatusActive })
	slices.SortFunc(groups, func(a, b Group) int { return cmp.Compare(a.ID, b.ID) })
	ids := make([]int64, 0, len(groups))
	for _, g := range groups {
		ids = append(ids, g.ID)
	}
	if err := s.extSyncFacts(ctx, out, ids, q); err != nil {
		return nil, err
	}
	if err := extSyncProbes(ctx, repo, out, q); err != nil {
		return nil, err
	}
	if err := s.extSyncGroups(ctx, repo, out, groups, ids, q); err != nil {
		return nil, err
	}
	return out, nil
}

func extSyncProbes(ctx context.Context, repo extMonitorSyncRepo, out *ExtMonitorSyncPage, q ExtMonitorSyncQuery) error {
	probes, err := repo.ExtMonitorProbesAfter(ctx, q.ProbeAfterID, extMonitorProbeLimit+1)
	if err != nil {
		return err
	}
	budget := extMonitorProbesBytes
	for i, p := range probes {
		fits, err := extConsumeBudget(&budget, p)
		if err != nil {
			return err
		}
		if i == extMonitorProbeLimit || !fits {
			if i == 0 {
				return errExtMonitorSyncTooLarge
			}
			out.HasMoreProbes = true
			break
		}
		out.Probes = append(out.Probes, p)
		out.NextProbeID = p.ID
	}
	return nil
}

func (s *ChannelMonitorV3Service) extSyncGroups(ctx context.Context, repo extMonitorSyncRepo, out *ExtMonitorSyncPage, groups []Group, ids []int64, q ExtMonitorSyncQuery) error {
	idBudget := extMonitorActiveIDsBytes
	full, err := extConsumeBudget(&idBudget, ids)
	if err != nil {
		return err
	}
	if full {
		out.ActiveGroupIDs, out.ActiveGroupIDsComplete = ids, true
	}
	start, exact := slices.BinarySearch(ids, q.GroupAfterID)
	if exact {
		start++
	}
	end := min(len(groups), start+extMonitorGroupLimit)
	pageIDs := ids[start:end]
	pools, err := repo.GroupProbePools(ctx, pageIDs)
	if err != nil {
		return err
	}
	quota, err := repo.GroupQuotaAccounts(ctx, pageIDs)
	if err != nil {
		return err
	}
	cache := map[int64][]ChannelMonitorV3RequestCache{}
	if q.IncludeCache {
		public := make([]int64, 0, len(pageIDs))
		for _, group := range groups[start:end] {
			if !group.IsExclusive {
				public = append(public, group.ID)
			}
		}
		to := out.ServerTime.Truncate(time.Hour)
		cache, err = s.repo.GroupRequestCache(ctx, public, to.Add(-24*time.Hour), to)
		if err != nil {
			return err
		}
	}
	budget := extMonitorGroupsBytes
	for _, g := range groups[start:end] {
		status := &ChannelMonitorV3GroupStatus{}
		channelMonitorV3ApplyQuota(status, quota[g.ID], out.ServerTime)
		group := ExtMonitorGroup{ID: g.ID, Name: g.Name, Description: g.Description, Platform: g.Platform, RateMultiplier: g.RateMultiplier,
			IsExclusive: g.IsExclusive, Status: g.Status, I18n: g.I18n, ModelAllowlist: g.ModelAllowlist, ProbeSupported: channelMonitorV3ProbeGroupSupported(&g),
			PoolFingerprint: extMonitorPoolFingerprint(pools[g.ID]), PoolQuotaState: status.PoolQuotaState,
			PoolQuotaResetsAt: status.PoolQuotaResetsAt, PoolQuotaObservedAt: status.PoolQuotaObservedAt}
		stats := make([]ExtMonitorRequestCache, 0, len(cache[g.ID]))
		for _, c := range cache[g.ID] {
			stats = append(stats, ExtMonitorRequestCache(c))
		}
		fitsGroup, err := extConsumeBudget(&budget, group)
		if err != nil {
			return err
		}
		fitsCache, err := extConsumeBudget(&budget, map[int64][]ExtMonitorRequestCache{g.ID: stats})
		if err != nil {
			return err
		}
		if !fitsGroup || !fitsCache {
			if len(out.Groups) == 0 {
				return errExtMonitorSyncTooLarge
			}
			break
		}
		out.Groups = append(out.Groups, group)
		if !full {
			out.ActiveGroupIDs = append(out.ActiveGroupIDs, g.ID)
		}
		if q.IncludeCache && !g.IsExclusive {
			out.RequestCache[g.ID] = stats
		}
		out.NextGroupID = g.ID
	}
	out.HasMoreGroups = start+len(out.Groups) < len(groups)
	return nil
}

func extConsumeBudget(budget *int, v any) (bool, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return false, err
	}
	*budget -= len(raw) + 1
	return *budget >= 0, nil
}

func extMonitorPoolFingerprint(ids []int64) string {
	if len(ids) == 0 {
		return ""
	}
	ids = slices.Clone(ids)
	slices.Sort(ids)
	h := sha256.New()
	var key [8]byte
	for _, id := range slices.Compact(ids) {
		binary.BigEndian.PutUint64(key[:], uint64(id))
		_, _ = h.Write(key[:])
	}
	return hex.EncodeToString(h.Sum(nil))
}

type extFactKey struct {
	Kind       int    `json:"kind"`
	GroupID    int64  `json:"group_id"`
	Model      string `json:"model"`
	Category   string `json:"category,omitempty"`
	UpperBound int64  `json:"upper_bound,omitempty"`
}

func compareExtFactKey(a, b extFactKey) int {
	if n := cmp.Compare(a.Kind, b.Kind); n != 0 {
		return n
	}
	if n := cmp.Compare(a.GroupID, b.GroupID); n != 0 {
		return n
	}
	if n := cmp.Compare(a.Model, b.Model); n != 0 {
		return n
	}
	if n := cmp.Compare(a.Category, b.Category); n != 0 {
		return n
	}
	return cmp.Compare(a.UpperBound, b.UpperBound)
}

type extFactRow struct {
	key  extFactKey
	data any
}

func (s *ChannelMonitorV3Service) extSyncFacts(ctx context.Context, out *ExtMonitorSyncPage, ids []int64, q ExtMonitorSyncQuery) error {
	out.NextWatermark = q.Watermark
	var cursor extFactKey
	if q.FactsCursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(q.FactsCursor)
		if err != nil || json.Unmarshal(raw, &cursor) != nil || cursor.GroupID <= 0 || cursor.Kind < 1 || cursor.Kind > 3 {
			return channelMonitorV3Invalid("Invalid facts_cursor")
		}
	}
	if out.DataThrough == nil {
		return nil
	}
	start := out.ServerTime.Add(-ChannelMonitorV3History).Truncate(time.Minute)
	if start.Before(out.ServerTime.Add(-ChannelMonitorV3History)) {
		start = start.Add(time.Minute)
	}
	if q.Watermark != nil {
		next := q.Watermark.UTC().Truncate(time.Minute).Add(time.Minute)
		if next.Before(start) {
			cursor = extFactKey{}
		} else {
			start = next
		}
	}
	through := minTime(out.ServerTime, out.DataThrough.UTC()).Truncate(time.Minute)
	if !start.Before(through) {
		return nil
	}
	end := minTime(start.Add(time.Duration(q.BucketLimit)*time.Minute), through)
	facts, err := s.repo.SlotFacts(ctx, ids, start, end, time.Minute, true)
	if err != nil {
		return err
	}
	buckets := make(map[int64][]extFactRow, q.BucketLimit)
	add := func(slot time.Time, key extFactKey, data any) {
		buckets[slot.Unix()] = append(buckets[slot.Unix()], extFactRow{key, data})
	}
	for _, f := range facts.Metrics {
		add(f.Slot, extFactKey{Kind: 1, GroupID: f.GroupID, Model: f.Model}, ExtMonitorMetricFact(f))
	}
	for _, f := range facts.Errors {
		add(f.Slot, extFactKey{Kind: 2, GroupID: f.GroupID, Model: f.Model, Category: f.Category}, ExtMonitorErrorFact(f))
	}
	for _, f := range facts.Latency {
		add(f.Slot, extFactKey{Kind: 3, GroupID: f.GroupID, Model: f.Model, UpperBound: f.UpperBound}, ExtMonitorLatencyFact(f))
	}
	budget := extMonitorFactsBytes
	for slot := start; slot.Before(end); slot = slot.Add(time.Minute) {
		rows := buckets[slot.Unix()]
		slices.SortFunc(rows, func(a, b extFactRow) int { return compareExtFactKey(a.key, b.key) })
		last := cursor
		for _, row := range rows {
			if compareExtFactKey(row.key, cursor) <= 0 {
				continue
			}
			fits, err := extConsumeBudget(&budget, row.data)
			if err != nil {
				return err
			}
			if !fits {
				if len(out.Metrics)+len(out.Errors)+len(out.Latency) == 0 {
					return errExtMonitorSyncTooLarge
				}
				previous := slot.Add(-time.Minute)
				out.NextWatermark, out.HasMoreFacts = &previous, true
				if last.Kind != 0 {
					raw, err := json.Marshal(last)
					if err != nil {
						return err
					}
					out.NextFactsCursor = base64.RawURLEncoding.EncodeToString(raw)
				}
				return nil
			}
			last = row.key
			switch value := row.data.(type) {
			case ExtMonitorMetricFact:
				out.Metrics = append(out.Metrics, value)
			case ExtMonitorErrorFact:
				out.Errors = append(out.Errors, value)
			case ExtMonitorLatencyFact:
				out.Latency = append(out.Latency, value)
			}
		}
		cursor = extFactKey{}
	}
	previous := end.Add(-time.Minute)
	out.NextWatermark, out.HasMoreFacts = &previous, end.Before(through)
	return nil
}
