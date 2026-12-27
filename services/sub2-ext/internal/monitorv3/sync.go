package monitorv3

import (
	"context"
	"log/slog"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/coreclient"
	"github.com/jackc/pgx/v5"
)

// applyPage couples each mirror write with its corresponding durable cursor.
// The metadata union survives process loss and is only consumed at sweep end.
func (r *channelMonitorV3Repository) applyPage(ctx context.Context, q coreclient.ExtMonitorSyncQuery, p coreclient.ExtMonitorSyncPage, groups, paused bool) error {
	if err := checkPage(q, p, groups); err != nil {
		return err
	}
	drained := !p.HasMoreFacts && !p.HasMoreProbes && (!groups || !p.HasMoreGroups)
	err := pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		var b pgx.Batch
		for _, f := range p.Metrics {
			b.Queue(`INSERT INTO ext_monitor_v3_v2_metrics VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
    ON CONFLICT (group_id,model,slot) DO UPDATE SET success=EXCLUDED.success,errors=EXCLUDED.errors,openai_faults=EXCLUDED.openai_faults,openai_coverage_missing=EXCLUDED.openai_coverage_missing,input_tokens=EXCLUDED.input_tokens,cache_creation_tokens=EXCLUDED.cache_creation_tokens,cache_read_tokens=EXCLUDED.cache_read_tokens`, f.GroupID, f.Model, f.Slot, f.Success, f.Errors, f.OpenAIFaults, f.OpenAICoverageMissing, f.InputTokens, f.CacheCreationTokens, f.CacheReadTokens)
		}
		for _, f := range p.Errors {
			b.Queue(`INSERT INTO ext_monitor_v3_v2_errors VALUES ($1,$2,$3,$4,$5) ON CONFLICT (group_id,model,slot,category) DO UPDATE SET errors=EXCLUDED.errors`, f.GroupID, f.Model, f.Slot, f.Category, f.Errors)
		}
		for _, f := range p.Latency {
			b.Queue(`INSERT INTO ext_monitor_v3_v2_latency VALUES ($1,$2,$3,$4,$5) ON CONFLICT (group_id,model,slot,upper_bound_ms) DO UPDATE SET count=EXCLUDED.count`, f.GroupID, f.Model, f.Slot, f.UpperBound, f.Count)
		}
		for _, f := range p.Probes {
			b.Queue(`INSERT INTO ext_monitor_v3_group_probes VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15) ON CONFLICT (id) DO NOTHING`, f.ID, f.GroupID, f.Model, f.Slot, f.FinishedAt, f.Outcome, f.LatencyMs, f.TTFTMs, f.CacheInputTokens, f.CacheReadTokens, f.InputTokens, f.OutputTokens, f.AttemptCount, f.MissingUsageAttempts, f.ProbeMetricsVersion)
		}
		if groups {
			for _, g := range p.Groups {
				if g.I18n == nil {
					g.I18n = coreclient.GroupI18n{}
				}
				b.Queue(`INSERT INTO ext_monitor_v3_groups VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
    ON CONFLICT (id) DO UPDATE SET name=EXCLUDED.name,description=EXCLUDED.description,platform=EXCLUDED.platform,rate_multiplier=EXCLUDED.rate_multiplier,is_exclusive=EXCLUDED.is_exclusive,status=EXCLUDED.status,i18n=EXCLUDED.i18n,model_allowlist=EXCLUDED.model_allowlist,probe_supported=EXCLUDED.probe_supported,pool_fingerprint=EXCLUDED.pool_fingerprint,pool_quota_state=EXCLUDED.pool_quota_state,pool_quota_resets_at=EXCLUDED.pool_quota_resets_at,pool_quota_observed_at=EXCLUDED.pool_quota_observed_at,updated_at=EXCLUDED.updated_at`, g.ID, g.Name, g.Description, g.Platform, g.RateMultiplier, g.IsExclusive, g.Status, g.I18n, g.ModelAllowlist, g.ProbeSupported, g.PoolFingerprint, g.PoolQuotaState, g.PoolQuotaResetsAt, g.PoolQuotaObservedAt, p.ServerTime)
				// Core computes an authoritative cache window for this group on this page.
				b.Queue(`DELETE FROM ext_monitor_v3_request_cache WHERE group_id=$1`, g.ID)
				for _, f := range p.RequestCache[g.ID] {
					b.Queue(`INSERT INTO ext_monitor_v3_request_cache VALUES ($1,$2,$3,$4,$5,$6)`, g.ID, f.HourStart, f.Requests, f.InputTokens, f.CacheCreationTokens, f.CacheReadTokens)
				}
			}
			if p.ActiveGroupIDsComplete {
				b.Queue(`DELETE FROM ext_monitor_v3_group_sweep_seen`)
			}
			b.Queue(`INSERT INTO ext_monitor_v3_group_sweep_seen SELECT unnest($1::bigint[]) ON CONFLICT DO NOTHING`, p.ActiveGroupIDs)
			next := p.NextGroupID
			if !p.HasMoreGroups {
				next = 0
				// Disabled and deleted groups are indistinguishable on the active-only
				// wire. Drop metadata/cache, not operator-authored rows: the LEFT JOIN
				// makes stale references invisible, and reactivation restores them.
				b.Queue(`DELETE FROM ext_monitor_v3_groups g WHERE NOT EXISTS (SELECT 1 FROM ext_monitor_v3_group_sweep_seen x WHERE x.id=g.id)`)
				b.Queue(`DELETE FROM ext_monitor_v3_request_cache c WHERE NOT EXISTS (SELECT 1 FROM ext_monitor_v3_groups g WHERE g.id=c.group_id)`)
				b.Queue(`DELETE FROM ext_monitor_v3_group_sweep_seen`)
				b.Queue(`UPDATE ext_monitor_v3_sync_state SET group_sweep=group_sweep+1 WHERE id=1`)
			}
			b.Queue(`UPDATE ext_monitor_v3_sync_state SET group_after_id=$1 WHERE id=1`, next)
		}
		// Do not advertise the producer's freshness ahead of the last fully copied
		// minute. NextWatermark is inclusive; DataThrough is an exclusive boundary.
		through := p.DataThrough
		if p.HasMoreFacts && p.NextWatermark != nil && through != nil {
			safe := p.NextWatermark.Add(time.Minute)
			if safe.Before(*through) {
				through = &safe
			}
		}
		b.Queue(`UPDATE ext_monitor_v3_sync_state SET mode=$1,v3_active=$2,data_through=$3,facts_watermark=$4,facts_cursor=$5,probe_after_id=$6,last_synced_at=$7,updated_at=clock_timestamp() WHERE id=1`, p.Mode, p.V3Active, through, p.NextWatermark, p.NextFactsCursor, p.NextProbeID, p.ServerTime)
		if drained {
			b.Queue(`UPDATE ext_monitor_v3_sync_state SET initial_sync_complete=TRUE WHERE id=1 AND NOT initial_sync_complete`)
		}
		return tx.SendBatch(ctx, &b).Close()
	})
	if err != nil || !drained || paused {
		return err
	}
	// Never age data out ahead of the fully committed producer watermark.
	// Probe-only pages can lack a facts watermark.
	through := p.ServerTime
	for _, stamp := range []*time.Time{p.NextWatermark, p.DataThrough} {
		if stamp != nil && stamp.Before(through) {
			through = *stamp
		}
	}
	if err := r.cleanupHistory(ctx, through.Add(-ChannelMonitorV3History-24*time.Hour)); err != nil {
		slog.WarnContext(ctx, "monitor history cleanup deferred", "error", err)
	}
	return nil
}

const cleanupBatchSize = 300

func (r *channelMonitorV3Repository) cleanupHistory(ctx context.Context, cutoff time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	// Each statement commits independently. Skip busy tuples rather than
	// extending the sync lock for historical rows.
	for _, table := range []string{"ext_monitor_v3_v2_metrics", "ext_monitor_v3_v2_errors", "ext_monitor_v3_v2_latency", "ext_monitor_v3_group_probes"} {
		if _, err := r.db.Exec(ctx, `DELETE FROM `+table+` WHERE ctid IN
 (SELECT ctid FROM `+table+` WHERE slot < $1 LIMIT $2 FOR UPDATE SKIP LOCKED)`, cutoff, cleanupBatchSize); err != nil {
			return err
		}
	}
	return nil
}
