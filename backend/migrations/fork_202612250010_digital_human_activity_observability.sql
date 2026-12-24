-- Telemetry only. provider/native_id remain the authoritative receipt/ledger.
ALTER TABLE digital_human_video_jobs
    ADD COLUMN IF NOT EXISTS active_provider TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS dispatch_stage TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS provider_started_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS gpu_name TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS worker_name TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS cold_start BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS fallback_trace JSONB NOT NULL DEFAULT '[]'::jsonb;

ALTER TABLE digital_human_video_segments
    ADD COLUMN IF NOT EXISTS active_provider TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS gpu_name TEXT NOT NULL DEFAULT '';

-- Support the three-way lookup alongside the existing unique public_id index.
CREATE INDEX IF NOT EXISTS idx_dh_activity_studio ON digital_human_video_jobs ((studio_request_id::text));
CREATE INDEX IF NOT EXISTS idx_dh_activity_job ON digital_human_video_jobs ((id::text));

-- The only historical scan finds misclassified rows. Each subsequent query
-- has a bounded partition/time range. On replay the worklist is empty.
DO $$
DECLARE
    affected RECORD;
BEGIN
    IF to_regclass('public.media_activity_logs') IS NOT NULL THEN
        FOR affected IN
            SELECT DISTINCT date_trunc('hour', created_at AT TIME ZONE 'UTC') AT TIME ZONE 'UTC' AS bucket_hour, source
            FROM media_activity_logs WHERE operation = 2 AND lower(model) LIKE 'dh-%'
        LOOP
            UPDATE media_activity_logs SET operation = 7
            WHERE operation = 2 AND lower(model) LIKE 'dh-%' AND source = affected.source
              AND created_at >= affected.bucket_hour AND created_at < affected.bucket_hour + INTERVAL '1 hour';

            IF to_regclass('public.media_activity_hourly') IS NOT NULL THEN
                DELETE FROM media_activity_hourly
                WHERE bucket_hour = affected.bucket_hour AND source = affected.source AND operation IN (2, 7);

                INSERT INTO media_activity_hourly (bucket_hour, source, operation, status, error_code,
                    request_count, repeat_sum, charged_sum, duration_ms_sum, updated_at)
                SELECT affected.bucket_hour, source, operation, status, error_code, COUNT(*),
                    SUM(repeat_count), COALESCE(SUM(charged_amount), 0), SUM(GREATEST(duration_ms, 0)), NOW()
                FROM media_activity_logs
                WHERE created_at >= affected.bucket_hour AND created_at < affected.bucket_hour + INTERVAL '1 hour'
                  AND source = affected.source AND operation IN (2, 7) AND status NOT IN (1, 4)
                GROUP BY source, operation, status, error_code;
            END IF;
        END LOOP;
    END IF;
END $$;
