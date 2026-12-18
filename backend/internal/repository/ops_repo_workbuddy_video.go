package repository

import (
	"context"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// The durable reservation, not requests or upstream traffic, owns this Ops
// incident. Reopen the same event if an accepted receipt later needs review.
func (r *opsRepository) SyncWorkBuddyVideoAlerts(ctx context.Context, rule *service.OpsAlertRule, groupID *int64) ([]*service.OpsAlertEvent, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, `
INSERT INTO ops_alert_events (rule_id,severity,status,title,description,metric_value,threshold_value,
    dimensions,fired_at,workbuddy_video_job_id)
SELECT $1,$2,'firing',$3,
    concat(CASE incident.reason
        WHEN 'receipt_missing' THEN '提交回执缺失，不要重发。'
        WHEN 'receipt_expired' THEN '回执窗口已结束，不能据此解冻。'
        WHEN 'completed_usage_unverified' THEN '上游已完成，计费秒数无法核实。'
        ELSE '任务需要对账复核。' END,
        ' 分组 #',job.group_id,'，任务 ',ref.task_id,'。'),
    1,0,jsonb_build_object('platform','openai','group_id',job.group_id,'task_id',ref.task_id,
        'reservation_id',job.id,'review_reason',incident.reason),NOW(),job.id
FROM workbuddy_video_jobs job
CROSS JOIN LATERAL (SELECT CASE WHEN job.public_id ~ '^vjob_[a-f0-9]{32}$' THEN job.public_id ELSE job.id::text END AS task_id) ref
CROSS JOIN LATERAL (SELECT CASE
    WHEN job.native_id IS NULL THEN 'receipt_missing'
    WHEN job.created_at<=NOW()-INTERVAL '12 hours' THEN 'receipt_expired'
    WHEN job.review_reason='completed_usage_unverified' THEN 'completed_usage_unverified'
    ELSE 'review' END AS reason) incident
LEFT JOIN ops_alert_events e ON e.rule_id=$1 AND e.workbuddy_video_job_id=job.id
WHERE job.state='review' AND ($4::bigint IS NULL OR job.group_id=$4)
    AND (e.id IS NULL OR e.status<>'firing' OR e.dimensions->>'review_reason' IS DISTINCT FROM incident.reason)
ORDER BY job.created_at,job.id LIMIT 32
ON CONFLICT (rule_id,workbuddy_video_job_id) WHERE workbuddy_video_job_id IS NOT NULL DO UPDATE
SET status='firing',description=EXCLUDED.description,dimensions=EXCLUDED.dimensions,resolved_at=NULL,
    fired_at=CASE WHEN ops_alert_events.status='firing' THEN ops_alert_events.fired_at ELSE NOW() END,
    email_sent=(ops_alert_events.status='firing' AND ops_alert_events.email_sent)`,
		rule.ID, rule.Severity, service.OpsAlertSafeNotificationText(rule.Name, 100), opsNullInt64(groupID))
	if err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE ops_alert_events e SET status='resolved',resolved_at=NOW()
FROM workbuddy_video_jobs job
WHERE e.rule_id=$1 AND e.status='firing' AND e.workbuddy_video_job_id=job.id AND job.state<>'review'`, rule.ID)
	if err != nil {
		return nil, err
	}
	return pendingVideoIncidentNotifications(ctx, tx, rule.ID, "workbuddy_video_job_id")
}
