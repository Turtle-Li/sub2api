-- Separate receipts: older binaries must never claim or poll WorkBuddy tasks.
CREATE TABLE workbuddy_video_jobs (LIKE hiapi_video_jobs INCLUDING ALL);
ALTER TABLE workbuddy_video_jobs
    ADD COLUMN studio_request_id UUID,
    ADD COLUMN relay_origin TEXT NOT NULL,
    ADD COLUMN billed_seconds INTEGER,
    ADD COLUMN review_reason TEXT NOT NULL DEFAULT '',
    ADD CONSTRAINT workbuddy_video_model CHECK (model IN ('minimax/h3','kling-video-v3')),
    ADD CONSTRAINT workbuddy_video_billed CHECK (billed_seconds IS NULL OR billed_seconds BETWEEN 4 AND seconds);
CREATE UNIQUE INDEX workbuddy_video_studio_request_idx ON workbuddy_video_jobs(user_id,studio_request_id) WHERE studio_request_id IS NOT NULL;
CREATE INDEX workbuddy_video_studio_pending_idx ON workbuddy_video_jobs(user_id,group_id) WHERE api_key_id=0 AND state IN ('submitting','pending','review');
CREATE INDEX workbuddy_video_review_due_idx ON workbuddy_video_jobs(next_poll_at) WHERE state='review' AND review_reason='completed_usage_unverified';
