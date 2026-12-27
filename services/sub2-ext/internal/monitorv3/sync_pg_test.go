package monitorv3

import (
	"context"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/coreclient"
	"github.com/Turtle-Li/sub2-ext/internal/migrations"
	"github.com/Turtle-Li/sub2-ext/internal/testpg"
	"github.com/stretchr/testify/require"
)

func monitorRepository(t *testing.T) *channelMonitorV3Repository {
	t.Helper()
	db := testpg.Open(t)
	require.NoError(t, migrations.Apply(t.Context(), db))
	return &channelMonitorV3Repository{db: db}
}
func scanOne[T any](t *testing.T, r *channelMonitorV3Repository, q string, args ...any) T {
	t.Helper()
	var v T
	require.NoError(t, r.db.QueryRow(t.Context(), q, args...).Scan(&v))
	return v
}
func activeGroup(id int64, pool string) coreclient.ExtMonitorGroup {
	return coreclient.ExtMonitorGroup{ID: id, Name: "synced", Status: "active", Platform: "anthropic", RateMultiplier: 1, PoolFingerprint: pool, ProbeSupported: true}
}
func TestInterruptedPartialMetadataSweepKeepsGroupsUntilDurableUnionCompletes(t *testing.T) {
	r := monitorRepository(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Minute)
	apply := func(p coreclient.ExtMonitorSyncPage, paused bool) {
		t.Helper()
		q, err := r.syncQuery(ctx)
		require.NoError(t, err)
		require.NoError(t, r.applyPage(ctx, q, p, true, paused))
	}
	apply(coreclient.ExtMonitorSyncPage{Mode: "v3", V3Active: true, ServerTime: now, ActiveGroupIDsComplete: true, ActiveGroupIDs: []int64{1, 2, 3}, Groups: []coreclient.ExtMonitorGroup{activeGroup(1, "a"), activeGroup(2, "a"), activeGroup(3, "b")}}, false)
	c, err := r.CreateComponent(ctx, ChannelMonitorV3ComponentInput{GroupID: 3, Name: "authored", Visibility: "public", Enabled: true})
	require.NoError(t, err)
	apply(coreclient.ExtMonitorSyncPage{Mode: "v3", V3Active: true, ServerTime: now, ActiveGroupIDs: []int64{1}, Groups: []coreclient.ExtMonitorGroup{activeGroup(1, "a")}, NextGroupID: 1, HasMoreGroups: true}, false)
	require.EqualValues(t, 3, scanOne[int64](t, r, `SELECT count(*) FROM ext_monitor_v3_groups`))
	// Recreate the adapter, proving the seen union is not process memory.
	r = &channelMonitorV3Repository{db: r.db}
	q, err := r.syncQuery(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, q.GroupAfterID)
	apply(coreclient.ExtMonitorSyncPage{Mode: "v3", V3Active: true, ServerTime: now, ActiveGroupIDs: []int64{2}, Groups: []coreclient.ExtMonitorGroup{activeGroup(2, "a")}, NextGroupID: 2}, false)
	require.EqualValues(t, 2, scanOne[int64](t, r, `SELECT count(*) FROM ext_monitor_v3_groups`))
	require.Zero(t, scanOne[int64](t, r, `SELECT count(*) FROM ext_monitor_v3_group_sweep_seen`))
	stale, err := r.GetComponent(ctx, c.ID)
	require.NoError(t, err)
	require.True(t, stale.GroupDeleted)
	require.False(t, (ChannelMonitorV3Viewer{Anonymous: true}).canSee(*stale))
	require.True(t, (ChannelMonitorV3Viewer{Admin: true}).canSee(*stale))
}

