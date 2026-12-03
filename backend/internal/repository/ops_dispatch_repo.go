package repository

import (
	"context"
	"database/sql"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// GetBatchImageDispatchSummary aggregates live queue watermarks, provider stats,
// and sanitized recent failures from batch_image_jobs without altering schemas.
func (r *opsRepository) GetBatchImageDispatchSummary(ctx context.Context, since time.Time) (*service.OpsDispatchBatchImageSummary, error) {
	out := &service.OpsDispatchBatchImageSummary{
		Available:      false,
		Providers:      []service.OpsDispatchBatchProviderStat{},
		RecentFailures: []service.OpsDispatchBatchFailureItem{},
	}
	if r == nil || r.db == nil {
		return out, nil
	}

	// 1. Live active watermarks + in-range outcomes.
	const queueSQL = `
SELECT
  COUNT(*) FILTER (WHERE status IN ('created', 'uploading', 'submitted')) AS queued,
  COUNT(*) FILTER (WHERE status = 'running') AS running,
  COUNT(*) FILTER (WHERE status = 'indexing') AS indexing,
  COUNT(*) FILTER (WHERE status = 'settling') AS settling,
  COUNT(*) FILTER (WHERE created_at >= $1 AND status IN ('completed', 'output_deleted')) AS completed_in_range,
  COUNT(*) FILTER (WHERE created_at >= $1 AND status = 'failed') AS failed_in_range,
  COUNT(*) FILTER (WHERE created_at >= $1 AND status = 'cancelled') AS cancelled_in_range,
  COUNT(*) FILTER (WHERE hold_id IS NOT NULL AND settled_at IS NULL AND status IN ('completed', 'failed', 'cancelled')) AS unsettled_hold_count,
  COALESCE(SUM(success_count) FILTER (WHERE created_at >= $1), 0) AS items_succeeded_in_range,
  COALESCE(SUM(fail_count) FILTER (WHERE created_at >= $1), 0) AS items_failed_in_range
FROM batch_image_jobs`

	if err := r.db.QueryRowContext(ctx, queueSQL, since).Scan(
		&out.Queue.Queued,
		&out.Queue.Running,
		&out.Queue.Indexing,
		&out.Queue.Settling,
		&out.Queue.CompletedInRange,
		&out.Queue.FailedInRange,
		&out.Queue.CancelledInRange,
		&out.Queue.UnsettledHoldCount,
		&out.Queue.ItemsSucceededInRange,
		&out.Queue.ItemsFailedInRange,
	); err != nil {
		return nil, err
	}
	out.Available = true

	// 2. Per-provider aggregates within the selected time window.
	const providerSQL = `
SELECT
  provider,
  COUNT(*) AS jobs_total,
  COUNT(*) FILTER (WHERE status IN ('completed', 'output_deleted')) AS jobs_completed,
  COUNT(*) FILTER (WHERE status = 'failed') AS jobs_failed,
  COALESCE(SUM(success_count), 0) AS items_succeeded,
  COALESCE(SUM(fail_count), 0) AS items_failed,
  COALESCE(AVG(EXTRACT(EPOCH FROM (finished_at - created_at)) * 1000) FILTER (WHERE finished_at IS NOT NULL AND finished_at >= created_at), 0)::BIGINT AS avg_duration_ms,
  COALESCE(
    (SELECT j2.last_error_code
     FROM batch_image_jobs j2
     WHERE j2.provider = batch_image_jobs.provider
       AND j2.created_at >= $1
       AND j2.last_error_code IS NOT NULL
       AND j2.last_error_code <> ''
     GROUP BY j2.last_error_code
     ORDER BY COUNT(*) DESC, j2.last_error_code ASC
     LIMIT 1),
    ''
  ) AS top_error_code
FROM batch_image_jobs
WHERE created_at >= $1
GROUP BY provider
ORDER BY jobs_total DESC, provider ASC`

	rows, err := r.db.QueryContext(ctx, providerSQL, since)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var stat service.OpsDispatchBatchProviderStat
		if err := rows.Scan(
			&stat.Provider,
			&stat.JobsTotal,
			&stat.JobsCompleted,
			&stat.JobsFailed,
			&stat.ItemsSucceeded,
			&stat.ItemsFailed,
			&stat.AvgDurationMs,
			&stat.TopErrorCode,
		); err != nil {
			return nil, err
		}
		out.Providers = append(out.Providers, stat)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// 3. Recent sanitized failed/partial-failed jobs (no prompts, no URLs).
	const failSQL = `
SELECT
  batch_id,
  provider,
  model,
  image_size,
  status,
  item_count,
  success_count,
  fail_count,
  COALESCE(last_error_code, ''),
  updated_at
FROM batch_image_jobs
WHERE status = 'failed' OR fail_count > 0
ORDER BY updated_at DESC, id DESC
LIMIT 20`

	fRows, err := r.db.QueryContext(ctx, failSQL)
	if err != nil {
		return nil, err
	}
	defer func() { _ = fRows.Close() }()
	for fRows.Next() {
		var item service.OpsDispatchBatchFailureItem
		var imgSize sql.NullString
		if err := fRows.Scan(
			&item.BatchID,
			&item.Provider,
			&item.Model,
			&imgSize,
			&item.Status,
			&item.ItemCount,
			&item.SuccessCount,
			&item.FailCount,
			&item.ErrorCode,
			&item.UpdatedAt,
		); err != nil {
			return nil, err
		}
		if imgSize.Valid {
			item.ImageSize = imgSize.String
		}
		out.RecentFailures = append(out.RecentFailures, item)
	}
	if err := fRows.Err(); err != nil {
		return nil, err
	}

	return out, nil
}
