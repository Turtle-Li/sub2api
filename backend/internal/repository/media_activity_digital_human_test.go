package repository

import (
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestDigitalHumanTelemetryOnlyWritesObservationColumns(t *testing.T) {
	db, m, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	l := digitalHumanVideoLedger{&usageBillingRepository{db: db}}
	m.ExpectExec(`UPDATE digital_human_video_jobs SET active_provider=$2,
 dispatch_stage=CASE WHEN state IN ('completed','review','failed') THEN state ELSE $3 END,
 provider_started_at=$4,gpu_name=$5,worker_name=$6,cold_start=$7,fallback_trace=$8::jsonb WHERE id=$1`).
		WithArgs("job", "modal", "dispatching", nil, "NVIDIA L4", "", false, "[]").WillReturnResult(sqlmock.NewResult(0, 1))
	m.ExpectExec(`UPDATE digital_human_video_segments SET active_provider=$3,gpu_name=$4 WHERE parent_job_id=$1 AND seg_index=$2`).WithArgs("job", 0, "modal", "NVIDIA L4").WillReturnResult(sqlmock.NewResult(0, 1))
	a := service.MediaActivityDigitalHumanAttempt{Provider: "modal", GPUName: "NVIDIA L4"}
	require.NoError(t, l.UpdateDigitalHumanDispatchTrace(t.Context(), "job", 0, service.DigitalHumanDispatchPatch{Stage: "dispatching", Current: a, Segment: a}))
	require.NoError(t, m.ExpectationsWereMet())
}

func TestDigitalHumanActivityHydration(t *testing.T) {
	db, m, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	now := time.Now().UTC()
	uid := int64(8)
	r := &mediaActivityRepository{db: db}
	for _, admin := range []bool{false, true} {
		m.ExpectBegin()
		m.ExpectExec("SET LOCAL").WillReturnResult(sqlmock.NewResult(0, 0))
		m.ExpectQuery("FROM media_activity_logs WHERE created_at").WillReturnRows(sqlmock.NewRows(strings.Fields("id created updated finished user team source operation grant opid rid model status http code detail hold charged currency refund duration repeat meta")).AddRow(1, now, now, nil, uid, nil, 1, 2, "", "", "dhv_test", "dh-infinitetalk-fast", 1, 200, "", "", nil, nil, "CNY", 0, 0, 1, `{}`))
		if admin {
			m.ExpectQuery("FROM users").WillReturnRows(sqlmock.NewRows([]string{"id", "email", "username"}))
			m.ExpectQuery(`FROM digital_human_video_jobs WHERE studio_request_id::text = ANY\(\$1\) OR public_id = ANY\(\$1\) OR id::text = ANY\(\$1\)`).WillReturnRows(sqlmock.NewRows(strings.Fields("id public studio user tier model seconds res size kind segmented state stage active provider native reason code gpu worker cold start created updated trace")).AddRow("job", "dhv_test", "studio", uid, "b1_infinitetalk_fast", "dh-infinitetalk-fast", 80, "480p", "480x480", "portrait_image", true, "pending", "running", "modal", "segmented", "", "", "", "", "", false, now, now, now, `[{"provider":"colab_big","status":"skipped"}]`))
			m.ExpectQuery("FROM digital_human_video_segments WHERE parent_job_id").WithArgs("job").WillReturnRows(sqlmock.NewRows(strings.Fields("index state provider gpu start end")).AddRow(0, "submitted", "modal", "H100", 0, 40000))
		}
		m.ExpectRollback()
		e, err := r.GetDetail(t.Context(), now, 1, nil, admin)
		require.NoError(t, err)
		require.Equal(t, "digital_human", e.OpLabel)
		require.Equal(t, "pulse", e.Model)
		if admin {
			require.NotNil(t, e.DigitalHumanDispatch)
			require.Equal(t, "NVIDIA H100 80GB", e.DigitalHumanDispatch.GPUName)
			require.Len(t, e.DigitalHumanDispatch.Segments, 1)
			require.Len(t, e.DigitalHumanDispatch.FallbackTrace, 1)
		} else {
			require.Nil(t, e.DigitalHumanDispatch)
		}
		require.NoError(t, m.ExpectationsWereMet())
	}
}

func TestDigitalHumanActivityAliasesHaveIndependentDispatch(t *testing.T) {
	db, m, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	m.ExpectBegin()
	tx, err := db.Begin()
	require.NoError(t, err)
	now := time.Now().UTC()
	m.ExpectQuery("FROM digital_human_video_jobs").WillReturnRows(sqlmock.NewRows(strings.Fields("id public studio user tier model seconds res size kind segmented state stage active provider native reason code gpu worker cold start created updated trace")).
		AddRow("job", "dhv_test", "studio", 8, "a1_latentsync", "dh-latentsync-lite", 9, "480p", "480x480", "video", false, "pending", "running", "colab_l4", "", "", "", "", "", "", false, now, now, now, `[{"provider":"colab_l4","status":"start"}]`))
	m.ExpectRollback()
	items := []service.MediaActivityEntry{
		{UserID: 8, Operation: service.MediaActivityOpDigitalHuman, ResourceID: "studio"},
		{UserID: 8, Operation: service.MediaActivityOpDigitalHuman, ResourceID: "dhv_test"},
	}
	hydrateDigitalHumanActivity(t.Context(), tx, items, false)
	require.NoError(t, tx.Rollback())
	require.NoError(t, m.ExpectationsWereMet())
	a, b := items[0].DigitalHumanDispatch, items[1].DigitalHumanDispatch
	require.NotNil(t, a)
	require.Equal(t, a, b)
	a.ApplyLiveStatus(&service.DigitalHumanColabLiveStatus{GPUName: "NVIDIA L4"}, now)
	require.Empty(t, b.GPUName)
	require.Len(t, b.FallbackTrace, 1)
	require.Empty(t, b.FallbackTrace[0].GPUName)
}

func TestDigitalHumanActivityTerminalAndReconcile(t *testing.T) {
	db, m, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	r := &mediaActivityRepository{db: db}
	now := time.Now().UTC().Add(-time.Hour)
	uid := int64(8)
	cols := strings.Fields("source op status code charged duration created old_status old_code old_charge old_duration repeat_count old_operation")
	m.ExpectQuery(`WITH prior AS .*operation AS old_operation.*resource_id=\$10.*operation IN \(7, 2\).*FOR UPDATE.*UPDATE media_activity_logs SET status=\$1, operation=\$11,`).
		WillReturnRows(sqlmock.NewRows(cols).AddRow(1, 7, 2, "", 3, 100, now, 1, "", 0, 0, 1, 2))
	delta, err := r.UpdateTerminalBatch(t.Context(), []service.MediaActivityTerminalUpdate{{UserID: uid, Operation: 7, ResourceID: "dhv_test", Status: 2}})
	require.NoError(t, err)
	require.Len(t, delta, 1)
	require.Equal(t, int16(7), delta[0].Operation)

	// A legacy review belongs to the old video bucket, even when the same
	// statement upgrades its terminal row to digital human.
	m.ExpectQuery(`WITH prior AS .*operation_id=\$10.*\$13::smallint<>7 OR operation IN \(7, 2\).*status=5 AND \$1::smallint IN \(2,3\).*FOR UPDATE.*operation=CASE WHEN \$13::smallint=7 THEN 7 ELSE operation END`).
		WithArgs(3, 0, "FAILED", "", nil, "", 0, sqlmock.AnyArg(), 0, "op-dh", sqlmock.AnyArg(), uid, 7).
		WillReturnRows(sqlmock.NewRows(cols).AddRow(1, 7, 3, "FAILED", 0, 200, now, 5, "BILLING_REVIEW", 3, 100, 1, 2))
	delta, err = r.UpdateTerminalBatch(t.Context(), []service.MediaActivityTerminalUpdate{{UserID: uid, Operation: 7, OperationID: "op-dh", Status: 3, ErrorCode: "FAILED"}})
	require.NoError(t, err)
	require.Len(t, delta, 2)
	require.Equal(t, service.MediaActivityHourlyDelta{BucketHour: now.Truncate(time.Hour), Source: 1, Operation: 2, Status: 5, ErrorCode: "BILLING_REVIEW", RequestCount: -1, RepeatSum: -1, ChargedSum: -3, DurationMsSum: -100}, delta[0])
	require.Equal(t, service.MediaActivityHourlyDelta{BucketHour: now.Truncate(time.Hour), Source: 1, Operation: 7, Status: 3, ErrorCode: "FAILED", RequestCount: 1, RepeatSum: 1, DurationMsSum: 200}, delta[1])

	m.ExpectQuery(`operation IN \(1, 2, 4, 7\)`).WillReturnRows(sqlmock.NewRows(strings.Fields("id created uid source op rid")).AddRow(1, now, uid, 1, 7, "dhv_test"))
	m.ExpectQuery("FROM video_studio_jobs").WithArgs(uid, "dhv_test").WillReturnError(sql.ErrNoRows)
	m.ExpectQuery(`FROM digital_human_video_jobs WHERE user_id=\$1 AND \(studio_request_id::text=\$2 OR public_id=\$2 OR id::text=\$2\)`).WithArgs(uid, "dhv_test").WillReturnRows(sqlmock.NewRows(strings.Fields("state review hold currency")).AddRow("completed", false, 3.5, "CNY"))
	m.ExpectExec(`UPDATE media_activity_logs SET status=\$1, operation=\$10`).WithArgs(2, "", "", 3.5, "CNY", 0, sqlmock.AnyArg(), now, 1, 7).WillReturnResult(sqlmock.NewResult(0, 1))
	m.ExpectExec("INSERT INTO media_activity_hourly").WithArgs(now.Truncate(time.Hour), 1, 7, 2, "", 1, 1, 3.5, sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(0, 1))
	m.ExpectQuery(`SELECT h\.hold_ref`).WillReturnRows(sqlmock.NewRows([]string{"hold_ref"}))
	m.ExpectQuery(`SELECT v\.id, v\.public_id`).WillReturnRows(sqlmock.NewRows([]string{"id"}))
	m.ExpectQuery(reviewScanPattern).WillReturnRows(reviewRows())
	n, err := r.ReconcileOpenBatch(t.Context(), time.Minute, 10)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.NoError(t, m.ExpectationsWereMet())
}
