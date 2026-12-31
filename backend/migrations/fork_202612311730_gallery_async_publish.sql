-- Async gallery publish queue state (retries, multi-instance lease lock, failed terminal state)
-- and private video prompt summary for gallery publishing & auto-tagging.
ALTER TABLE gallery_items DROP CONSTRAINT IF EXISTS gallery_items_status_check;
ALTER TABLE gallery_items
    ADD CONSTRAINT gallery_items_status_check
    CHECK (status IN ('processing','published','failed','hidden_reported','withdrawn','removed'));

ALTER TABLE gallery_items
    ADD COLUMN IF NOT EXISTS publish_attempts INT NOT NULL DEFAULT 0 CHECK (publish_attempts >= 0),
    ADD COLUMN IF NOT EXISTS publish_max_attempts INT NOT NULL DEFAULT 5 CHECK (publish_max_attempts >= 1),
    ADD COLUMN IF NOT EXISTS publish_next_attempt_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS publish_lease_until TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS publish_last_error TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS publish_completed_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS gallery_items_processing_due_idx
    ON gallery_items(publish_next_attempt_at, id)
    WHERE status = 'processing';

ALTER TABLE video_studio_jobs
    ADD COLUMN IF NOT EXISTS prompt_summary TEXT NOT NULL DEFAULT '';
