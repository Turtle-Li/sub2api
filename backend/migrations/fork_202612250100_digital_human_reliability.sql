-- Forward only. Old binaries may continue writing rows without a heartbeat.
ALTER TABLE digital_human_video_jobs
 ADD COLUMN IF NOT EXISTS owner_instance TEXT NOT NULL DEFAULT '',
 ADD COLUMN IF NOT EXISTS heartbeat_at TIMESTAMPTZ,
 ADD COLUMN IF NOT EXISTS failure_category TEXT NOT NULL DEFAULT '',
 ADD COLUMN IF NOT EXISTS failure_stage TEXT NOT NULL DEFAULT '',
 ADD COLUMN IF NOT EXISTS upstream_error_code TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS digital_human_heartbeat_idx ON digital_human_video_jobs(heartbeat_at)
 WHERE state IN ('pending','submitting');

-- Shared by both blue/green instances; never store the bearer ticket or URL.
CREATE TABLE IF NOT EXISTS digital_human_upload_receipts (
 jti UUID PRIMARY KEY,
 job_id UUID NOT NULL REFERENCES digital_human_video_jobs(id) ON DELETE CASCADE,
 stage_key TEXT NOT NULL UNIQUE,
 lease_until TIMESTAMPTZ NOT NULL,
 bytes BIGINT NOT NULL DEFAULT 0,
 content_type TEXT NOT NULL DEFAULT '',
 sha256 TEXT NOT NULL DEFAULT ''
);
