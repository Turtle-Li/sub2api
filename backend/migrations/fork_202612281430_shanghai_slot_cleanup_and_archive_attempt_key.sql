-- The cleanup intent must outlive deletion of the originating batch.
CREATE TABLE IF NOT EXISTS shanghai_slot_cleanup_tasks (
    slot_id VARCHAR(64) PRIMARY KEY,
    batch_id VARCHAR(128) NOT NULL,
    custom_id VARCHAR(128) NOT NULL DEFAULT '',
    object_key TEXT NOT NULL,
    state VARCHAR(24) NOT NULL DEFAULT 'staged'
        CHECK (state IN ('staged', 'cancel_pending', 'ack_pending')),
    expected_sha256 VARCHAR(64) NOT NULL DEFAULT '',
    expected_bytes BIGINT NOT NULL DEFAULT 0,
    reason VARCHAR(32) NOT NULL DEFAULT 'direct_batch_aborted',
    attempts INT NOT NULL DEFAULT 0,
    next_retry_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    lease_until TIMESTAMPTZ NULL,
    last_error TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_shanghai_slot_cleanup_due ON shanghai_slot_cleanup_tasks (next_retry_at, slot_id);
CREATE INDEX IF NOT EXISTS idx_shanghai_slot_cleanup_batch ON shanghai_slot_cleanup_tasks (batch_id);

ALTER TABLE cc_video_jobs ADD COLUMN IF NOT EXISTS archive_attempt_key TEXT;
ALTER TABLE digital_human_video_jobs ADD COLUMN IF NOT EXISTS archive_attempt_key TEXT;
