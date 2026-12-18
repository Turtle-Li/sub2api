package repository

import (
	"context"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// A generated job keeps its incident identity across hot and cold retries.
// Count actual failures, not a live second attempt. Never copy raw provider data.
func (r *opsRepository) SyncCCVideoAlerts(ctx context.Context, rule *service.OpsAlertRule, groupID *int64) ([]*service.OpsAlertEvent, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, `
 INSERT INTO ops_alert_events(rule_id,severity,status,title,description,metric_value,threshold_value,
 dimensions,fired_at,cc_video_job_id,cc_video_incident)
 SELECT $1,$2,'firing',concat($3::text,' · ',i.kind),
 concat(i.kind,'：任务 ',left(COALESCE(NULLIF(j.public_id,''),j.id::text),12),'…，模型 ',j.model,'，冻结 ',j.hold_amount,' ',j.currency,
 '，归档尝试 ',j.archive_attempts,'，阶段 ',COALESCE(NULLIF(j.delivery_phase,''),j.state),'，诊断 ',
 CASE WHEN j.failure_code ~ '^[a-z0-9_]{1,48}$' THEN j.failure_code ELSE 'unknown' END,
 CASE WHEN j.upstream_succeeded_at IS NOT NULL THEN '。上游成本已发生，切勿重发或未经核实退款。' ELSE '。提交或生成待核实，切勿重发。' END),1,0,
 jsonb_build_object('platform','openai','group_id',j.group_id,'task_id',left(COALESCE(NULLIF(j.public_id,''),j.id::text),12)||'…','incident',i.kind),NOW(),j.id,i.kind
 FROM cc_video_jobs j CROSS JOIN LATERAL (
 SELECT 'archive_slow' AS kind WHERE j.upstream_succeeded_at IS NOT NULL AND j.archived_at IS NULL AND (j.archive_attempts - CASE WHEN j.archive_lease_token<>'' THEN 1 ELSE 0 END>=2
 OR j.upstream_succeeded_at<=NOW()-INTERVAL '3 minutes')
 UNION ALL SELECT 'archive_stalled' WHERE j.state='review' AND j.review_reason='archive_stalled'
 UNION ALL SELECT 'source_expiring' WHERE j.state='review' AND j.review_reason='archive_stalled' AND j.created_at<=NOW()-INTERVAL '20 hours'
 UNION ALL SELECT 'submit_review' WHERE j.state='review' AND j.upstream_succeeded_at IS NULL
 UNION ALL SELECT 'generation_stalled' WHERE j.state IN ('submitting','pending') AND j.upstream_succeeded_at IS NULL AND j.created_at<=NOW()-INTERVAL '30 minutes'
 UNION ALL SELECT 'settle_stalled' WHERE j.delivery_phase='archived' AND j.archived_at<=NOW()-INTERVAL '3 minutes'
 ) i WHERE j.state NOT IN ('completed','failed')
 AND ($4::bigint IS NULL OR j.group_id=$4) AND NOT EXISTS(SELECT 1 FROM ops_alert_events e WHERE e.rule_id=$1 AND e.cc_video_job_id=j.id AND e.cc_video_incident=i.kind)
 ORDER BY j.created_at,j.id LIMIT 96
 ON CONFLICT (rule_id,cc_video_job_id,cc_video_incident) WHERE cc_video_job_id IS NOT NULL DO NOTHING`, rule.ID, rule.Severity, service.OpsAlertSafeNotificationText(rule.Name, 100), opsNullInt64(groupID))
	if err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE ops_alert_events e SET status='resolved',resolved_at=NOW() FROM cc_video_jobs j
 WHERE e.rule_id=$1 AND e.status='firing' AND e.cc_video_job_id=j.id AND (j.state IN ('completed','failed')
 OR (e.cc_video_incident='submit_review' AND (j.state<>'review' OR j.upstream_succeeded_at IS NOT NULL))
 OR (e.cc_video_incident='generation_stalled' AND (j.state NOT IN ('submitting','pending') OR j.upstream_succeeded_at IS NOT NULL)))`, rule.ID)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, opsAlertEventRead+` WHERE rule_id=$1 AND cc_video_job_id IS NOT NULL AND status='firing'
 AND NOT (dimensions ? '`+opsAlertDeliveryPlanKey+`') ORDER BY fired_at,id LIMIT 96`, rule.ID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var events []*service.OpsAlertEvent
	for rows.Next() {
		event, err := scanOpsAlertEvent(rows)
		if err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return events, nil
}

// The marker and outbox are committed together. If the evaluator stops between
// scanning and planning, the next scan returns the same unplanned event.
func (r *opsRepository) QueueCCVideoAlert(ctx context.Context, event *service.OpsAlertEvent) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `UPDATE ops_alert_events SET dimensions=dimensions || '{"`+opsAlertDeliveryPlanKey+`":true}'::jsonb
 WHERE id=$1 AND ((status='firing' AND (cc_video_job_id IS NOT NULL OR hiapi_video_job_id IS NOT NULL OR muse_video_job_id IS NOT NULL OR cc_video_health_key IS NOT NULL))
 OR ((goodput_video_job_id IS NOT NULL OR workbuddy_video_job_id IS NOT NULL) AND (status='firing' OR (status='resolved' AND fired_at>NOW()-INTERVAL '30 minutes'))))
 AND NOT (dimensions ? '`+opsAlertDeliveryPlanKey+`')`, event.ID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	if err := insertOpsAlertDeliveries(ctx, tx, event.ID, event.DeliveryPlan); err != nil {
		return err
	}
	return tx.Commit()
}
