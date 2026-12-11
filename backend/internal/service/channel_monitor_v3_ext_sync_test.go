package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type extMonitorDenseRepo struct {
	ChannelMonitorV3Repository
	slot  time.Time
	count int
}

func (r extMonitorDenseRepo) SlotFacts(_ context.Context, _ []int64, from, to time.Time, _ time.Duration, _ bool) (*ChannelMonitorV3Facts, error) {
	f := &ChannelMonitorV3Facts{}
	if r.slot.Before(from) || !r.slot.Before(to) {
		return f, nil
	}
	for i := r.count - 1; i >= 0; i-- {
		model := fmt.Sprintf("%04d-%s", i, strings.Repeat("界", 39))
		f.Metrics = append(f.Metrics, ChannelMonitorV3Fact{GroupID: 1, Model: model, Slot: r.slot, Success: 1})
	}
	f.Errors = []ChannelMonitorV3ErrorFact{{GroupID: 1, Model: "end", Slot: r.slot, Category: "timeout", Errors: 1}}
	f.Latency = []ChannelMonitorV3LatencyFact{{GroupID: 1, Model: "end", Slot: r.slot, UpperBound: 1000, Count: 1}}
	return f, nil
}

func (r extMonitorDenseRepo) DataThrough(context.Context) (*time.Time, error) {
	through := r.slot.Add(time.Minute)
	return &through, nil
}

func (r extMonitorDenseRepo) ExtMonitorProbesAfter(_ context.Context, after int64, limit int) ([]ExtMonitorDesensitizedProbe, error) {
	var out []ExtMonitorDesensitizedProbe
	for id := after + 1; id <= 501 && len(out) < limit; id++ {
		out = append(out, ExtMonitorDesensitizedProbe{ID: id, GroupID: 1, Model: strings.Repeat("界", 39), Slot: r.slot, FinishedAt: r.slot, Outcome: "success"})
	}
	return out, nil
}

func (extMonitorDenseRepo) GroupProbePools(context.Context, []int64) (map[int64][]int64, error) {
	return nil, nil
}
func (extMonitorDenseRepo) GroupQuotaAccounts(context.Context, []int64) (map[int64][]Account, error) {
	return nil, nil
}
func (extMonitorDenseRepo) GroupRequestCache(_ context.Context, ids []int64, from, _ time.Time) (map[int64][]ChannelMonitorV3RequestCache, error) {
	cache := map[int64][]ChannelMonitorV3RequestCache{}
	for _, id := range ids {
		for i := range 24 {
			cache[id] = append(cache[id], ChannelMonitorV3RequestCache{HourStart: from.Add(time.Duration(i) * time.Hour), Requests: 1, InputTokens: 123})
		}
	}
	return cache, nil
}

type extMonitorDenseGroups struct{}

func (extMonitorDenseGroups) GetByID(context.Context, int64) (*Group, error) {
	return nil, ErrGroupNotFound
}
func (extMonitorDenseGroups) ListActiveWithoutCounts(context.Context) ([]Group, error) {
	var groups []Group
	for i := range 130 {
		groups = append(groups, Group{ID: int64(i + 1), Status: StatusActive, Name: strings.Repeat("界", 29)})
	}
	return groups, nil
}

func TestExtMonitorSyncDenseStreamsAdvanceIndependently(t *testing.T) {
	const totalFacts = 1800
	slot := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	repo := extMonitorDenseRepo{slot: slot, count: totalFacts}
	s := NewChannelMonitorV3Service(repo, extMonitorDenseGroups{})
	s.now = func() time.Time { return slot.Add(2 * time.Minute) }
	watermark := slot.Add(-time.Minute)
	q := ExtMonitorSyncQuery{Watermark: &watermark, BucketLimit: 1, IncludeCache: true}
	processed := 0
	var probes, groups int64
	errRows, latencyRows := 0, 0
	for i := 0; ; i++ {
		require.Less(t, i, 20, "cursors must terminate")
		page, err := s.ExtSync(t.Context(), ChannelMonitorRuntime{Mode: ChannelMonitorModeV3, Enabled: true}, q)
		require.NoError(t, err)
		if i == 0 {
			require.True(t, page.HasMoreFacts)
			require.Equal(t, watermark, *page.NextWatermark)
			require.NotEmpty(t, page.NextFactsCursor)
			require.True(t, page.HasMoreGroups)
			require.True(t, page.HasMoreProbes)
		}
		wire, err := json.Marshal(page)
		require.NoError(t, err)
		require.Less(t, len(wire), ExtMonitorV3BodyLimit)
		for _, fact := range page.Metrics {
			require.True(t, strings.HasPrefix(fact.Model, fmt.Sprintf("%04d-", processed)), fact.Model)
			processed++
		}
		errRows += len(page.Errors)
		latencyRows += len(page.Latency)
		for _, probe := range page.Probes {
			probes++
			require.Equal(t, probes, probe.ID)
		}
		for _, group := range page.Groups {
			groups++
			require.Equal(t, groups, group.ID)
			require.Len(t, page.RequestCache[group.ID], 24)
		}
		require.True(t, page.ActiveGroupIDsComplete)
		require.Len(t, page.ActiveGroupIDs, 130)
		q.Watermark, q.FactsCursor = page.NextWatermark, page.NextFactsCursor
		q.ProbeAfterID, q.GroupAfterID = page.NextProbeID, page.NextGroupID
		if !page.HasMoreFacts && !page.HasMoreProbes && !page.HasMoreGroups {
			break
		}
	}
	require.Equal(t, totalFacts, processed)
	require.Equal(t, 1, errRows)
	require.Equal(t, 1, latencyRows)
	require.Equal(t, int64(501), probes)
	require.Equal(t, int64(130), groups)
	require.Equal(t, slot, *q.Watermark)
}

func TestExtMonitorProbeConfigStrictlyBeyondStaleBoundary(t *testing.T) {
	start := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	now := start.Add(15 * time.Minute)
	m := &ExtMonitorV3{state: "ext", now: func() time.Time { return now }}
	m.probeConfig.Store(&extMonitorProbeSnapshot{revision: 1, receivedAt: start})
	_, err := m.activeProbeConfig(t.Context())
	require.NoError(t, err)
	now = now.Add(time.Nanosecond)
	_, err = m.activeProbeConfig(t.Context())
	require.ErrorIs(t, err, errExtMonitorProbeUnavailable)
	require.Equal(t, uint64(1), m.MetricsSnapshot().ProbeConfigStaleTotal)
}

func TestValidExtMonitorGroupStatusAcceptsObservedAndIdleOperational(t *testing.T) {
	base := time.Date(2026, 12, 11, 14, 0, 0, 0, time.UTC)
	rate := 99.5
	status := &ChannelMonitorV3GroupStatus{
		Status:             ChannelMonitorV3StatusOperational,
		Source:             "none",
		WindowMinutes:      1440,
		RequestSampleState: "ready",
		RequestSuccessRate: &rate,
		Cells: []ChannelMonitorV3GroupCell{
			{Start: base, Status: ChannelMonitorV3StatusOperational, Source: "none"},
			{Start: base.Add(10 * time.Minute), Status: "observed", Source: "requests"},
			{Start: base.Add(20 * time.Minute), Status: ChannelMonitorV3StatusDegraded, Source: "requests"},
			{Start: base.Add(30 * time.Minute), Status: ChannelMonitorV3StatusDown, Source: "probe"},
		},
	}
	require.True(t, validExtMonitorGroupStatus(status))
	status.Cells[0].Status = "invalid_state"
	require.False(t, validExtMonitorGroupStatus(status))
}
