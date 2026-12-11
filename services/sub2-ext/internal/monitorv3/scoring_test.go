package monitorv3

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSustainedIncidentDoesNotEndUntilRecoveryIsObserved(t *testing.T) {
	first := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	cells := []*ChannelMonitorV3Cell{{Start: first, Status: "down"}, {Start: first.Add(5 * time.Minute), Status: "down"}, nil}
	all := channelMonitorV3RunsFromCells(ChannelMonitorV3Component{}, cells, 5*time.Minute, first.Add(20*time.Minute), true)
	require.Len(t, all, 1)
	require.Nil(t, all[0].EndedAt)
	cells = append(cells, &ChannelMonitorV3Cell{Start: first.Add(15 * time.Minute), Status: "operational"})
	all = channelMonitorV3RunsFromCells(ChannelMonitorV3Component{}, cells, 5*time.Minute, first.Add(20*time.Minute), false)
	require.Len(t, all, 1)
	require.Equal(t, *all[0].EndedAt, cells[3].Start)
}

func TestOpenAIScoringKeepsFaultsSeparateFromDiagnosticErrors(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	cfg := ChannelMonitorV3Config{MinRequests: 1, DownErrorRate: .2, DegradedErrorRate: .05, DegradedTTFTMs: 10000}
	component := ChannelMonitorV3Component{GroupID: 1}
	facts := &ChannelMonitorV3Facts{Metrics: []ChannelMonitorV3Fact{{GroupID: 1, Slot: now, Success: 20, Errors: 20, OpenAIFaults: 1}}, Latency: []ChannelMonitorV3LatencyFact{{GroupID: 1, Slot: now, UpperBound: 30000, Count: 20}}}
	for _, tt := range []struct {
		policy channelMonitorV3ScorePolicy
		status string
	}{{channelMonitorV3Diagnostic, "down"}, {channelMonitorV3OpenAIFaults, "operational"}} {
		a := tt.policy.accumulate(cfg, component, facts, now, 1, time.Minute)
		require.Equal(t, tt.status, tt.policy.cells(cfg, component, a, now, time.Minute, false)[0].Status)
	}
}

func TestPublicGroupCellStatusThresholds(t *testing.T) {
	cases := []struct {
		name    string
		success int64
		errors  int64
		want    string
	}{
		{name: "single transient error stays operational", success: 0, errors: 1, want: ChannelMonitorV3StatusOperational},
		{name: "two transient errors stay operational", success: 0, errors: 2, want: ChannelMonitorV3StatusOperational},
		{name: "40 percent error rate stays operational", success: 6, errors: 4, want: ChannelMonitorV3StatusOperational},
		{name: "50 percent with 3 errors becomes degraded", success: 3, errors: 3, want: ChannelMonitorV3StatusDegraded},
		{name: "90 percent with 18 errors stays degraded", success: 2, errors: 18, want: ChannelMonitorV3StatusDegraded},
		{name: "95 percent with 19 errors becomes down", success: 1, errors: 19, want: ChannelMonitorV3StatusDown},
		{name: "100 percent with 3 errors becomes down", success: 0, errors: 3, want: ChannelMonitorV3StatusDown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := publicGroupCellStatus(channelMonitorV3Acc{success: tc.success, errors: tc.errors})
			require.Equal(t, tc.want, got)
		})
	}
}

type stubPlazaRepo struct {
	ChannelMonitorV3Repository
	facts   *ChannelMonitorV3Facts
	through *time.Time
	cache   map[int64][]ChannelMonitorV3RequestCache
	probes  []ChannelMonitorV3GroupProbeResult
}

func (r *stubPlazaRepo) SlotFacts(_ context.Context, _ []int64, from, to time.Time, _ time.Duration, _ bool) (*ChannelMonitorV3Facts, error) {
	out := &ChannelMonitorV3Facts{}
	if r.facts == nil {
		return out, nil
	}
	for _, m := range r.facts.Metrics {
		if !m.Slot.Before(from) && m.Slot.Before(to) {
			out.Metrics = append(out.Metrics, m)
		}
	}
	for _, e := range r.facts.Errors {
		if !e.Slot.Before(from) && e.Slot.Before(to) {
			out.Errors = append(out.Errors, e)
		}
	}
	for _, l := range r.facts.Latency {
		if !l.Slot.Before(from) && l.Slot.Before(to) {
			out.Latency = append(out.Latency, l)
		}
	}
	return out, nil
}

func (r *stubPlazaRepo) DataThrough(context.Context) (*time.Time, error) { return r.through, nil }
func (r *stubPlazaRepo) GroupRequestCache(context.Context, []int64, time.Time, time.Time) (map[int64][]ChannelMonitorV3RequestCache, error) {
	return r.cache, nil
}
func (r *stubPlazaRepo) GroupProbes(context.Context, []int64, time.Time, time.Time) ([]ChannelMonitorV3GroupProbeResult, error) {
	return r.probes, nil
}

