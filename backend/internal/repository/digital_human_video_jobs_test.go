//go:build unit

package repository

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

func TestDigitalHumanMonthlyLedgerConditionalAggregates(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	ctx := t.Context()
	_, err = db.ExecContext(ctx, `CREATE TABLE digital_human_video_jobs (
		id INTEGER PRIMARY KEY, is_segmented BOOLEAN, provider TEXT, created_at TIMESTAMP,
		estimated_cost_usd REAL, state TEXT, tier TEXT);
		CREATE TABLE digital_human_video_segments(parent_job_id INTEGER,provider TEXT,estimated_cost_usd REAL,state TEXT)`)
	require.NoError(t, err)
	r := digitalHumanVideoLedger{&usageBillingRepository{db: db}}
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	read := func() service.DigitalHumanMonthlyLedgerSnapshot {
		snap, err := r.QueryDigitalHumanMonthlyLedger(ctx, "modal", start.In(time.FixedZone("west", -8*3600)))
		require.NoError(t, err)
		return snap
	}
	require.Zero(t, read())
	_, err = db.ExecContext(ctx, `INSERT INTO digital_human_video_jobs VALUES
		(1,false,'modal',$1,2.25,'review','a1_latentsync'),
		(2,false,'modal',$1,0,'pending','a1_latentsync'),
		(3,false,'modal',$1,-1,'submitting','other'),
		(4,false,'modal',$1,0,'generated','other'),
		(5,true,'other',$1,88,'pending','a1_latentsync'),
		(6,true,'modal',$1,99,'review','other'),
		(7,false,'modal',$2,100,'review','other'),
		(8,false,'other',$1,101,'pending','other'),
		(9,false,'modal',$1,0,'review',NULL)`, start, start.Add(-time.Second))
	require.NoError(t, err)
	require.Equal(t, service.DigitalHumanMonthlyLedgerSnapshot{SettledUSD: 2.25, InFlightA1: 1, InFlightB1: 1}, read())
	_, err = db.ExecContext(ctx, `INSERT INTO digital_human_video_segments VALUES
		(5,'modal',1.5,'generated'),(5,'modal',0,'planned'),(5,'modal',0,'submitted'),
		(6,'modal',-1,'review'),(6,'modal',0,'generated'),(6,'modal',0,'pending'),
		(7,'modal',40,'generated'),(6,'other',42,'generated'),(8,'modal',0,'planned')`)
	require.NoError(t, err)
	require.Equal(t, service.DigitalHumanMonthlyLedgerSnapshot{SettledUSD: 3.75, InFlightA1: 3, InFlightB1: 4}, read())
}

