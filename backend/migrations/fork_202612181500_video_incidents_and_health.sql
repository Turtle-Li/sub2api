-- Additive only: no changes to video jobs, holds, or existing delivery receipts.
ALTER TABLE ops_alert_events
    ADD COLUMN IF NOT EXISTS hiapi_video_job_id UUID,
    ADD COLUMN IF NOT EXISTS muse_video_job_id UUID,
    ADD COLUMN IF NOT EXISTS cc_video_health_key TEXT;
CREATE UNIQUE INDEX IF NOT EXISTS ops_alert_hiapi_video_job_idx ON ops_alert_events(rule_id,hiapi_video_job_id) WHERE hiapi_video_job_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS ops_alert_muse_video_job_idx ON ops_alert_events(rule_id,muse_video_job_id) WHERE muse_video_job_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS ops_alert_cc_health_open_idx ON ops_alert_events(rule_id,cc_video_health_key)
    WHERE cc_video_health_key IS NOT NULL AND status='firing';

-- Only bounded, validated dimensions, never raw provider diagnostics or URLs.
CREATE TABLE IF NOT EXISTS cc_video_health_signals (
    kind TEXT NOT NULL,
    dimension TEXT NOT NULL,
    expires_at TIMESTAMPTZ,
    PRIMARY KEY(kind,dimension)
);
INSERT INTO ops_alert_rules (name,description,enabled,metric_type,operator,threshold,
    window_minutes,sustained_minutes,severity,notify_email,notify_feishu,cooldown_minutes)
VALUES ('HiAPI 视频任务异常','提交待复核或长时间未完成。',true,'hiapi_video_incident','>',0,30,1,'P0',true,true,0),
       ('Muse 视频任务异常','提交待复核或长时间未完成。',true,'muse_video_incident','>',0,30,1,'P0',true,true,0),
       ('CC 视频渠道健康','目录、价格、冷却与上海拉片白名单异常。',true,'cc_video_health','>',0,1,1,'P0',true,true,0)
ON CONFLICT (name) DO NOTHING;
UPDATE ops_alert_rules SET notify_feishu=true WHERE metric_type IN ('goodput_video_incident','workbuddy_video_incident') AND enabled AND notify_email;
