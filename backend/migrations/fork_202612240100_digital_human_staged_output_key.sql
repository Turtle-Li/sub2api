-- Forward-only migration: persist the exact per-attempt private staging key
-- on single-segment digital human jobs alongside the upstream receipt so
-- Modal/PUT reconcilers verify ownership and archive directly from the recorded
-- key without parsing external URLs.
ALTER TABLE digital_human_video_jobs
    ADD COLUMN IF NOT EXISTS staged_output_key TEXT NOT NULL DEFAULT '';
