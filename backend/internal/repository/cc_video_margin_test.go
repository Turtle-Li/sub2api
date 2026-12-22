//go:build unit

package repository

import (
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestCCVideoMarginHealthSQL(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	ledger := videoJobLedger{&usageBillingRepository{db: db}, ccVideoTable}
	ctx := t.Context()
	hit := service.CCHealthSignal{Kind: "margin_floor_blocked", Dimension: "seedance-2.5/720p/cc-sd2.5-t-720", Detail: "样本 12s", HitCount: 8}
	mock.ExpectExec(`INSERT INTO cc_video_health_signals.*INTERVAL '15 minutes'.*ON CONFLICT\(kind,dimension\) DO UPDATE SET hit_count=cc_video_health_signals.hit_count\+EXCLUDED.hit_count, detail=EXCLUDED.detail,expires_at=EXCLUDED.expires_at,updated_at=EXCLUDED.updated_at`).
		WithArgs(hit.Kind, hit.Dimension, hit.Detail, hit.HitCount).WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, ledger.RecordCCHealthHit(ctx, hit))
	hit.Kind = "catalog"
	require.Error(t, ledger.RecordCCHealthHit(ctx, hit))
	mock.ExpectBegin()
	mock.ExpectExec(`DELETE FROM cc_video_health_signals s WHERE \(CASE WHEN kind IN \('tier_unavailable','model_delisted','price_anomaly'\) THEN 'catalog' ELSE kind\|\|':'\|\|dimension END\)=\$1`).WithArgs("catalog", []byte("[]")).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(`INSERT INTO cc_video_health_signals\(kind,dimension,expires_at\)`).WithArgs([]byte("[]")).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectCommit()
	require.NoError(t, ledger.SaveCCHealth(ctx, "catalog", nil))
	mock.ExpectBegin()
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	mock.ExpectExec(`DELETE FROM cc_video_health_signals WHERE expires_at<=NOW\(\)`).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(`UPDATE ops_alert_events.*status='firing'.*fired_at<=NOW\(\)-INTERVAL '30 minutes'.*kind IN \('margin_floor_blocked','fallback_low_margin'\).*s.updated_at>e.fired_at AND s.expires_at>NOW\(\)`).WithArgs(4).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`INSERT INTO ops_alert_events.*CASE WHEN kind='fallback_low_margin' THEN 'P1' ELSE \$2 END.*毛利地板拦单.*兜底或低毛利.*累计命中 ',hit_count,' 次。',detail.*'incident',kind,'dimension',dimension,'hit_count',hit_count.*WHERE kind NOT IN \('tier_unavailable','model_delisted','model_cooldown'\) AND NOT EXISTS.*status='firing'.*ON CONFLICT DO NOTHING`).WithArgs(4, "warning", "视频").WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, syncCCHealth(ctx, tx, &service.OpsAlertRule{ID: 4, Severity: "warning", Name: "视频"}))
	mock.ExpectCommit()
	require.NoError(t, tx.Commit())
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestVideoStudioReservationSQLRequiresTargetNotClosedList(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	ctx := t.Context()
	store := &apiKeyRepository{sql: db}
	mock.ExpectQuery(`FROM groups g JOIN users.*'muse-video','muse-image','muse-spark'.*lower\(btrim\(m.val\)\) NOT IN \(SELECT unnest\(ARRAY\[.*video_model_registry_models.*\) AND lower\(btrim\(m.val\)\) ~ \$2 AND lower\(btrim\(m.val\)\) !~ \$3.*\?\| ARRAY.*video_model_registry_models`).WithArgs(7, service.VideoStudioUnknownVideoPattern, service.VideoStudioNonVideoMarkerPattern).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(9))
	ids, err := store.VideoStudioGroupIDs(ctx, 7)
	require.NoError(t, err)
	require.Equal(t, []int64{9}, ids)
	mock.ExpectBegin()
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	for _, tc := range []struct {
		table videoJobTable
		model string
	}{
		{ccVideoTable, service.CCVideoModel}, {ccVideoTable, "kling-4.5"}, {goodPutVideoTable, service.GoodPutWanVideoModel}, {goodPutVideoTable, service.GoodPutH3Model}, {workBuddyVideoTable, service.KlingVideoModel}, {museStudioVideoTable, service.MuseVideoModel},
	} {
		ledger := videoJobLedger{&usageBillingRepository{db: db}, tc.table}
		job := service.DurableVideoJob{UserID: 7, GroupID: 9, Model: tc.model}
		mock.ExpectQuery(`FROM groups g JOIN users.*'models'\) \? \$3.*'muse-video','muse-image','muse-spark'.*lower\(btrim\(m.val\)\) NOT IN \(SELECT unnest\(ARRAY\[.*video_model_registry_models.*\) AND lower\(btrim\(m.val\)\) ~ \$5 AND lower\(btrim\(m.val\)\) !~ \$6.*user_allowed_groups`).WithArgs(7, 9, tc.model, false, service.VideoStudioUnknownVideoPattern, service.VideoStudioNonVideoMarkerPattern).WillReturnRows(sqlmock.NewRows([]string{"ok"}).AddRow(true))
		if tc.table == ccVideoTable {
			job.Lane = service.VideoLaneCC
			mock.ExpectExec(`SELECT pg_advisory_xact_lock`).WithArgs("cc-video:7:9").WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectQuery(`SELECT COUNT\(\*\) FROM cc_video_jobs`).WithArgs(7, 9).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
		} else {
			mock.ExpectQuery(`SELECT EXISTS\(SELECT 1 FROM `+string(tc.table)).WithArgs(7, 9).WillReturnRows(sqlmock.NewRows([]string{"pending"}).AddRow(false))
		}
		require.NoError(t, ledger.checkStudioReservation(ctx, tx, job), tc.model)
	}
	mock.ExpectRollback()
	require.NoError(t, tx.Rollback())
	require.NoError(t, mock.ExpectationsWereMet())
}
