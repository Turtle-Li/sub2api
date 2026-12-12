-- Only inline inputs use temporary storage: two frames plus 30 images, 10 voices and 10 videos.
ALTER TABLE cc_video_jobs
    DROP CONSTRAINT cc_video_jobs_input_count_check,
    ADD CONSTRAINT cc_video_jobs_input_count_check CHECK (input_count BETWEEN 0 AND 52);
