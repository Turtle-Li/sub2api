-- Disable administrator alert and quota reminder emails; keep video ops alerts Feishu-only.
UPDATE ops_alert_rules
SET notify_email = false
WHERE notify_email IS DISTINCT FROM false;

UPDATE ops_alert_rules
SET notify_feishu = true
WHERE metric_type IN (
    'cc_video_incident',
    'cc_video_health',
    'hiapi_video_incident',
    'muse_video_incident',
    'goodput_video_incident',
    'workbuddy_video_incident'
) AND notify_feishu IS DISTINCT FROM true;

UPDATE settings
SET value = jsonb_set(value::jsonb, '{alert,enabled}', 'false'::jsonb, true)::text,
    updated_at = NOW()
WHERE key = 'ops_email_notification_config'
  AND value LIKE '{%}';

UPDATE settings
SET value = 'false',
    updated_at = NOW()
WHERE key = 'account_quota_notify_enabled'
  AND value IS DISTINCT FROM 'false';