func TestRejectedProbeRollsBackFactsAndAllCursors(t *testing.T) {
	r := monitorRepository(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Minute)
	old := now.Add(-time.Minute)
	q, err := r.syncQuery(ctx)
	require.NoError(t, err)
	p := coreclient.ExtMonitorSyncPage{Mode: "v3", V3Active: true, DataThrough: &now, ServerTime: now, NextWatermark: &old, NextProbeID: 8,
		Metrics: []coreclient.ExtMonitorMetricFact{{GroupID: 1, Model: "m", Slot: old, Success: 5}},
		Probes:  []coreclient.ExtMonitorDesensitizedProbe{{ID: 8, GroupID: 1, Model: "m", Slot: old, FinishedAt: now, Outcome: "pending"}}}
	require.Error(t, r.applyPage(ctx, q, p, true, false))
	require.Zero(t, scanOne[int64](t, r, `SELECT count(*) FROM ext_monitor_v3_v2_metrics`))
	got, err := r.syncQuery(ctx)
	require.NoError(t, err)
	require.Equal(t, q, got)
	require.False(t, scanOne[bool](t, r, `SELECT initial_sync_complete FROM ext_monitor_v3_sync_state`))
}

func TestContinuationCommitsUpsertsAndOnlyAdvertisesFullyCoveredMinutes(t *testing.T) {
	r := monitorRepository(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Minute)
	complete := now.Add(-10 * time.Minute)
	q, err := r.syncQuery(ctx)
	require.NoError(t, err)
	p := coreclient.ExtMonitorSyncPage{Mode: "v3", V3Active: true, DataThrough: &now, ServerTime: now, NextWatermark: &complete, NextFactsCursor: "opaque", HasMoreFacts: true,
		Metrics: []coreclient.ExtMonitorMetricFact{{GroupID: 1, Model: "m", Slot: complete, Success: 5}}}
	require.NoError(t, r.applyPage(ctx, q, p, true, false))
	progress, err := r.DataThrough(ctx)
	require.NoError(t, err)
	require.True(t, complete.Add(time.Minute).Equal(*progress))
	require.False(t, scanOne[bool](t, r, `SELECT initial_sync_complete FROM ext_monitor_v3_sync_state`))
	q, err = r.syncQuery(ctx)
	require.NoError(t, err)
	require.Equal(t, "opaque", q.FactsCursor)
	last := now.Add(-time.Minute)
	p.NextWatermark = &last
	p.NextFactsCursor = ""
	p.HasMoreFacts = false
	p.Metrics[0].Success = 18
	require.NoError(t, r.applyPage(ctx, q, p, false, false))
	require.EqualValues(t, 18, scanOne[int64](t, r, `SELECT success FROM ext_monitor_v3_v2_metrics`))
	require.True(t, scanOne[bool](t, r, `SELECT initial_sync_complete FROM ext_monitor_v3_sync_state`))
	progress, err = r.DataThrough(ctx)
	require.NoError(t, err)
	require.True(t, now.Equal(*progress))
}

func TestPausedMirrorDrainsButRetainsExpiredRows(t *testing.T) {
	r := monitorRepository(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Minute)
	old := now.Add(-ChannelMonitorV3History - 25*time.Hour)
	p := coreclient.ExtMonitorSyncPage{Mode: "v3", ServerTime: now, NextProbeID: 5,
		Probes: []coreclient.ExtMonitorDesensitizedProbe{{ID: 5, GroupID: 1, Model: "m", Slot: old, FinishedAt: old, Outcome: "success"}}}
	q, err := r.syncQuery(ctx)
	require.NoError(t, err)
	require.NoError(t, r.applyPage(ctx, q, p, true, true))
	require.EqualValues(t, 1, scanOne[int64](t, r, `SELECT count(*) FROM ext_monitor_v3_group_probes`))
	q, err = r.syncQuery(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 5, q.ProbeAfterID)
	p.Probes = nil
	require.NoError(t, r.applyPage(ctx, q, p, true, false))
	require.Zero(t, scanOne[int64](t, r, `SELECT count(*) FROM ext_monitor_v3_group_probes`))
	require.Zero(t, scanOne[int64](t, r, `SELECT count(*) FROM information_schema.columns WHERE table_schema=current_schema() AND column_name='account_id' AND table_name LIKE 'ext_monitor_v3_%'`))
}

