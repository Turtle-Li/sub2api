-- Align cc_video_jobs bearer uniqueness with the 5-minute review replay guard,
-- index review rows eligible for 24h background reconciliation, and add lease +
-- per-user active uniqueness guards to canvas_export_jobs to eliminate TOCTOU
-- concurrency races and post-restart zombie export lockouts.

DROP INDEX IF EXISTS cc_video_key_pending_idx;
CREATE UNIQUE INDEX cc_video_key_pending_idx
    ON cc_video_jobs (api_key_id)
    WHERE api_key_id > 0 AND state IN ('submitting', 'pending');

CREATE INDEX IF NOT EXISTS cc_video_review_reconcile_idx
    ON cc_video_jobs (next_poll_at, id)
    WHERE state = 'review' AND native_id IS NOT NULL;

ALTER TABLE canvas_export_jobs
    ADD COLUMN IF NOT EXISTS worker_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS lease_expires_at TIMESTAMPTZ NULL;

-- Fail any orphaned active rows older than 15 minutes before creating the
-- partial unique index so production rollout is always idempotent.
UPDATE canvas_export_jobs
SET status = 'failed',
    error_message = CASE WHEN error_message = '' THEN '渲染任务已超时中断，请重新提交' ELSE error_message END,
    lease_expires_at = NULL,
    updated_at = NOW()
WHERE status IN ('queued', 'running')
  AND updated_at < NOW() - INTERVAL '15 minutes';

-- If historical TOCTOU races left more than one active row for the same user,
-- keep only the newest active row and fail older duplicates.
WITH ranked AS (
    SELECT id,
           ROW_NUMBER() OVER (PARTITION BY user_id ORDER BY created_at DESC, id DESC) AS rn
    FROM canvas_export_jobs
    WHERE status IN ('queued', 'running')
)
UPDATE canvas_export_jobs AS j
SET status = 'failed',
    error_message = CASE WHEN j.error_message = '' THEN '存在并发导出冲突，已自动终止旧任务' ELSE j.error_message END,
    lease_expires_at = NULL,
    updated_at = NOW()
FROM ranked
WHERE j.id = ranked.id AND ranked.rn > 1;

CREATE UNIQUE INDEX IF NOT EXISTS idx_canvas_export_jobs_user_active_uniq
    ON canvas_export_jobs (user_id)
    WHERE status IN ('queued', 'running');