func TestPlazaStatusesIdleHealthyVsStale(t *testing.T) {
	now := time.Date(2026, 12, 11, 14, 35, 0, 0, time.UTC)
	fresh := now.Add(-2 * time.Minute)
	stale := now.Add(-15 * time.Minute)
	groups := []Group{{ID: 10, Name: "Claude MAX", Platform: "anthropic", Status: StatusActive}}
	cfg := &ChannelMonitorV3Config{MinRequests: 1, DownErrorRate: 0.2, DegradedErrorRate: 0.05, DegradedTTFTMs: 10000}

	svc := NewChannelMonitorV3Service(&stubPlazaRepo{through: &fresh}, nil)
	svc.now = func() time.Time { return now }
	got, err := svc.plazaStatuses(context.Background(), groups, cfg)
	require.NoError(t, err)
	st := got[10]
	require.Equal(t, ChannelMonitorV3StatusOperational, st.Status)
	require.Equal(t, "none", st.Source)
	require.NotNil(t, st.CheckedAt)
	require.Equal(t, fresh, *st.CheckedAt)
	require.Len(t, st.Cells, 72)
	for _, cell := range st.Cells {
		require.Equal(t, ChannelMonitorV3StatusOperational, cell.Status)
		require.Equal(t, "none", cell.Source)
	}

	staleSvc := NewChannelMonitorV3Service(&stubPlazaRepo{through: &stale}, nil)
	staleSvc.now = func() time.Time { return now }
	gotStale, err := staleSvc.plazaStatuses(context.Background(), groups, cfg)
	require.NoError(t, err)
	stStale := gotStale[10]
	require.Equal(t, ChannelMonitorV3StatusUnknown, stStale.Status)
	require.Equal(t, "stale", stStale.RequestSampleState)
	require.Nil(t, stStale.CheckedAt)
	for _, cell := range stStale.Cells {
		require.Equal(t, ChannelMonitorV3StatusUnknown, cell.Status)
		require.Equal(t, "none", cell.Source)
	}
}

