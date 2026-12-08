CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_usage_logs_entry_group_created
    ON usage_logs (entry_group_id, created_at DESC) WHERE entry_group_id IS NOT NULL;
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_goodput_video_jobs_entry_key
    ON goodput_video_jobs (user_id, api_key_id, entry_group_id) WHERE entry_group_id IS NOT NULL;