func TestSyncCleanupBoundedAndIndependentOfCursorPG(t *testing.T) {
	r := monitorRepository(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Minute)
	old := now.Add(-ChannelMonitorV3History - 25*time.Hour)
	p := coreclient.ExtMonitorSyncPage{Mode: "v3", ServerTime: now, NextProbeID: 1,
		Probes: []coreclient.ExtMonitorDesensitizedProbe{{ID: 1, GroupID: 1, Model: "m", Slot: old, FinishedAt: old, Outcome: "success"}}}
	apply := func(paused bool) {
		t.Helper()
		q, err := r.syncQuery(ctx)
		require.NoError(t, err)
		require.NoError(t, r.applyPage(ctx, q, p, true, paused))
	}
	apply(true)
	_, err := r.db.Exec(ctx, `INSERT INTO ext_monitor_v3_group_probes SELECT n,(p).* FROM generate_series(2,$1::int) n,
 LATERAL (SELECT group_id,model,slot,finished_at,outcome,latency_ms,ttft_ms,cache_input_tokens,cache_read_tokens,input_tokens,output_tokens,attempt_count,missing_usage_attempts,probe_metrics_version FROM ext_monitor_v3_group_probes WHERE id=1) p`, cleanupBatchSize+5)
	require.NoError(t, err)
	p.Probes = nil
	// A lagging producer's confirmed boundary, not wall time, owns retention.
	lagging := now.Add(-2 * time.Hour)
	p.NextWatermark = &lagging
	apply(false)
	require.EqualValues(t, cleanupBatchSize+5, scanOne[int64](t, r, "SELECT count(*) FROM ext_monitor_v3_group_probes"))
	p.NextWatermark = &now
	apply(false)
	require.EqualValues(t, 5, scanOne[int64](t, r, "SELECT count(*) FROM ext_monitor_v3_group_probes"))
	_, err = r.db.Exec(ctx, `CREATE FUNCTION block_cleanup() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'cleanup unavailable'; END $$;
 CREATE TRIGGER block_cleanup BEFORE DELETE ON ext_monitor_v3_group_probes FOR EACH ROW EXECUTE FUNCTION block_cleanup()`)
	require.NoError(t, err)
	p.NextProbeID = 1001
	p.Probes = []coreclient.ExtMonitorDesensitizedProbe{{ID: 1001, GroupID: 1, Model: "m", Slot: now, FinishedAt: now, Outcome: "success"}}
	apply(false)
	q, err := r.syncQuery(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1001, q.ProbeAfterID)
	require.EqualValues(t, 6, scanOne[int64](t, r, "SELECT count(*) FROM ext_monitor_v3_group_probes"))
}

func TestSharedProbeUsesMatchingNonemptyFingerprintsAndLiveAdmission(t *testing.T) {
	r := monitorRepository(t)
	ctx := t.Context()
	cfg := ChannelMonitorV3GroupProbeConfig{Enabled: true, Groups: []ChannelMonitorV3GroupProbeTarget{
		{GroupID: 1, Model: "claude-service", Enabled: true}, {GroupID: 2, Model: "claude-follower", Listed: new(true), SourceGroupID: 1},
	}}
	sync := func(fp string) {
		t.Helper()
		q, err := r.syncQuery(ctx)
		require.NoError(t, err)
		require.NoError(t, r.applyPage(ctx, q, coreclient.ExtMonitorSyncPage{Mode: "v3", ServerTime: time.Now().UTC(), ActiveGroupIDsComplete: true, ActiveGroupIDs: []int64{1, 2}, Groups: []coreclient.ExtMonitorGroup{activeGroup(1, "same"), activeGroup(2, fp)}}, true, false))
	}
	s := NewChannelMonitorV3Service(r, r)
	prev := func(context.Context) (*ChannelMonitorV3Config, error) { return nil, nil }
	sync("other")
	require.ErrorContains(t, s.validateSharedGroupProbes(ctx, cfg, prev), "same nonempty public account pool")
	require.Empty(t, s.sharedProbeSources(ctx, cfg, []int64{1, 2}))
	sync("same")
	require.NoError(t, s.validateSharedGroupProbes(ctx, cfg, prev))
	require.EqualValues(t, 1, s.sharedProbeSources(ctx, cfg, []int64{1, 2})[2].target.GroupID)
	require.Empty(t, s.sharedProbeSources(ctx, cfg, []int64{2}), "source must not leak when it is not visible")
}
