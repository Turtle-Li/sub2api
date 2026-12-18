-- Expand Muse Video 2 duration check constraints from 4-15s to 4-30s across both
-- video_studio_jobs and muse_studio_video_jobs (which inherited the legacy 4-15s
-- seconds check from goodput_video_jobs via hiapi_video_jobs).

DO $$
DECLARE
    con_name TEXT;
BEGIN
    FOR con_name IN
        SELECT c.conname
        FROM pg_constraint c
        WHERE c.conrelid = 'muse_studio_video_jobs'::regclass
          AND c.contype = 'c'
          AND (
              c.conname IN (
                  'muse_studio_video_jobs_seconds_check',
                  'hiapi_video_jobs_seconds_check',
                  'goodput_video_jobs_seconds_check'
              )
              OR (
                  pg_get_constraintdef(c.oid) LIKE '%seconds%'
                  AND pg_get_constraintdef(c.oid) NOT LIKE '%hold_amount%'
                  AND pg_get_constraintdef(c.oid) NOT LIKE '%api_key_id%'
              )
          )
    LOOP
        EXECUTE format('ALTER TABLE muse_studio_video_jobs DROP CONSTRAINT %I', con_name);
    END LOOP;
END $$;

ALTER TABLE muse_studio_video_jobs
    ADD CONSTRAINT muse_studio_video_jobs_seconds_check CHECK (seconds BETWEEN 4 AND 30);

ALTER TABLE video_studio_jobs
    DROP CONSTRAINT IF EXISTS video_studio_jobs_seconds_check,
    ADD CONSTRAINT video_studio_jobs_seconds_check CHECK (
        (model IN ('wan/wan3.0-video', 'wan/wan3.0-video-prime') AND seconds BETWEEN 2 AND 30) OR
        (model IN ('wan/wan2.7-t2v', 'wan/wan2.7-i2v', 'wan/wan2.7-r2v') AND seconds BETWEEN 2 AND 15) OR
        (model IN ('seedance-2.5', 'seedance-2.5-portrait', 'seedance-2.5-flash') AND seconds BETWEEN 5 AND 30) OR
        (model IN ('seedance-2.0', 'seedance-2.0-fast', 'seedance-2.0-mini') AND seconds BETWEEN 4 AND 15) OR
        (model IN ('kling-4.5', 'kling-4.5-ref') AND seconds BETWEEN 4 AND 45) OR
        (model = 'muse-video' AND seconds BETWEEN 4 AND 30) OR
        (model NOT IN (
            'seedance-2.5', 'seedance-2.5-portrait', 'seedance-2.5-flash',
            'seedance-2.0', 'seedance-2.0-fast', 'seedance-2.0-mini',
            'kling-4.5', 'kling-4.5-ref',
            'muse-video',
            'wan/wan3.0-video', 'wan/wan3.0-video-prime',
            'wan/wan2.7-t2v', 'wan/wan2.7-i2v', 'wan/wan2.7-r2v'
        ) AND seconds BETWEEN 4 AND 15)
    );
