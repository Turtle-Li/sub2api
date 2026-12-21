-- The original column CHECK still rejects 4k even after widening the model CHECK.
ALTER TABLE cc_video_jobs
    DROP CONSTRAINT IF EXISTS cc_video_jobs_resolution_check,
    DROP CONSTRAINT IF EXISTS cc_video_jobs_resolution_model_check,
    ADD CONSTRAINT cc_video_jobs_resolution_model_check
        CHECK (currency = 'CNY' AND resolution IN ('480p', '720p', '1080p', '4k'));
