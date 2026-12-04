package repository

import (
	"context"
	"database/sql"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// Select an explicit safe projection. The singleton prober finishes each claim
// before starting the next; an abandoned unfinished claim never gains a result.
func (r *channelMonitorV3Repository) ExtMonitorProbesAfter(ctx context.Context, after int64, limit int) ([]service.ExtMonitorDesensitizedProbe, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id,group_id,model,slot_start,finished_at,outcome,latency_ms,first_token_ms,
 cache_input_tokens,cache_read_tokens,input_tokens,output_tokens,attempt_count,missing_usage_attempts
 FROM channel_monitor_v3_group_probes WHERE id > $1 AND NOT status_hidden AND finished_at IS NOT NULL
 AND outcome IN ('success','failure','cancelled') ORDER BY id LIMIT $2`, after, limit)
	if err != nil {
		return nil, err
	}
	out := make([]service.ExtMonitorDesensitizedProbe, 0, limit)
	err = scanChannelMonitorV3Rows(rows, func(rows *sql.Rows) error {
		p := service.ExtMonitorDesensitizedProbe{ProbeMetricsVersion: 1}
		if err := rows.Scan(&p.ID, &p.GroupID, &p.Model, &p.Slot, &p.FinishedAt, &p.Outcome, &p.LatencyMs,
			&p.TTFTMs, &p.CacheInputTokens, &p.CacheReadTokens, &p.InputTokens, &p.OutputTokens, &p.AttemptCount, &p.MissingUsageAttempts); err != nil {
			return err
		}
		out = append(out, p)
		return nil
	})
	return out, err
}
