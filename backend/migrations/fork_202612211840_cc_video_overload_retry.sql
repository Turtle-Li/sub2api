-- Only a confirmed rejection can authorize another POST on the same hold.
-- Existing tasks have no retry input and cannot be resubmitted.
ALTER TABLE cc_video_jobs
    ADD COLUMN IF NOT EXISTS overload_retry_count INTEGER NOT NULL DEFAULT 0
        CHECK (overload_retry_count BETWEEN 0 AND 2),
    ADD COLUMN IF NOT EXISTS retry_payload BYTEA;

CREATE INDEX IF NOT EXISTS cc_video_overload_retry_due_idx
    ON cc_video_jobs (next_poll_at, id)
    WHERE state = 'submitting' AND review_reason = 'overload_retry' AND native_id IS NULL;

CREATE INDEX IF NOT EXISTS cc_video_retry_expiry_idx
    ON cc_video_jobs (created_at, id) WHERE retry_payload IS NOT NULL;