func TestDigitalHumanReviewLeaseAndReceiptCAS(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	ledger := digitalHumanVideoLedger{&usageBillingRepository{db: db}}
	ctx := context.Background()
	mock.ExpectQuery(`WITH due AS .*next_poll_at<=NOW\(\).*heartbeat_at < NOW\(\)-INTERVAL '5 minutes'.*heartbeat_at IS NULL.*ORDER BY next_poll_at, updated_at, id LIMIT \$1 FOR UPDATE SKIP LOCKED.*next_poll_at=NOW\(\)\+INTERVAL '15 minutes'.*RETURNING`).WithArgs(1).WillReturnRows(sqlmock.NewRows([]string{"id"}))
	jobs, err := ledger.ClaimDueReviewDigitalHumanJobs(ctx, 1)
	require.NoError(t, err)
	require.Empty(t, jobs)
	lease := time.Now()
	mock.ExpectExec(`UPDATE digital_human_video_jobs SET next_poll_at=.*WHERE id=\$1 AND state='review' AND next_poll_at=\$2`).WithArgs("parent", lease, 60.0).WillReturnResult(sqlmock.NewResult(0, 0))
	require.NoError(t, ledger.RescheduleDigitalHumanReview(ctx, "parent", lease, time.Minute))
	// Recording new upload evidence must not reset the claimed review lease.
	mock.ExpectBegin()
	mock.ExpectQuery(`UPDATE digital_human_video_jobs SET state=\$2,.*next_poll_at=CASE WHEN state='review' AND \$2='review' THEN next_poll_at ELSE NOW\(\) END,.*failure_code=\$7`).WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectRollback()
	saved, err := ledger.ReviewDigitalHumanJob(ctx, "parent", "modal", "fc-1", "dispatch_uncertain", "POST_UPLOAD_FAILURE", "")
	require.NoError(t, err)
	require.False(t, saved)
	mock.ExpectExec(`UPDATE digital_human_video_segments SET provider=.*staged_output_key=.*state='planned'`).WithArgs("parent", 1, "runninghub", "part2", "").WillReturnResult(sqlmock.NewResult(0, 0))
	require.Error(t, ledger.RecordDigitalHumanSubmission(ctx, "parent", 1, "runninghub", "part2", ""))
	applied, err := ledger.CompleteDigitalHumanJob(ctx, "parent", "runninghub", "part2", "", 0, 0)
	require.Error(t, err)
	require.False(t, applied)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDigitalHumanSegmentPlanRollsBackAsAUnit(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	ledger := digitalHumanVideoLedger{&usageBillingRepository{db: db}}
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE digital_human_video_jobs SET is_segmented=true,master_duration_ms=.*AND NOT is_segmented`).WithArgs("parent", 61000).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`INSERT INTO digital_human_video_segments`).WithArgs("parent", 0, 0, 30700).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`INSERT INTO digital_human_video_segments`).WithArgs("parent", 1, 30300, 61000).WillReturnError(context.Canceled)
	mock.ExpectRollback()
	err = ledger.PlanDigitalHumanSegments(context.Background(), "parent", 61000, []service.DigitalHumanSegment{{Index: 0, EndMS: 30700}, {Index: 1, StartMS: 30300, EndMS: 61000}})
	require.ErrorIs(t, err, context.Canceled)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDigitalHumanDirectAPIArchiveClaimInHoldTransaction(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	ledger := digitalHumanVideoLedger{&usageBillingRepository{db: db}}
	job := service.DigitalHumanVideoJob{DurableVideoJob: service.DurableVideoJob{ID: "parent", PublicID: "dhv_test", UserID: 7, APIKeyID: 8, GroupID: 9, Seconds: 90, Model: service.DigitalHumanModelInfiniteTalkFast, HoldAmount: 17.55}, NextPollAt: time.Now().Add(3 * time.Hour), Size: "480x480"}
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT is_exclusive FROM groups .*lower\(btrim\(m.id\)\) = ANY\(\$2::text\[\]\).*FOR SHARE`).WithArgs(9, `{"pulse","dh-infinitetalk-fast"}`).WillReturnRows(sqlmock.NewRows([]string{"exclusive"}).AddRow(true))
	mock.ExpectQuery(`SELECT EXISTS .*FROM team_principals`).WithArgs(7).WillReturnRows(sqlmock.NewRows([]string{"team"}).AddRow(false))
	mock.ExpectExec(`UPDATE users SET balance=balance-`).WithArgs(7, 17.55).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`SELECT .*quota_used.*FROM api_keys CROSS JOIN`).WithArgs(8, 7, 9, 17.55).WillReturnRows(sqlmock.NewRows([]string{"allowance"}).AddRow(true))
	mock.ExpectQuery(`SELECT COUNT.*FROM digital_human_video_jobs`).WithArgs(8).WillReturnRows(sqlmock.NewRows([]string{"n"}).AddRow(0))
	mock.ExpectExec(`INSERT INTO digital_human_video_jobs .*next_poll_at`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`INSERT INTO video_studio_jobs .*receipt,state,team_id`).WithArgs(7, job.ID, 8, 9, job.Model, 90, job.Size, job.PublicID, service.VideoLaneDigitalHuman, nil).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectRollback()
	require.ErrorContains(t, ledger.ReserveDigitalHumanJob(context.Background(), job, true), "no longer writable")
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDigitalHumanWalletRechecksBothSpellingsInsideHold(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	ledger := digitalHumanVideoLedger{&usageBillingRepository{db: db}}
	job := service.DigitalHumanVideoJob{DurableVideoJob: service.DurableVideoJob{UserID: 7, GroupID: 9, APIKeyID: service.VideoStudioWalletSlot, Model: "dh-latentsync-lite", HoldAmount: 1.2}}
	const aliases = `{"echo","dh-latentsync-lite"}`
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT is_exclusive FROM groups`).WithArgs(9, aliases).WillReturnRows(sqlmock.NewRows([]string{"exclusive"}).AddRow(false))
	mock.ExpectQuery(`SELECT EXISTS .*FROM team_principals`).WithArgs(7).WillReturnRows(sqlmock.NewRows([]string{"team"}).AddRow(false))
	mock.ExpectExec(`UPDATE users SET balance=balance-`).WithArgs(7, 1.2).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`SELECT EXISTS.*FROM groups g JOIN users.*lower\(btrim\(m.id\)\) = ANY\(\$3::text\[\]\)`).WithArgs(7, 9, aliases, false).WillReturnRows(sqlmock.NewRows([]string{"allowed"}).AddRow(false))
	mock.ExpectRollback()
	require.ErrorIs(t, ledger.ReserveDigitalHumanJob(t.Context(), job, true), service.ErrGoodPutVideoGroup)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDigitalHumanHeartbeatAndSubmissionFence(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	ledger := digitalHumanVideoLedger{&usageBillingRepository{db: db}}
	instance := service.DigitalHumanOwnerInstance
	mock.ExpectExec("UPDATE digital_human_video_jobs SET heartbeat_at=.*owner_instance=.*state IN").WithArgs("parent", instance).WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, ledger.HeartbeatDigitalHumanJob(t.Context(), "parent"))
	mock.ExpectExec("UPDATE digital_human_video_jobs SET review_reason='attempt_started'.*staged_output_key=.*owner_instance=.*state='pending'.*native_id IS NULL").WithArgs("single", instance, "modal", "single-key").WillReturnResult(sqlmock.NewResult(0, 0))
	require.Error(t, ledger.FenceDigitalHumanAttempt(t.Context(), "single", -1, "modal", "single-key"))
	mock.ExpectExec("WITH active AS .*UPDATE digital_human_video_jobs.*owner_instance=.*state='pending'.*UPDATE digital_human_video_segments SET provider=.*staged_output_key=.*state='planned'").WithArgs("parent", instance, "modal", "seg-key", 1).WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, ledger.FenceDigitalHumanAttempt(t.Context(), "parent", 1, "modal", "seg-key"))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDigitalHumanNativeLongClipSettlementGuard(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	ledger := digitalHumanVideoLedger{&usageBillingRepository{db: db}}
	mock.ExpectBegin()
	mock.ExpectQuery(`UPDATE digital_human_video_jobs .*NOT is_segmented AND \(seconds<=60 OR model IN \('nova','aria','dh-nova','dh-aria'\)\)\) OR \(is_segmented AND stitched_stage_key<>'' AND master_duration_ms>0\)`).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectRollback()
	applied, err := ledger.CompleteDigitalHumanJob(t.Context(), "parent", "heygen", "native", "archive", 180, 9)
	require.NoError(t, err)
	require.False(t, applied)
	require.NoError(t, mock.ExpectationsWereMet())
}