func TestPlazaStatusesFallback24hAndResilientClaudeScoring(t *testing.T) {
	now := time.Date(2026, 12, 11, 14, 35, 0, 0, time.UTC)
	fresh := now.Add(-1 * time.Minute)
	lastSlot := now.Truncate(10 * time.Minute)
	oldSlot := lastSlot.Add(-16 * time.Hour) // Inside 24h fallback, outside 180m & 12h strip
	degradedSlot := lastSlot.Add(-20 * time.Minute)
	downSlot := lastSlot.Add(-30 * time.Minute)
	probeFailSlot := lastSlot.Add(-40 * time.Minute)
	probeFailFinished := probeFailSlot.Add(30 * time.Second)

	facts := &ChannelMonitorV3Facts{
		Metrics: []ChannelMonitorV3Fact{
			// 16h ago: 24 successes to satisfy 24h fallback minimum (20)
			{GroupID: 10, Slot: oldSlot, Success: 24, Errors: 0},
			// Current 10m slot: slow TTFT + 10 client invalid_request + 1 transient upstream error -> stays operational
			{GroupID: 10, Slot: lastSlot, Success: 5, Errors: 11},
			// 20m ago: 3 upstream errors out of 6 counted (50%) -> degraded
			{GroupID: 10, Slot: degradedSlot, Success: 3, Errors: 3},
			// 30m ago: 4 upstream errors out of 4 counted (100%) -> down
			{GroupID: 10, Slot: downSlot, Success: 0, Errors: 4},
		},
		Errors: []ChannelMonitorV3ErrorFact{
			{GroupID: 10, Slot: lastSlot, Category: "invalid_request", Errors: 10},
			{GroupID: 10, Slot: lastSlot, Category: "upstream_5xx", Errors: 1},
			{GroupID: 10, Slot: degradedSlot, Category: "upstream_5xx", Errors: 3},
			{GroupID: 10, Slot: downSlot, Category: "upstream_5xx", Errors: 4},
		},
		Latency: []ChannelMonitorV3LatencyFact{
			{GroupID: 10, Slot: oldSlot, UpperBound: 2000, Count: 24},
			// Slow TTFT (30s) in current slot must NOT turn Claude public card yellow
			{GroupID: 10, Slot: lastSlot, UpperBound: 30000, Count: 5},
		},
	}
	probes := []ChannelMonitorV3GroupProbeResult{{
		ID: 1, GroupID: 10, Model: "claude-haiku", Slot: probeFailSlot, FinishedAt: &probeFailFinished, Outcome: "failure",
	}}
	cfg := &ChannelMonitorV3Config{
		MinRequests:       1,
		DownErrorRate:     0.2,
		DegradedErrorRate: 0.05,
		DegradedTTFTMs:    10000,
		GroupProbe: ChannelMonitorV3GroupProbeConfig{
			Enabled: true,
			Groups:  []ChannelMonitorV3GroupProbeTarget{{GroupID: 10, Model: "claude-haiku", Enabled: true}},
		},
	}
	groups := []Group{{ID: 10, Name: "Claude MAX", Platform: "anthropic", Status: StatusActive}}
	svc := NewChannelMonitorV3Service(&stubPlazaRepo{facts: facts, through: &fresh, probes: probes}, nil)
	svc.now = func() time.Time { return now }

	got, err := svc.plazaStatuses(context.Background(), groups, cfg)
	require.NoError(t, err)
	st := got[10]

	// 180m has only 16 counted requests (after excluding 10 invalid_request), so it falls back to 24h (40 counted).
	require.Equal(t, "ready", st.RequestSampleState)
	require.Equal(t, ChannelMonitorV3GroupFallbackWindowMinutes, st.WindowMinutes)
	require.NotNil(t, st.RequestSuccessRate)
	require.InDelta(t, 80.0, *st.RequestSuccessRate, 0.01) // 32 / (32 + 8)
	require.NotNil(t, st.TTFTP50Ms)
	require.Equal(t, int64(2000), *st.TTFTP50Ms)

	// Verify specific 10m cell states on the 72-cell timeline.
	cellByStart := map[time.Time]ChannelMonitorV3GroupCell{}
	for _, cell := range st.Cells {
		cellByStart[cell.Start] = cell
	}
	require.Equal(t, ChannelMonitorV3StatusOperational, cellByStart[lastSlot].Status)
	require.Equal(t, "requests", cellByStart[lastSlot].Source)
	require.Equal(t, ChannelMonitorV3StatusDegraded, cellByStart[degradedSlot].Status)
	require.Equal(t, ChannelMonitorV3StatusDown, cellByStart[downSlot].Status)
	require.Equal(t, ChannelMonitorV3StatusDown, cellByStart[probeFailSlot].Status)
	require.Equal(t, "probe", cellByStart[probeFailSlot].Source)
	// Idle slot stays operational with source="none".
	idleSlot := lastSlot.Add(-50 * time.Minute)
	require.Equal(t, ChannelMonitorV3StatusOperational, cellByStart[idleSlot].Status)
	require.Equal(t, "none", cellByStart[idleSlot].Source)

	// Overall status reflects latest slot (operational).
	require.Equal(t, ChannelMonitorV3StatusOperational, st.Status)
	require.Equal(t, "requests", st.Source)
}

func TestPlazaStatusesPrefers180mWindowWhenQualified(t *testing.T) {
	now := time.Date(2026, 12, 11, 14, 35, 0, 0, time.UTC)
	fresh := now.Add(-1 * time.Minute)
	lastSlot := now.Truncate(10 * time.Minute)
	oldSlot := lastSlot.Add(-10 * time.Hour)
	facts := &ChannelMonitorV3Facts{
		Metrics: []ChannelMonitorV3Fact{
			{GroupID: 10, Slot: oldSlot, Success: 10, Errors: 10},
			{GroupID: 10, Slot: lastSlot, Success: 25, Errors: 0},
		},
		Latency: []ChannelMonitorV3LatencyFact{
			{GroupID: 10, Slot: lastSlot, UpperBound: 3000, Count: 25},
		},
	}
	svc := NewChannelMonitorV3Service(&stubPlazaRepo{facts: facts, through: &fresh}, nil)
	svc.now = func() time.Time { return now }
	groups := []Group{{ID: 10, Name: "Claude MAX", Platform: "anthropic", Status: StatusActive}}
	cfg := &ChannelMonitorV3Config{MinRequests: 1, DownErrorRate: 0.2, DegradedErrorRate: 0.05, DegradedTTFTMs: 10000}

	got, err := svc.plazaStatuses(context.Background(), groups, cfg)
	require.NoError(t, err)
	st := got[10]
	require.Equal(t, "ready", st.RequestSampleState)
	require.Equal(t, ChannelMonitorV3GroupWindowMinutes, st.WindowMinutes)
	require.NotNil(t, st.RequestSuccessRate)
	require.InDelta(t, 100.0, *st.RequestSuccessRate, 0.01)
	require.NotNil(t, st.TTFTP50Ms)
	require.Equal(t, int64(3000), *st.TTFTP50Ms)
}
