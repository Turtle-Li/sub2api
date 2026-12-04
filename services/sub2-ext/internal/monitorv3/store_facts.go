package monitorv3

import (
	"context"
	"errors"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/coreclient"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

type Group struct {
	ID                                     int64
	Name, Platform, Status                 string
	IsExclusive, ProbeSupported            bool
	ModelAllowlist                         GroupModelAllowlist
	PoolQuotaState                         string
	PoolQuotaResetsAt, PoolQuotaObservedAt *time.Time
}

func (r *channelMonitorV3Repository) GetByID(ctx context.Context, id int64) (*Group, error) {
	groups, err := r.groupsByID(ctx, []int64{id})
	if err != nil || len(groups) == 0 {
		return nil, err
	}
	return &groups[0], nil
}
func (r *channelMonitorV3Repository) groupsByID(ctx context.Context, ids []int64) ([]Group, error) {
	return readMirror(r, ctx, `SELECT id,name,platform,status,is_exclusive,probe_supported,model_allowlist,pool_quota_state,pool_quota_resets_at,pool_quota_observed_at FROM ext_monitor_v3_groups WHERE id=ANY($1)`, func(row pgx.CollectableRow) (g Group, err error) {
		err = row.Scan(&g.ID, &g.Name, &g.Platform, &g.Status, &g.IsExclusive, &g.ProbeSupported, &g.ModelAllowlist, &g.PoolQuotaState, &g.PoolQuotaResetsAt, &g.PoolQuotaObservedAt)
		return
	}, ids)
}
func (r *channelMonitorV3Repository) GroupProbePools(ctx context.Context, ids []int64) (map[int64]string, error) {
	rows, err := r.db.Query(ctx, `SELECT id,pool_fingerprint FROM ext_monitor_v3_groups WHERE id=ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var fp string
		if err = rows.Scan(&id, &fp); err != nil {
			return nil, err
		}
		out[id] = fp
	}
	return out, rows.Err()
}

func readMirror[T any](r *channelMonitorV3Repository, ctx context.Context, sql string, scan pgx.RowToFunc[T], args ...any) ([]T, error) {
	rows, err := r.db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scan)
}
func (r *channelMonitorV3Repository) SlotFacts(ctx context.Context, ids []int64, from, to time.Time, interval time.Duration, latency bool) (*ChannelMonitorV3Facts, error) {
	epoch := time.Unix(0, 0).UTC()
	args := []any{ids, from, to, pgtype.Interval{Microseconds: interval.Microseconds(), Valid: true}, epoch}
	var facts ChannelMonitorV3Facts
	var err error
	facts.Metrics, err = readMirror(r, ctx, `SELECT group_id,model,date_bin($4,slot,$5),SUM(success),SUM(errors),SUM(input_tokens),SUM(cache_creation_tokens),SUM(cache_read_tokens),SUM(openai_faults),BOOL_OR(openai_coverage_missing)
 FROM ext_monitor_v3_v2_metrics WHERE group_id=ANY($1) AND slot >= $2 AND slot < $3 GROUP BY 1,2,3`, func(row pgx.CollectableRow) (f ChannelMonitorV3Fact, e error) {
		e = row.Scan(&f.GroupID, &f.Model, &f.Slot, &f.Success, &f.Errors, &f.InputTokens, &f.CacheCreationTokens, &f.CacheReadTokens, &f.OpenAIFaults, &f.OpenAICoverageMissing)
		return
	}, args...)
	if err != nil {
		return nil, err
	}
	facts.Errors, err = readMirror(r, ctx, `SELECT group_id,model,date_bin($4,slot,$5),category,SUM(errors)
 FROM ext_monitor_v3_v2_errors WHERE group_id=ANY($1) AND slot >= $2 AND slot < $3 GROUP BY 1,2,3,4`, func(row pgx.CollectableRow) (f ChannelMonitorV3ErrorFact, e error) {
		e = row.Scan(&f.GroupID, &f.Model, &f.Slot, &f.Category, &f.Errors)
		return
	}, args...)
	if err != nil {
		return nil, err
	}
	if latency {
		facts.Latency, err = readMirror(r, ctx, `SELECT group_id,model,date_bin($4,slot,$5),upper_bound_ms,SUM(count)
  FROM ext_monitor_v3_v2_latency WHERE group_id=ANY($1) AND slot >= $2 AND slot < $3 GROUP BY 1,2,3,4`, func(row pgx.CollectableRow) (f ChannelMonitorV3LatencyFact, e error) {
			e = row.Scan(&f.GroupID, &f.Model, &f.Slot, &f.UpperBound, &f.Count)
			return
		}, args...)
		if err != nil {
			return nil, err
		}
	}
	return &facts, nil
}
func (r *channelMonitorV3Repository) RangeFacts(ctx context.Context, ids []int64, from, to time.Time) (*ChannelMonitorV3Facts, error) {
	// Match Core's UTC-hour inclusion rules using the minute stream it supplies.
	floor := from.Truncate(time.Hour)
	if floor.Before(from) {
		floor = floor.Add(time.Hour)
	}
	return r.SlotFacts(ctx, ids, floor, to, time.Hour, false)
}
func (r *channelMonitorV3Repository) DataThrough(ctx context.Context) (*time.Time, error) {
	var v *time.Time
	err := r.db.QueryRow(ctx, `SELECT data_through FROM ext_monitor_v3_sync_state WHERE id=1`).Scan(&v)
	return v, err
}
func (r *channelMonitorV3Repository) GroupRequestCache(ctx context.Context, ids []int64, from, to time.Time) (map[int64][]ChannelMonitorV3RequestCache, error) {
	rows, err := r.db.Query(ctx, `SELECT group_id,hour_start,requests,input_tokens,cache_creation_tokens,cache_read_tokens FROM ext_monitor_v3_request_cache WHERE group_id=ANY($1) AND hour_start >= $2 AND hour_start < $3 ORDER BY hour_start`, ids, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]ChannelMonitorV3RequestCache{}
	for rows.Next() {
		var id int64
		var f ChannelMonitorV3RequestCache
		if err = rows.Scan(&id, &f.HourStart, &f.Requests, &f.InputTokens, &f.CacheCreationTokens, &f.CacheReadTokens); err != nil {
			return nil, err
		}
		out[id] = append(out[id], f)
	}
	return out, rows.Err()
}
func (r *channelMonitorV3Repository) GroupProbes(ctx context.Context, ids []int64, from, to time.Time) ([]ChannelMonitorV3GroupProbeResult, error) {
	return readMirror(r, ctx, `SELECT id,group_id,model,slot,finished_at,outcome,latency_ms,ttft_ms,cache_input_tokens,cache_read_tokens,input_tokens,output_tokens,COALESCE(attempt_count,0),missing_usage_attempts FROM ext_monitor_v3_group_probes WHERE group_id=ANY($1) AND slot >= $2 AND slot < $3 ORDER BY slot,id`, func(row pgx.CollectableRow) (f ChannelMonitorV3GroupProbeResult, e error) {
		e = row.Scan(&f.ID, &f.GroupID, &f.Model, &f.Slot, &f.FinishedAt, &f.Outcome, &f.LatencyMs, &f.FirstTokenMs, &f.CacheInputTokens, &f.CacheReadTokens, &f.InputTokens, &f.OutputTokens, &f.AttemptCount, &f.MissingUsageAttempts)
		return
	}, ids, from, to)
}

func (r *channelMonitorV3Repository) syncQuery(ctx context.Context) (coreclient.ExtMonitorSyncQuery, error) {
	q := coreclient.ExtMonitorSyncQuery{BucketLimit: 60, IncludeCache: true}
	err := r.db.QueryRow(ctx, `SELECT facts_watermark,facts_cursor,probe_after_id,group_after_id FROM ext_monitor_v3_sync_state WHERE id=1`).Scan(&q.Watermark, &q.FactsCursor, &q.ProbeAfterID, &q.GroupAfterID)
	return q, err
}
func (r *channelMonitorV3Repository) v3Active(ctx context.Context) (bool, error) {
	var active bool
	err := r.db.QueryRow(ctx, `SELECT v3_active FROM ext_monitor_v3_sync_state WHERE id=1`).Scan(&active)
	return active, err
}

func checkPage(q coreclient.ExtMonitorSyncQuery, p coreclient.ExtMonitorSyncPage, groups bool) error {
	if p.ServerTime.IsZero() || p.Mode == "" || (p.HasMoreFacts && (p.NextWatermark == nil || (q.Watermark != nil && p.NextWatermark.Equal(*q.Watermark) && p.NextFactsCursor == q.FactsCursor))) || p.NextProbeID < q.ProbeAfterID || (p.HasMoreProbes && p.NextProbeID == q.ProbeAfterID) || (groups && p.HasMoreGroups && p.NextGroupID <= q.GroupAfterID) {
		return errors.New("invalid Core monitor page or nonadvancing cursor")
	}
	return nil
}
