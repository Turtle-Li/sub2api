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
 concat(i.kind,'：任务 ',left(j.public_id,12),'…，模型 ',j.model,'，冻结 ',j.hold_amount,' ',j.currency,
 '，归档尝试 ',j.archive_attempts,'，阶段 ',j.delivery_phase,'，诊断 ',
 CASE WHEN j.failure_code ~ '^[a-z_]{1,48}$' THEN j.failure_code ELSE 'unknown' END,' ',
 CASE WHEN j.failure_message ~ '^[a-zA-Z0-9 ,.-]{1,100}$' AND j.failure_message !~* '(token|bearer|secret|password|key|sk-|[a-z0-9]{24,})' THEN j.failure_message ELSE '' END,
 '。上游成本已发生，切勿重发或未经核实退款。'),1,0,
 jsonb_build_object('platform','openai','group_id',j.group_id,'task_id',left(j.public_id,12)||'…','incident',i.kind),NOW(),j.id,i.kind
 FROM cc_video_jobs j CROSS JOIN LATERAL (
 SELECT 'archive_slow' AS kind WHERE (j.archive_attempts - CASE WHEN j.archive_lease_token<>'' THEN 1 ELSE 0 END>=2
 OR j.upstream_succeeded_at<=NOW()-INTERVAL '3 minutes')
 UNION ALL SELECT 'archive_stalled' WHERE j.state='review' AND j.review_reason='archive_stalled'
 UNION ALL SELECT 'source_expiring' WHERE j.state='review' AND j.review_reason='archive_stalled' AND j.created_at<=NOW()-INTERVAL '20 hours'
 ) i WHERE j.upstream_succeeded_at IS NOT NULL AND j.state IN ('pending','review') AND j.archived_at IS NULL
 AND ($4::bigint IS NULL OR j.group_id=$4) AND NOT EXISTS(SELECT 1 FROM ops_alert_events e WHERE e.rule_id=$1 AND e.cc_video_job_id=j.id AND e.cc_video_incident=i.kind)
 ORDER BY j.created_at,j.id LIMIT 96
 ON CONFLICT (rule_id,cc_video_job_id,cc_video_incident) WHERE cc_video_job_id IS NOT NULL DO NOTHING`, rule.ID, rule.Severity, rule.Name, opsNullInt64(groupID))
	if err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE ops_alert_events e SET status='resolved',resolved_at=NOW() FROM cc_video_jobs j
 WHERE e.rule_id=$1 AND e.status='firing' AND e.cc_video_job_id=j.id AND (j.state IN ('completed','failed') OR j.delivery_phase='archived')`, rule.ID)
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
 WHERE id=$1 AND cc_video_job_id IS NOT NULL AND status='firing' AND NOT (dimensions ? '`+opsAlertDeliveryPlanKey+`')`, event.ID)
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
