-- Wan uses longer clips than H3. Preserve the legacy bounds for all other rows.
-- Migration 280's unnamed check references both billed_seconds and seconds.
ALTER TABLE goodput_video_jobs
    DROP CONSTRAINT goodput_video_jobs_seconds_check,
    DROP CONSTRAINT goodput_video_jobs_check1,
    ADD CONSTRAINT goodput_video_jobs_seconds_check CHECK (
        (model = 'wan/wan3.0-video' AND seconds BETWEEN 2 AND 30) OR
        (model <> 'wan/wan3.0-video' AND seconds BETWEEN 4 AND 15)
    ),
    ADD CONSTRAINT goodput_video_jobs_billed_seconds_check CHECK (
        billed_seconds BETWEEN (CASE WHEN model = 'wan/wan3.0-video' THEN 2 ELSE 4 END) AND seconds
    );

ALTER TABLE video_studio_jobs
    DROP CONSTRAINT video_studio_jobs_seconds_check,
    ADD CONSTRAINT video_studio_jobs_seconds_check CHECK (
        (model = 'wan/wan3.0-video' AND seconds BETWEEN 2 AND 30) OR
        (model <> 'wan/wan3.0-video' AND seconds BETWEEN 4 AND 15)
    );
