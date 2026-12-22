//go:build integration

package repository

import (
	"encoding/json"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestCCVideoHealthAvailabilityRetired(t *testing.T) {
	ctx := t.Context()
	tx, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	rule := &service.OpsAlertRule{MetricType: service.OpsAlertMetricCCVideoHealth, Severity: "P0", Name: "CC 视频渠道健康"}
	require.NoError(t, tx.QueryRow(`SELECT id FROM ops_alert_rules WHERE metric_type=$1`, rule.MetricType).Scan(&rule.ID))
	dim := uuid.NewString() + ":720p"
	for _, kind := range []string{"tier_unavailable", "model_delisted", "model_cooldown", "margin_floor_blocked", "fallback_low_margin", "price_anomaly", "shanghai_host_not_allowed", "catalog_sync_failed"} {
		_, err = tx.Exec(`INSERT INTO cc_video_health_signals(kind,dimension) VALUES($1,$2)`, kind, dim)
		require.NoError(t, err)
	}
	_, err = tx.Exec(`INSERT INTO ops_alert_events(rule_id,severity,status,title,description,metric_value,threshold_value,dimensions,fired_at,cc_video_health_key)
 SELECT $1,'P0','firing','old','old',1,0,'{}',NOW(),kind||':'||dimension FROM cc_video_health_signals WHERE dimension=$2 AND kind IN ('tier_unavailable','model_delisted','model_cooldown')`, rule.ID, dim)
	require.NoError(t, err)
	for range 2 {
		require.NoError(t, syncCCHealth(ctx, tx, rule))
		rows, err := tx.Query(`SELECT s.kind,e.status,e.resolved_at IS NOT NULL FROM cc_video_health_signals s JOIN ops_alert_events e ON e.cc_video_health_key=s.kind||':'||s.dimension WHERE e.rule_id=$1 AND s.dimension=$2`, rule.ID, dim)
		require.NoError(t, err)
		var resolved, firing []string
		for rows.Next() {
			var kind, status string
			var closed bool
			require.NoError(t, rows.Scan(&kind, &status, &closed))
			require.Equal(t, status == "resolved", closed)
			if closed {
				resolved = append(resolved, kind)
			} else {
				require.Equal(t, "firing", status)
				firing = append(firing, kind)
			}
		}
		require.NoError(t, rows.Err())
		require.ElementsMatch(t, []string{"tier_unavailable", "model_delisted", "model_cooldown"}, resolved)
		require.ElementsMatch(t, []string{"margin_floor_blocked", "fallback_low_margin", "price_anomaly", "shanghai_host_not_allowed", "catalog_sync_failed"}, firing)
	}
}

func TestCCVideoMarginHealthRollup(t *testing.T) {
	ctx := t.Context()
	ops := &opsRepository{db: integrationDB}
	ledger := videoJobLedger{&usageBillingRepository{db: integrationDB}, ccVideoTable}
	rule := &service.OpsAlertRule{MetricType: service.OpsAlertMetricCCVideoHealth, Severity: "P0", Name: "CC 视频渠道健康"}
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT id FROM ops_alert_rules WHERE enabled AND notify_feishu AND metric_type=$1`, rule.MetricType).Scan(&rule.ID))
	for _, kind := range []string{"margin_floor_blocked", "fallback_low_margin"} {
		t.Run(kind, func(t *testing.T) {
			dimension := "seedance-2.5/720p/cc-sd2.5-t-720"
			key := kind + ":" + dimension
			t.Cleanup(func() {
				_, _ = integrationDB.Exec(`DELETE FROM cc_video_health_signals WHERE kind=$1 AND dimension=$2`, kind, dimension)
				_, _ = integrationDB.Exec(`DELETE FROM ops_alert_events WHERE rule_id=$1 AND cc_video_health_key=$2`, rule.ID, key)
			})
			exec := func(q string, args ...any) {
				t.Helper()
				_, err := integrationDB.ExecContext(ctx, q, args...)
				require.NoError(t, err)
			}
			scan := func() []*service.OpsAlertEvent {
				t.Helper()
				events, err := ops.SyncAdditionalVideoAlerts(ctx, rule, nil)
				require.NoError(t, err)
				return events
			}
			queue := func(event *service.OpsAlertEvent) {
				t.Helper()
				event.DeliveryPlan = []service.OpsAlertDeliveryTarget{{Channel: service.OpsAlertDeliveryFeishu, Target: service.OpsAlertFeishuTarget}}
				require.NoError(t, ops.QueueCCVideoAlert(ctx, event))
				require.NoError(t, ops.QueueCCVideoAlert(ctx, event))
				var deliveries int
				require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM ops_alert_deliveries WHERE event_id=$1 AND channel='feishu'`, event.ID).Scan(&deliveries))
				require.Equal(t, 1, deliveries)
			}
			hit := service.CCHealthSignal{Kind: kind, Dimension: dimension, HitCount: 1, Detail: "样本 12s，markup 14.29%"}
			require.NoError(t, ledger.RecordCCHealthHit(ctx, hit))
			require.NoError(t, ledger.SaveCCHealth(ctx, "catalog", nil))
			events := scan()
			require.Len(t, events, 1)
			first := events[0]
			require.Contains(t, first.Description, hit.Detail)
			queue(first)
			hit.HitCount = 7
			hit.Detail = "样本 13s，markup 23.81%，gross_margin 19.23%"
			require.NoError(t, ledger.RecordCCHealthHit(ctx, hit))
			require.Empty(t, scan())
			exec(`UPDATE ops_alert_events SET fired_at=NOW()-INTERVAL '31 minutes' WHERE id=$1`, first.ID)
			exec(`UPDATE cc_video_health_signals SET updated_at=NOW()-INTERVAL '32 minutes' WHERE kind=$1 AND dimension=$2`, kind, dimension)
			require.Empty(t, scan(), "elapsed time alone is not a new hit")
			hit.HitCount = 1
			require.NoError(t, ledger.RecordCCHealthHit(ctx, hit))
			events = scan()
			require.Len(t, events, 1)
			next := events[0]
			require.NotEqual(t, first.ID, next.ID)
			require.Contains(t, next.Description, "累计命中 9 次")
			require.Contains(t, next.Description, hit.Detail)
			require.Equal(t, kind, next.Dimensions["incident"])
			require.Equal(t, dimension, next.Dimensions["dimension"])
			require.Equal(t, json.Number("9"), next.Dimensions["hit_count"])
			old, err := ops.GetAlertEventByID(ctx, first.ID)
			require.NoError(t, err)
			require.Equal(t, "resolved", old.Status)
			queue(next)
			require.Empty(t, scan())
			exec(`UPDATE cc_video_health_signals SET expires_at=NOW()-INTERVAL '1 second' WHERE kind=$1 AND dimension=$2`, kind, dimension)
			require.Empty(t, scan())
			old, err = ops.GetAlertEventByID(ctx, next.ID)
			require.NoError(t, err)
			require.Equal(t, "resolved", old.Status)
			var n int
			require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM cc_video_health_signals WHERE kind=$1 AND dimension=$2`, kind, dimension).Scan(&n))
			require.Zero(t, n)
		})
	}
}

func TestVideoIncidentHealthTransitions(t *testing.T) {
	ctx := t.Context()
	ops := &opsRepository{db: integrationDB}
	ledger := videoJobLedger{&usageBillingRepository{db: integrationDB}, ccVideoTable}
	for _, metric := range []string{service.OpsAlertMetricHiAPIVideoIncident, service.OpsAlertMetricMuseVideoIncident, service.OpsAlertMetricCCVideoHealth} {
		r := &service.OpsAlertRule{MetricType: metric, WindowMinutes: 30, Severity: "P0", Name: "test-video"}
		require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT id FROM ops_alert_rules WHERE enabled AND NOT notify_email AND notify_feishu AND metric_type=$1`, metric).Scan(&r.ID))
		scan := func() []*service.OpsAlertEvent {
			t.Helper()
			events, err := ops.SyncAdditionalVideoAlerts(ctx, r, nil)
			require.NoError(t, err)
			return events
		}
		if metric != service.OpsAlertMetricCCVideoHealth {
			table, state := "hiapi_video_jobs", "pending"
			if metric == service.OpsAlertMetricMuseVideoIncident {
				table, state = "muse_studio_video_jobs", "review"
			}
			id := uuid.NewString()
			t.Cleanup(func() {
				_, _ = integrationDB.Exec(`DELETE FROM ops_alert_events WHERE rule_id=$1 AND dimensions->>'task_id'=$2`, r.ID, id)
				_, _ = integrationDB.Exec(`DELETE FROM `+table+` WHERE id=$1`, id)
			})
			_, err := integrationDB.ExecContext(ctx, `INSERT INTO `+table+`(id,public_id,native_id,user_id,api_key_id,group_id,account_id,model,seconds,hold_amount,reference_amount,rate_multiplier,currency,account_rate,account_quota_cost,account_quota_daily,account_quota_weekly,account_request_count,state,created_at)
 VALUES ($1,$2,'https://invalid.test/?signature=secret',1,0,987654,1,'muse-video',5,1,1,1,'USD',1,0,false,false,0,$3,NOW()-interval '31 minutes')`, id, "private_"+id, state)
			require.NoError(t, err)
			events := scan()
			require.Len(t, events, 1)
			e := events[0]
			require.Equal(t, id, e.Dimensions["task_id"])
			require.NotContains(t, e.Description, "secret")
			require.NotContains(t, e.Description, "private_")
			require.Equal(t, e.ID, scan()[0].ID)
			e.DeliveryPlan = []service.OpsAlertDeliveryTarget{{Channel: service.OpsAlertDeliveryFeishu, Target: service.OpsAlertFeishuTarget}}
			require.NoError(t, ops.QueueCCVideoAlert(ctx, e))
			require.Empty(t, scan())
			_, err = integrationDB.ExecContext(ctx, `UPDATE `+table+` SET state='failed' WHERE id=$1`, id)
			require.NoError(t, err)
			require.Empty(t, scan())
			resolved, err := ops.GetAlertEventByID(ctx, e.ID)
			require.NoError(t, err)
			require.Equal(t, service.OpsAlertStatusResolved, resolved.Status)
			continue
		}
		t.Cleanup(func() {
			_, _ = integrationDB.Exec(`DELETE FROM cc_video_health_signals WHERE dimension='example.test'`)
			_, _ = integrationDB.Exec(`DELETE FROM ops_alert_events WHERE rule_id=$1 AND cc_video_health_key='shanghai_host_not_allowed:example.test'`, r.ID)
		})
		signal := service.CCHealthSignal{Kind: "shanghai_host_not_allowed", Dimension: "example.test"}
		scope := signal.Kind + ":" + signal.Dimension
		var prev int64
		for range 2 {
			require.NoError(t, ledger.SaveCCHealth(ctx, scope, []service.CCHealthSignal{signal}))
			events := scan()
			require.Len(t, events, 1)
			e := events[0]
			require.NotEqual(t, prev, e.ID)
			prev = e.ID
			require.Contains(t, e.Description, "example.test")
			require.Equal(t, e.ID, scan()[0].ID)
			e.DeliveryPlan = []service.OpsAlertDeliveryTarget{{Channel: service.OpsAlertDeliveryEmail, Target: "ops@example.invalid"}, {Channel: service.OpsAlertDeliveryFeishu, Target: service.OpsAlertFeishuTarget}}
			require.NoError(t, ops.QueueCCVideoAlert(ctx, e))
			require.NoError(t, ops.QueueCCVideoAlert(ctx, e))
			require.Empty(t, scan())
			var n int
			require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM ops_alert_deliveries WHERE event_id=$1`, e.ID).Scan(&n))
			require.Equal(t, 2, n)
			require.NoError(t, ledger.SaveCCHealth(ctx, scope, nil))
			require.Empty(t, scan())
			event, err := ops.GetAlertEventByID(ctx, e.ID)
			require.NoError(t, err)
			require.Equal(t, "resolved", event.Status)
		}
	}
}
