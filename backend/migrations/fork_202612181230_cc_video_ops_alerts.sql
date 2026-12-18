-- CC delivery incidents are per task, not per request or per polling worker.
ALTER TABLE ops_alert_events
    ADD COLUMN IF NOT EXISTS cc_video_job_id UUID,
    ADD COLUMN IF NOT EXISTS cc_video_incident TEXT;
CREATE UNIQUE INDEX IF NOT EXISTS ops_alert_events_cc_video_job_idx
    ON ops_alert_events (rule_id, cc_video_job_id, cc_video_incident)
    WHERE cc_video_job_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS cc_video_cold_archive_due_idx ON cc_video_jobs (archive_next_attempt_at, id)
    WHERE state='review' AND review_reason='archive_stalled' AND delivery_phase='delivery_failed';
INSERT INTO ops_alert_rules (name, description, enabled, metric_type, operator, threshold,
    window_minutes, sustained_minutes, severity, notify_email, notify_feishu, cooldown_minutes)
VALUES ('CC 视频交付异常', '逐任务监测归档延迟、冻结挂起及源片过期风险。',
    true, 'cc_video_incident', '>', 0, 15, 1, 'P0', true, true, 0)
ON CONFLICT (name) DO NOTHING;
