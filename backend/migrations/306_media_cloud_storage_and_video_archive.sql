-- Per-tier personal media cloud storage quota and retention policy,
-- plus COS persistence metadata for Video Studio outputs and posters.

ALTER TABLE membership_tiers
    ADD COLUMN IF NOT EXISTS media_storage_quota_mb INTEGER CHECK (media_storage_quota_mb IS NULL OR media_storage_quota_mb BETWEEN 50 AND 1048576),
    ADD COLUMN IF NOT EXISTS media_retention_days INTEGER CHECK (media_retention_days IS NULL OR media_retention_days BETWEEN 1 AND 3650);

-- Seed sensible progressive defaults only where columns are still NULL,
-- never overwriting administrator-published values.
UPDATE membership_tiers
SET media_storage_quota_mb = COALESCE(media_storage_quota_mb, CASE level
        WHEN 0 THEN 512
        WHEN 1 THEN 1024
        WHEN 2 THEN 2048
        WHEN 3 THEN 5120
        WHEN 4 THEN 10240
        WHEN 5 THEN 20480
        WHEN 6 THEN 51200
    END),
    media_retention_days = COALESCE(media_retention_days, CASE level
        WHEN 0 THEN 7
        WHEN 1 THEN 15
        WHEN 2 THEN 30
        WHEN 3 THEN 60
        WHEN 4 THEN 90
        WHEN 5 THEN 180
        WHEN 6 THEN 365
    END);

ALTER TABLE video_studio_jobs
    ADD COLUMN IF NOT EXISTS media_object_key TEXT,
    ADD COLUMN IF NOT EXISTS media_content_type TEXT,
    ADD COLUMN IF NOT EXISTS media_size_bytes BIGINT NOT NULL DEFAULT 0 CHECK (media_size_bytes >= 0),
    ADD COLUMN IF NOT EXISTS poster_object_key TEXT,
    ADD COLUMN IF NOT EXISTS media_archived_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS media_expires_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS media_deleted_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS media_delete_reason TEXT;

CREATE INDEX IF NOT EXISTS video_studio_jobs_media_cleanup_idx
    ON video_studio_jobs (media_expires_at)
    WHERE media_object_key IS NOT NULL AND media_deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS video_studio_jobs_user_cloud_idx
    ON video_studio_jobs (user_id, created_at ASC, id ASC)
    WHERE media_object_key IS NOT NULL AND media_deleted_at IS NULL AND media_size_bytes > 0;

CREATE INDEX IF NOT EXISTS batch_image_jobs_user_cloud_idx
    ON batch_image_jobs (user_id, created_at ASC, id ASC)
    WHERE output_deleted_at IS NULL AND status = 'completed';
