-- Allow bounded multi-concurrency for CC video (Seedance / Kling 4.5) and
-- enforce archive-before-settlement delivery gating with durable archive leases.

-- 1. Replace single-in-flight bearer unique index with non-unique active lookup
--    indexes so CC API keys and Studio wallets can run up to CCVideoUserMaxConcurrency
--    concurrent jobs while keeping per-job identity uniqueness intact.
DROP INDEX IF EXISTS cc_video_key_pending_idx;
CREATE INDEX IF NOT EXISTS cc_video_key_active_idx
    ON cc_video_jobs (api_key_id)
    WHERE api_key_id > 0 AND state IN ('submitting', 'pending', 'review');

CREATE INDEX IF NOT EXISTS cc_video_studio_active_idx
    ON cc_video_jobs (user_id, group_id)
    WHERE api_key_id = 0 AND state IN ('submitting', 'pending', 'review');

-- 2. Add pre-settlement delivery phase, archive lease fencing, and sanitized
--    failure diagnostics without changing the existing 5-state CHECK contract.
ALTER TABLE cc_video_jobs
    ADD COLUMN IF NOT EXISTS delivery_phase TEXT NOT NULL DEFAULT ''
        CHECK (delivery_phase IN ('', 'archiving', 'archived', 'delivery_failed')),
    ADD COLUMN IF NOT EXISTS upstream_succeeded_at TIMESTAMPTZ NULL,
    ADD COLUMN IF NOT EXISTS archive_deadline_at TIMESTAMPTZ NULL,
    ADD COLUMN IF NOT EXISTS archive_attempts INT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS archive_next_attempt_at TIMESTAMPTZ NULL,
    ADD COLUMN IF NOT EXISTS archive_lease_token TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS archive_lease_until TIMESTAMPTZ NULL,
    ADD COLUMN IF NOT EXISTS delivery_object_key TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS failure_code TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS failure_message TEXT NOT NULL DEFAULT '';

-- Backfill delivery_phase for already-archived historical completed rows so
-- subsequent queries see consistent metadata.
UPDATE cc_video_jobs
SET delivery_phase = 'archived'
WHERE state = 'completed'
  AND archived_at IS NOT NULL
  AND delivery_phase = '';

-- 3. Dedicated partial indexes for decoupled archive & settlement recovery pools.
CREATE INDEX IF NOT EXISTS cc_video_archive_due_idx
    ON cc_video_jobs (archive_next_attempt_at, id)
    WHERE state IN ('pending', 'review') AND delivery_phase = 'archiving';

CREATE INDEX IF NOT EXISTS cc_video_settle_due_idx
    ON cc_video_jobs (next_poll_at, id)
    WHERE state IN ('pending', 'review') AND delivery_phase = 'archived';
