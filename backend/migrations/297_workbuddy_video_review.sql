-- A native receipt can fund and deliver at most one local job at its original relay.
CREATE UNIQUE INDEX workbuddy_video_jobs_relay_receipt_idx
    ON workbuddy_video_jobs(relay_origin, native_id) WHERE native_id IS NOT NULL;
CREATE INDEX workbuddy_video_jobs_review_queue_idx
    ON workbuddy_video_jobs(created_at, id) WHERE state = 'review';

ALTER TABLE ops_alert_events ADD COLUMN workbuddy_video_job_id UUID;
CREATE UNIQUE INDEX ops_alert_events_workbuddy_job_idx
    ON ops_alert_events(rule_id, workbuddy_video_job_id) WHERE workbuddy_video_job_id IS NOT NULL;

INSERT INTO ops_alert_rules (name, description, enabled, metric_type, operator, threshold,
    window_minutes, sustained_minutes, severity, notify_email, cooldown_minutes)
VALUES ('WorkBuddy 视频生成或结算异常', '逐任务告警：回执丢失、计费秒数无法核实，或回执窗口已结束。',
    true, 'workbuddy_video_incident', '>', 0, 1, 1, 'P1', true, 0)
ON CONFLICT (name) DO NOTHING;

CREATE TABLE workbuddy_video_review_actions (
    job_id UUID NOT NULL REFERENCES workbuddy_video_jobs(id),
    outcome TEXT NOT NULL CHECK (outcome IN ('accepted', 'completed', 'failed', 'not_dispatched')),
    admin_user_id BIGINT NOT NULL CHECK (admin_user_id > 0),
    evidence_ref TEXT NOT NULL,
    native_id TEXT NOT NULL,
    reported_seconds INT NOT NULL,
    rejection_code TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (job_id, outcome)
);
