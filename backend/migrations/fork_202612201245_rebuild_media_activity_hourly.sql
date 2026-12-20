-- Rebuild media_activity_hourly buckets keyed by media_activity_logs.created_at (UTC hour)
-- so terminal transitions and stale reconciliations never shift historical rows into newer
-- hourly rollup buckets. Pure observability cache rebuild (not a billing ledger).

DO $$
BEGIN
    IF to_regclass('public.media_activity_logs') IS NOT NULL
       AND to_regclass('public.media_activity_hourly') IS NOT NULL THEN
        DELETE FROM media_activity_hourly;

        INSERT INTO media_activity_hourly (
            bucket_hour,
            source,
            operation,
            status,
            error_code,
            request_count,
            repeat_sum,
            charged_sum,
            duration_ms_sum,
            updated_at
        )
        SELECT
            date_trunc('hour', created_at AT TIME ZONE 'UTC') AT TIME ZONE 'UTC' AS bucket_hour,
            source,
            operation,
            status,
            error_code,
            COUNT(*)::BIGINT AS request_count,
            COALESCE(SUM(repeat_count), 0)::BIGINT AS repeat_sum,
            COALESCE(SUM(COALESCE(charged_amount, 0)), 0) AS charged_sum,
            COALESCE(SUM(GREATEST(duration_ms, 0)), 0)::BIGINT AS duration_ms_sum,
            NOW()
        FROM media_activity_logs
        WHERE status NOT IN (1, 4)
        GROUP BY 1, 2, 3, 4, 5
        ON CONFLICT (bucket_hour, source, operation, status, error_code) DO UPDATE SET
            request_count   = EXCLUDED.request_count,
            repeat_sum      = EXCLUDED.repeat_sum,
            charged_sum     = EXCLUDED.charged_sum,
            duration_ms_sum = EXCLUDED.duration_ms_sum,
            updated_at      = NOW();
    END IF;
END $$;
