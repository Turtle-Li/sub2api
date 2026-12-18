package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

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
	if _, err := tx.ExecContext(ctx, `DELETE FROM cc_video_health_signals WHERE expires_at<=NOW()`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE ops_alert_events e SET status='resolved',resolved_at=NOW() WHERE e.rule_id=$1 AND e.cc_video_health_key IS NOT NULL AND status='firing'
 AND NOT EXISTS(SELECT 1 FROM cc_video_health_signals s WHERE s.kind||':'||s.dimension=e.cc_video_health_key)`, rule.ID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO ops_alert_events(rule_id,severity,status,title,description,metric_value,threshold_value,dimensions,fired_at,cc_video_health_key)
 SELECT $1,$2,'firing',concat($3::text,' · ',kind),concat(CASE kind
 WHEN 'shanghai_host_not_allowed' THEN '上海拉片域名不在白名单，请核实来源：'
 WHEN 'model_cooldown' THEN '模型进入冷却：' WHEN 'tier_unavailable' THEN '分辨率档位不可用：'
 WHEN 'model_delisted' THEN '模型不可用：' WHEN 'price_anomaly' THEN '采购价格异常：'
 ELSE '目录连续同步失败：' END,dimension),1,0,jsonb_build_object('platform','openai','incident',kind,'dimension',dimension),NOW(),kind||':'||dimension
 FROM cc_video_health_signals WHERE NOT EXISTS(SELECT 1 FROM ops_alert_events e WHERE e.rule_id=$1 AND e.status='firing' AND e.cc_video_health_key=kind||':'||dimension)
 ON CONFLICT DO NOTHING`, rule.ID, rule.Severity, service.OpsAlertSafeNotificationText(rule.Name, 100))
	return err
}
