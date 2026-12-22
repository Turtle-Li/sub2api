package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r videoJobLedger) RecordCCHealthHit(ctx context.Context, signal service.CCHealthSignal) error {
	if (signal.Kind != "margin_floor_blocked" && signal.Kind != "fallback_low_margin") || signal.HitCount <= 0 {
		return errors.New("invalid CC margin signal")
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO cc_video_health_signals(kind,dimension,detail,hit_count,expires_at,updated_at)
 VALUES($1,$2,$3,$4,NOW()+INTERVAL '15 minutes',NOW())
 ON CONFLICT(kind,dimension) DO UPDATE SET hit_count=cc_video_health_signals.hit_count+EXCLUDED.hit_count,
 detail=EXCLUDED.detail,expires_at=EXCLUDED.expires_at,updated_at=EXCLUDED.updated_at`, signal.Kind, signal.Dimension, signal.Detail, signal.HitCount)
	return err
}

// Every replacement covers exactly one domain (catalog, sync, a host or a
// cooling SKU). Silence and notification policies stay with the Ops evaluator.
func (r videoJobLedger) SaveCCHealth(ctx context.Context, scope string, signals []service.CCHealthSignal) error {
	payload, err := json.Marshal(signals)
	if err != nil {
		return err
	}
	if signals == nil {
		payload = []byte("[]")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `DELETE FROM cc_video_health_signals s WHERE
 (CASE WHEN kind IN ('tier_unavailable','model_delisted','price_anomaly') THEN 'catalog' ELSE kind||':'||dimension END)=$1
 AND NOT EXISTS(SELECT 1 FROM jsonb_to_recordset($2::jsonb) AS a(kind text,dimension text) WHERE a.kind=s.kind AND a.dimension=s.dimension)`, scope, payload); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO cc_video_health_signals(kind,dimension,expires_at)
 SELECT DISTINCT kind,dimension,expires_at FROM jsonb_to_recordset($1::jsonb) AS a(kind text,dimension text,expires_at timestamptz)
 ON CONFLICT(kind,dimension) DO UPDATE SET expires_at=EXCLUDED.expires_at
 WHERE cc_video_health_signals.expires_at IS DISTINCT FROM EXCLUDED.expires_at`, payload); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *opsRepository) SyncAdditionalVideoAlerts(ctx context.Context, rule *service.OpsAlertRule, groupID *int64) ([]*service.OpsAlertEvent, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var column, table string
	switch rule.MetricType {
	case service.OpsAlertMetricCCVideoHealth:
		if groupID != nil {
			return nil, nil
		}
		column = "cc_video_health_key"
		err = syncCCHealth(ctx, tx, rule)
	case service.OpsAlertMetricHiAPIVideoIncident:
		column, table = "hiapi_video_job_id", "hiapi_video_jobs"
	case service.OpsAlertMetricMuseVideoIncident:
		column, table = "muse_video_job_id", "muse_studio_video_jobs"
	default:
		return nil, errors.New("unknown video incident rule")
	}
	if table != "" {
		// Both identifiers are selected exclusively from the constant pairs above.
		_, err = tx.ExecContext(ctx, `INSERT INTO ops_alert_events(rule_id,severity,status,title,description,metric_value,threshold_value,dimensions,fired_at,`+column+`)
 SELECT $1,$2,'firing',$3,concat('任务 ',j.id,'，',CASE WHEN j.state='review' THEN '提交结果待复核' ELSE '生成超时' END,'，请核实原任务，切勿重发。'),1,0,
 jsonb_build_object('platform','openai','group_id',j.group_id,'task_id',j.id),NOW(),j.id FROM `+table+` j
 WHERE (j.state='review' OR (j.state IN ('submitting','pending') AND j.created_at<=NOW()-make_interval(mins=>$5)))
 AND ($4::bigint IS NULL OR j.group_id=$4) AND NOT EXISTS(SELECT 1 FROM ops_alert_events e WHERE e.rule_id=$1 AND e.`+column+`=j.id)
 ORDER BY j.created_at,j.id LIMIT 96 ON CONFLICT DO NOTHING`, rule.ID, rule.Severity, service.OpsAlertSafeNotificationText(rule.Name, 100), opsNullInt64(groupID), max(rule.WindowMinutes, 1))
		if err == nil {
			_, err = tx.ExecContext(ctx, `UPDATE ops_alert_events e SET status='resolved',resolved_at=NOW() FROM `+table+` j WHERE e.rule_id=$1 AND e.`+column+`=j.id AND e.status='firing' AND j.state IN ('completed','failed')`, rule.ID)
		}
	}
	if err != nil {
		return nil, err
	}
	return pendingVideoIncidentNotifications(ctx, tx, rule.ID, column)
}

func syncCCHealth(ctx context.Context, tx *sql.Tx, rule *service.OpsAlertRule) error {
	// Keep availability signals for routing/admin diagnostics, not notifications.
	const quietKinds = `('tier_unavailable','model_delisted','model_cooldown')`
	if _, err := tx.ExecContext(ctx, `DELETE FROM cc_video_health_signals WHERE expires_at<=NOW()`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE ops_alert_events e SET status='resolved',resolved_at=NOW() WHERE e.rule_id=$1 AND e.cc_video_health_key IS NOT NULL AND status='firing'
 AND (split_part(e.cc_video_health_key,':',1) IN `+quietKinds+`
 OR NOT EXISTS(SELECT 1 FROM cc_video_health_signals s WHERE s.kind||':'||s.dimension=e.cc_video_health_key)
 OR (e.fired_at<=NOW()-INTERVAL '30 minutes' AND EXISTS(SELECT 1 FROM cc_video_health_signals s
 WHERE s.kind IN ('margin_floor_blocked','fallback_low_margin') AND s.kind||':'||s.dimension=e.cc_video_health_key
 AND s.updated_at>e.fired_at AND s.expires_at>NOW())))`, rule.ID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO ops_alert_events(rule_id,severity,status,title,description,metric_value,threshold_value,dimensions,fired_at,cc_video_health_key)
 SELECT $1,CASE WHEN kind='fallback_low_margin' THEN 'P1' ELSE $2 END,'firing',concat($3::text,' · ',CASE kind WHEN 'margin_floor_blocked' THEN '毛利地板拦单'
 WHEN 'fallback_low_margin' THEN '兜底或低毛利成交' ELSE kind END),concat(CASE kind
 WHEN 'margin_floor_blocked' THEN '毛利地板拦单，未扣费：' WHEN 'fallback_low_margin' THEN '兜底或低毛利路由：'
 WHEN 'shanghai_host_not_allowed' THEN '上海拉片域名不在白名单，请核实来源：'
 WHEN 'price_anomaly' THEN '采购价格异常：'
 ELSE '目录连续同步失败：' END,dimension,CASE WHEN kind IN ('margin_floor_blocked','fallback_low_margin')
 THEN concat('，累计命中 ',hit_count,' 次。',detail) END),1,0,jsonb_build_object('platform','openai','incident',kind,'dimension',dimension,'hit_count',hit_count),NOW(),kind||':'||dimension
 FROM cc_video_health_signals WHERE kind NOT IN `+quietKinds+`
 AND NOT EXISTS(SELECT 1 FROM ops_alert_events e WHERE e.rule_id=$1 AND e.status='firing' AND e.cc_video_health_key=kind||':'||dimension)
 ON CONFLICT DO NOTHING`, rule.ID, rule.Severity, service.OpsAlertSafeNotificationText(rule.Name, 100))
	return err
}
