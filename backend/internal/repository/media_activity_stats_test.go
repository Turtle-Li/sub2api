package repository

import (
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestSplitRollupFullHours(t *testing.T) {
	// Non-aligned 7d window splits into [start, fullStart), [fullStart, fullEnd), [fullEnd, end].
	start := time.Date(2026, 12, 13, 12, 36, 10, 0, time.UTC)
	end := time.Date(2026, 12, 20, 12, 36, 10, 0, time.UTC)
	fullStart, fullEnd, ok := splitRollupFullHours(start, end)
	require.True(t, ok)
	require.Equal(t, time.Date(2026, 12, 13, 13, 0, 0, 0, time.UTC), fullStart)
	require.Equal(t, time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC), fullEnd)

	// Hour-aligned start skips leading edge.
	alignedStart := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	alignedEnd := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	fullStart, fullEnd, ok = splitRollupFullHours(alignedStart, alignedEnd)
	require.True(t, ok)
	require.Equal(t, alignedStart, fullStart)
	require.Equal(t, alignedEnd, fullEnd)

	// Narrow window without a full interior hour returns ok=false.
	shortStart := time.Date(2026, 12, 20, 12, 10, 0, 0, time.UTC)
	shortEnd := time.Date(2026, 12, 20, 12, 55, 0, 0, time.UTC)
	_, _, ok = splitRollupFullHours(shortStart, shortEnd)
	require.False(t, ok)
}

func TestShouldUseMediaActivityRollup(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 36, 0, 0, time.UTC)
	inProgress := service.MediaActivityStatusInProgress
	pendingRec := service.MediaActivityStatusPendingReconcile
	review := service.MediaActivityStatusReview
	uid := int64(42)

	// 24h admin default always uses exact raw partitions.
	require.False(t, shouldUseMediaActivityRollup(service.MediaActivityListFilter{
		AdminView: true,
		StartTime: now.Add(-24 * time.Hour),
		EndTime:   now,
	}))

	// 7d global admin uses hybrid rollup.
	require.True(t, shouldUseMediaActivityRollup(service.MediaActivityListFilter{
		AdminView: true,
		StartTime: now.Add(-7 * 24 * time.Hour),
		EndTime:   now,
	}))

	// 7d admin with terminal review filter or failures_only still uses hybrid rollup.
	require.True(t, shouldUseMediaActivityRollup(service.MediaActivityListFilter{
		AdminView: true,
		StartTime: now.Add(-7 * 24 * time.Hour),
		EndTime:   now,
		Status:    &review,
	}))
	require.True(t, shouldUseMediaActivityRollup(service.MediaActivityListFilter{
		AdminView:    true,
		StartTime:    now.Add(-7 * 24 * time.Hour),
		EndTime:      now,
		FailuresOnly: true,
	}))

	// Explicit open-status filters must query raw directly because rollup only holds terminal rows.
	require.False(t, shouldUseMediaActivityRollup(service.MediaActivityListFilter{
		AdminView: true,
		StartTime: now.Add(-7 * 24 * time.Hour),
		EndTime:   now,
		Status:    &inProgress,
	}))
	require.False(t, shouldUseMediaActivityRollup(service.MediaActivityListFilter{
		AdminView: true,
		StartTime: now.Add(-7 * 24 * time.Hour),
		EndTime:   now,
		Status:    &pendingRec,
	}))

	// Per-user, wallet-scoped, or non-admin filters stay on raw.
	require.False(t, shouldUseMediaActivityRollup(service.MediaActivityListFilter{
		AdminView: true,
		UserID:    &uid,
		StartTime: now.Add(-7 * 24 * time.Hour),
		EndTime:   now,
	}))
	require.False(t, shouldUseMediaActivityRollup(service.MediaActivityListFilter{
		AdminView:   true,
		WalletScope: "team",
		StartTime:   now.Add(-7 * 24 * time.Hour),
		EndTime:     now,
	}))
	require.False(t, shouldUseMediaActivityRollup(service.MediaActivityListFilter{
		AdminView: false,
		StartTime: now.Add(-7 * 24 * time.Hour),
		EndTime:   now,
	}))
}

func TestUpdateTerminalBatchUsesCreatedAtForHourlyBucket(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	createdAt := time.Date(2026, 12, 18, 9, 45, 12, 0, time.UTC)
	finishedAt := time.Date(2026, 12, 20, 12, 15, 0, 0, time.UTC)

	rows := sqlmock.NewRows([]string{
		"source", "operation", "status", "error_code", "charged_amount", "duration_ms", "created_at", "old_status", "old_code", "old_charge", "old_duration", "repeat_count", "old_operation",
	}).AddRow(
		service.MediaActivitySourceCLI,
		service.MediaActivityOpVideo,
		service.MediaActivityStatusReview,
		"BILLING_REVIEW",
		0.0,
		int32(3600000),
		createdAt, 1, "", 0, 0, 1, 2,
	)
	mock.ExpectQuery(`WITH prior AS .*WHERE resource_id=\$10.*FOR UPDATE.*UPDATE media_activity_logs.*RETURNING source,operation,status.*old_status,old_code,old_charge,old_duration,repeat_count,old_operation`).
		WillReturnRows(rows)

	r := &mediaActivityRepository{db: db}
	deltas, err := r.UpdateTerminalBatch(t.Context(), []service.MediaActivityTerminalUpdate{{
		ResourceID:  "vid-old-1",
		Operation:   service.MediaActivityOpVideo,
		Source:      service.MediaActivitySourceCLI,
		UserID:      89,
		CreatedHint: createdAt,
		Status:      service.MediaActivityStatusReview,
		ErrorCode:   "BILLING_REVIEW",
		FinishedAt:  finishedAt,
	}})
	require.NoError(t, err)
	require.Len(t, deltas, 1)
	require.Equal(t, time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC), deltas[0].BucketHour)
	require.Equal(t, service.MediaActivityStatusReview, deltas[0].Status)
	require.Equal(t, "BILLING_REVIEW", deltas[0].ErrorCode)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestReconcileOpenBatchStaleReviewUsesCreatedAtBucket(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	createdAt := time.Now().UTC().Add(-26 * time.Hour).Truncate(time.Second)
	expectedBucket := createdAt.UTC().Truncate(time.Hour)

	openRows := sqlmock.NewRows([]string{"id", "created_at", "user_id", "source", "operation", "resource_id"}).
		AddRow(int64(701), createdAt, int64(89), service.MediaActivitySourceCLI, service.MediaActivityOpVideo, "vid-stale-701")

	mock.ExpectQuery(`SELECT id, created_at, user_id, source, CASE WHEN operation=2 AND \(lower\(model\) IN \('echo','pulse','aura','nova','aria'\) OR lower\(model\) LIKE 'dh-%'\) THEN 7 ELSE operation END, resource_id\s+FROM media_activity_logs`).
		WillReturnRows(openRows)

	// Source job lookup returns no rows -> triggers >24h RECONCILE_STALE escalation.
	mock.ExpectQuery(`SELECT state, billing_review, charged_amount, COALESCE\(charged_currency,''\)\s+FROM video_studio_jobs`).
		WithArgs(int64(89), "vid-stale-701").
		WillReturnError(sql.ErrNoRows)
	mock.ExpectQuery(`FROM digital_human_video_jobs WHERE user_id=\$1`).WithArgs(int64(89), "vid-stale-701").WillReturnError(sql.ErrNoRows)

	mock.ExpectExec(`UPDATE media_activity_logs[\s\S]*WHERE created_at=\$8 AND id=\$9 AND status IN \(1, 4\)`).
		WillReturnResult(sqlmock.NewResult(0, 1))

	// Crucial regression check: bucket_hour ($1) must be createdAt truncated to UTC hour, never now.Truncate(time.Hour).
	mock.ExpectExec(`INSERT INTO media_activity_hourly`).
		WithArgs(
			expectedBucket,
			service.MediaActivitySourceCLI,
			service.MediaActivityOpVideo,
			service.MediaActivityStatusReview,
			"RECONCILE_STALE",
			int64(1),
			int64(1),
			float64(0),
			sqlmock.AnyArg(),
		).
		WillReturnResult(sqlmock.NewResult(0, 1))

	// Trailing helper reconcilers return no rows.
	mock.ExpectQuery(`SELECT h\.hold_ref`).WillReturnRows(sqlmock.NewRows([]string{"hold_ref", "team_id", "principal_user_id", "member_user_id", "held_amount"}))
	mock.ExpectQuery(`SELECT v\.id, v\.public_id`).WillReturnRows(sqlmock.NewRows([]string{"id", "public_id", "user_id", "actor_uid", "team_id", "api_key_id", "enrollment_operation_id", "upstream_voice_id", "preferred_name", "target_model"}))

	mock.ExpectQuery(reviewScanPattern).WillReturnRows(reviewRows())
	r := &mediaActivityRepository{db: db}
	updated, err := r.ReconcileOpenBatch(t.Context(), 2*time.Minute, 50)
	require.NoError(t, err)
	require.Equal(t, 1, updated)
	require.NoError(t, mock.ExpectationsWereMet())
}

const reviewScanPattern = `AS normalized_operation,\s*m\.resource_id,\s*m\.operation AS raw_operation\s+FROM media_activity_logs m WHERE m\.status = 5 AND m\.operation IN \(1, 2, 4, 7\) AND m\.resource_id <> '' AND m\.created_at >= NOW\(\) - INTERVAL '30 days'.*ORDER BY m\.operation, m\.created_at DESC, m\.id DESC LIMIT \$4`
const reviewUpdatePattern = `WITH prior AS .*WHERE created_at=\$10 AND id=\$11 AND status = 5 FOR UPDATE\) UPDATE media_activity_logs SET status=\$1, operation=\$12,.*FROM prior WHERE id=old_id AND created_at=old_created AND status = 5 RETURNING .*old_status,old_code,old_charge,old_duration,repeat_count,old_operation`

func reviewRows() *sqlmock.Rows {
	return sqlmock.NewRows(strings.Fields("id created uid source op rid raw_op"))
}

func TestMediaActivityReconcileResolvedReviews(t *testing.T) {
	db, m, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	r := &mediaActivityRepository{db: db}
	created := time.Now().UTC().Add(-72 * time.Hour).Truncate(time.Second)
	bucket := created.Truncate(time.Hour)
	cols := strings.Fields("source op status code charged duration created old_status old_code old_charge old_duration repeat_count old_operation")
	m.ExpectQuery(`WHERE status IN \(1, 4\)`).WillReturnRows(sqlmock.NewRows([]string{"id"}))
	m.ExpectQuery(`SELECT h\.hold_ref`).WillReturnRows(sqlmock.NewRows([]string{"hold_ref"}))
	m.ExpectQuery(`SELECT v\.id, v\.public_id`).WillReturnRows(sqlmock.NewRows([]string{"id"}))
	m.ExpectQuery(reviewScanPattern).WithArgs(0, time.Time{}, 0, 10).WillReturnRows(reviewRows().
		AddRow(11, created, 89, 1, 7, "studio-ok", 2).
		AddRow(10, created, 89, 1, 7, "studio-failed", 7).
		AddRow(9, created, 89, 1, 7, "studio-generic", 7))
	for _, tc := range []struct {
		id, oldOp, status, refund  int
		rid, state, code, currency string
		charge                     float64
	}{
		{11, 2, 2, 0, "studio-ok", "completed", "", "CNY", 3.5},
		{10, 7, 3, 2, "studio-failed", "failed", "MODAL_NO_FACE_DETECTED", "", 0},
		{9, 7, 3, 2, "studio-generic", "failed", "JOB_FAILED", "", 0},
	} {
		m.ExpectQuery(`FROM video_studio_jobs`).WithArgs(89, tc.rid).WillReturnRows(sqlmock.NewRows(strings.Fields("state review charge currency")).AddRow(tc.state, false, tc.charge, "CNY"))
		if tc.status == 3 {
			failure := tc.code
			if failure == "JOB_FAILED" {
				failure = ""
			}
			m.ExpectQuery(`SELECT failure_code FROM digital_human_video_jobs WHERE user_id=\$1 AND state='failed'`).WithArgs(89, tc.rid).WillReturnRows(sqlmock.NewRows([]string{"failure_code"}).AddRow(failure))
		}
		m.ExpectBegin()
		m.ExpectQuery(reviewUpdatePattern).WithArgs(tc.status, 0, tc.code, "", tc.charge, tc.currency, tc.refund, sqlmock.AnyArg(), 0, created, tc.id, 7).
			WillReturnRows(sqlmock.NewRows(cols).AddRow(1, 7, tc.status, tc.code, tc.charge, 8200, created, 5, "BILLING_REVIEW", 1.25, 4500, 3, tc.oldOp))
		m.ExpectExec(`INSERT INTO media_activity_hourly .*ON CONFLICT`).WithArgs(
			bucket, 1, tc.oldOp, 5, "BILLING_REVIEW", -1, -3, -1.25, -4500,
			bucket, 1, 7, tc.status, tc.code, 1, 3, tc.charge, 8200).WillReturnResult(sqlmock.NewResult(0, 2))
		m.ExpectCommit()
	}
	n, err := r.ReconcileOpenBatch(t.Context(), time.Minute, 10)
	require.NoError(t, err)
	require.Equal(t, 3, n)
	require.NoError(t, m.ExpectationsWereMet())
}

func TestMediaActivityReviewSkipsUnresolvedAndAdvances(t *testing.T) {
	db, m, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	r := &mediaActivityRepository{db: db}
	created := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Second)
	m.ExpectQuery(reviewScanPattern).WithArgs(0, time.Time{}, 0, 5).WillReturnRows(reviewRows().
		AddRow(5, created, 89, 1, 1, "image", 1).
		AddRow(4, created, 89, 1, 2, "review", 2).
		AddRow(3, created, 89, 1, 2, "uncertain", 2).
		AddRow(2, created, 89, 1, 2, "missing", 2).
		AddRow(1, created, 89, 1, 7, "dh", 2))
	m.ExpectQuery("FROM batch_image_jobs").WithArgs(89, "image").WillReturnRows(sqlmock.NewRows(strings.Fields("state err cost currency")).AddRow("running", "", nil, ""))
	cols := strings.Fields("state review charge currency")
	m.ExpectQuery("FROM video_studio_jobs").WithArgs(89, "review").WillReturnRows(sqlmock.NewRows(cols).AddRow("failed", true, 0, ""))
	m.ExpectQuery("FROM video_studio_jobs").WithArgs(89, "uncertain").WillReturnRows(sqlmock.NewRows(cols).AddRow("uncertain", false, nil, ""))
	m.ExpectQuery("FROM video_studio_jobs").WithArgs(89, "missing").WillReturnError(sql.ErrNoRows)
	m.ExpectQuery("FROM digital_human_video_jobs").WithArgs(89, "missing").WillReturnError(sql.ErrNoRows)
	m.ExpectQuery("FROM video_studio_jobs").WithArgs(89, "dh").WillReturnError(sql.ErrNoRows)
	m.ExpectQuery("FROM digital_human_video_jobs").WithArgs(89, "dh").WillReturnRows(sqlmock.NewRows(cols).AddRow("review", true, 3, "CNY"))
	m.ExpectQuery(reviewScanPattern).WithArgs(2, created, 1, 5).WillReturnRows(reviewRows().AddRow(6, created, 89, 1, 4, "bgm", 4))
	m.ExpectQuery("FROM canvas_bgm_jobs").WithArgs(89, "bgm").WillReturnRows(sqlmock.NewRows(strings.Fields("state hold actual currency")).AddRow("unknown", 1, 0, "CNY"))
	m.ExpectQuery(reviewScanPattern).WithArgs(0, time.Time{}, 0, 5).WillReturnRows(reviewRows())
	for range 3 {
		n, err := r.reconcileResolvedReviewBatch(t.Context(), 5)
		require.NoError(t, err)
		require.Zero(t, n)
	}
	require.NoError(t, m.ExpectationsWereMet())
}

func TestMediaActivityReviewRaceAndRollupFailure(t *testing.T) {
	db, m, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	r := &mediaActivityRepository{db: db}
	created := time.Now().UTC().Add(-48 * time.Hour)
	rollupErr := errors.New("rollup unavailable")
	for _, raced := range []bool{true, false} {
		m.ExpectQuery(reviewScanPattern).WillReturnRows(reviewRows().AddRow(1, created, 89, 1, 4, "bgm", 4))
		m.ExpectQuery("FROM canvas_bgm_jobs").WithArgs(89, "bgm").WillReturnRows(sqlmock.NewRows(strings.Fields("state hold actual currency")).AddRow("completed", 5, 3, "CNY"))
		m.ExpectBegin()
		rows := sqlmock.NewRows(strings.Fields("source op status code charged duration created old_status old_code old_charge old_duration repeat_count old_operation"))
		if !raced {
			rows.AddRow(1, 4, 2, "", 3, 400, created, 5, "BGM_REVIEW", 0, 20, 1, 4)
		}
		m.ExpectQuery(reviewUpdatePattern).WillReturnRows(rows)
		if !raced {
			m.ExpectExec(`INSERT INTO media_activity_hourly`).WillReturnError(rollupErr)
		}
		m.ExpectRollback()
		n, err := r.reconcileResolvedReviewBatch(t.Context(), 10)
		require.Zero(t, n)
		if raced {
			require.NoError(t, err)
		} else {
			require.ErrorIs(t, err, rollupErr)
		}
	}
	require.NoError(t, m.ExpectationsWereMet())
}

func TestMediaActivityStats_24hUsesRawExactBounds(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	start := time.Date(2026, 12, 19, 12, 36, 0, 0, time.UTC)
	end := time.Date(2026, 12, 20, 12, 36, 0, 0, time.UTC)

	mock.ExpectBegin()
	mock.ExpectExec(`SET LOCAL statement_timeout = '2000ms'`).WillReturnResult(sqlmock.NewResult(0, 0))

	opRows := sqlmock.NewRows([]string{"op", "tot", "succ", "fail", "in_prog", "rev", "charged", "dur"}).
		AddRow(service.MediaActivityOpImage, int64(3), int64(3), int64(0), int64(0), int64(0), 1.5, int64(3000))
	mock.ExpectQuery(`FROM media_activity_logs\s+WHERE created_at >= \$1 AND created_at <= \$2\s+GROUP BY operation`).
		WithArgs(start, end).
		WillReturnRows(opRows)

	mock.ExpectQuery(`SELECT error_code, COALESCE\(SUM\(repeat_count\), 0\) AS cnt\s+FROM media_activity_logs\s+WHERE created_at >= \$1 AND created_at <= \$2 AND error_code <> ''`).
		WithArgs(start, end).
		WillReturnRows(sqlmock.NewRows([]string{"error_code", "cnt"}))

	mock.ExpectRollback()

	r := &mediaActivityRepository{db: db}
	stats, err := r.Stats(t.Context(), service.MediaActivityListFilter{
		AdminView: true,
		StartTime: start,
		EndTime:   end,
	})
	require.NoError(t, err)
	require.NotNil(t, stats)
	require.False(t, stats.FromRollup)
	require.Equal(t, int64(3), stats.TotalRequests)
	require.Equal(t, int64(0), stats.ReviewCount)
	require.InDelta(t, 100.0, stats.SuccessRate, 1e-9)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestMediaActivityStats_7dHybridRollupMergesInteriorOpenAndEdges(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	start := time.Date(2026, 12, 13, 12, 36, 0, 0, time.UTC)
	fullStart := time.Date(2026, 12, 13, 13, 0, 0, 0, time.UTC)
	fullEnd := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 20, 12, 36, 0, 0, time.UTC)

	mock.ExpectBegin()
	mock.ExpectExec(`SET LOCAL statement_timeout = '2000ms'`).WillReturnResult(sqlmock.NewResult(0, 0))

	// 1. Interior rollup [fullStart, fullEnd), terminal rows only.
	mock.ExpectQuery(`FROM media_activity_hourly\s+WHERE bucket_hour >= \$1 AND bucket_hour < \$2 AND status NOT IN \(1, 4\)`).
		WithArgs(fullStart, fullEnd).
		WillReturnRows(sqlmock.NewRows([]string{"op", "tot", "succ", "fail", "in_prog", "rev", "charged", "dur"}).
			AddRow(service.MediaActivityOpVideo, int64(10), int64(8), int64(1), int64(0), int64(1), 12.0, int64(50000)))
	mock.ExpectQuery(`FROM media_activity_hourly\s+WHERE bucket_hour >= \$1 AND bucket_hour < \$2 AND status NOT IN \(1, 4\) AND error_code <> ''`).
		WithArgs(fullStart, fullEnd).
		WillReturnRows(sqlmock.NewRows([]string{"error_code", "cnt"}).
			AddRow("RECONCILE_STALE", int64(1)).
			AddRow("JOB_FAILED", int64(1)))

	// 2. Interior open rows [fullStart, fullEnd), status IN (1, 4).
	mock.ExpectQuery(`FROM media_activity_logs\s+WHERE created_at >= \$1 AND created_at < \$2 AND status IN \(1, 4\)`).
		WithArgs(fullStart, fullEnd).
		WillReturnRows(sqlmock.NewRows([]string{"op", "tot", "succ", "fail", "in_prog", "rev", "charged", "dur"}).
			AddRow(service.MediaActivityOpVideo, int64(2), int64(0), int64(0), int64(2), int64(0), 0.0, int64(2000)))
	mock.ExpectQuery(`FROM media_activity_logs\s+WHERE created_at >= \$1 AND created_at < \$2 AND status IN \(1, 4\) AND error_code <> ''`).
		WithArgs(fullStart, fullEnd).
		WillReturnRows(sqlmock.NewRows([]string{"error_code", "cnt"}))

	// 3. Leading partial edge [start, fullStart): empty -> skips error_code query.
	mock.ExpectQuery(`FROM media_activity_logs\s+WHERE created_at >= \$1 AND created_at < \$2\s+GROUP BY operation`).
		WithArgs(start, fullStart).
		WillReturnRows(sqlmock.NewRows([]string{"op", "tot", "succ", "fail", "in_prog", "rev", "charged", "dur"}))

	// 4. Trailing partial edge [fullEnd, end]: 1 failed image call.
	mock.ExpectQuery(`FROM media_activity_logs\s+WHERE created_at >= \$1 AND created_at <= \$2\s+GROUP BY operation`).
		WithArgs(fullEnd, end).
		WillReturnRows(sqlmock.NewRows([]string{"op", "tot", "succ", "fail", "in_prog", "rev", "charged", "dur"}).
			AddRow(service.MediaActivityOpImage, int64(1), int64(0), int64(2), int64(0), int64(0), 0.0, int64(500)))
	mock.ExpectQuery(`FROM media_activity_logs\s+WHERE created_at >= \$1 AND created_at <= \$2 AND error_code <> ''`).
		WithArgs(fullEnd, end).
		WillReturnRows(sqlmock.NewRows([]string{"error_code", "cnt"}).
			AddRow("JOB_FAILED", int64(2)))

	mock.ExpectRollback()

	r := &mediaActivityRepository{db: db}
	stats, err := r.Stats(t.Context(), service.MediaActivityListFilter{
		AdminView: true,
		StartTime: start,
		EndTime:   end,
	})
	require.NoError(t, err)
	require.NotNil(t, stats)
	require.True(t, stats.FromRollup)
	require.Equal(t, int64(13), stats.TotalRequests)
	require.Equal(t, int64(8), stats.SucceededCount)
	require.Equal(t, int64(3), stats.FailedCount)
	require.Equal(t, int64(2), stats.InProgressCount)
	require.Equal(t, int64(1), stats.ReviewCount)
	require.InDelta(t, 12.0, stats.TotalCharged, 1e-9)
	require.Equal(t, int64(52500/13), stats.AvgDurationMs)
	require.Len(t, stats.ByOperation, 2)
	require.Equal(t, service.MediaActivityOpImage, stats.ByOperation[0].Operation)
	require.Equal(t, service.MediaActivityOpVideo, stats.ByOperation[1].Operation)
	require.Equal(t, int64(12), stats.ByOperation[1].Total)
	require.Equal(t, []service.MediaActivityErrorBucket{
		{ErrorCode: "JOB_FAILED", Count: 3},
		{ErrorCode: "RECONCILE_STALE", Count: 1},
	}, stats.TopErrorCodes)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestMediaActivityStats_7dFailuresOnlySplitsTerminalAndPendingReconcile(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	// Hour-aligned start -> skips leading edge query.
	start := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	fullEnd := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 20, 12, 15, 0, 0, time.UTC)

	mock.ExpectBegin()
	mock.ExpectExec(`SET LOCAL statement_timeout = '2000ms'`).WillReturnResult(sqlmock.NewResult(0, 0))

	// Rollup handles terminal statuses 3 and 5.
	mock.ExpectQuery(`FROM media_activity_hourly\s+WHERE bucket_hour >= \$1 AND bucket_hour < \$2 AND status IN \(3, 5\)`).
		WithArgs(start, fullEnd).
		WillReturnRows(sqlmock.NewRows([]string{"op", "tot", "succ", "fail", "in_prog", "rev", "charged", "dur"}).
			AddRow(service.MediaActivityOpVideo, int64(1), int64(0), int64(0), int64(0), int64(1), 0.0, int64(1000)))
	mock.ExpectQuery(`FROM media_activity_hourly\s+WHERE bucket_hour >= \$1 AND bucket_hour < \$2 AND status IN \(3, 5\) AND error_code <> ''`).
		WithArgs(start, fullEnd).
		WillReturnRows(sqlmock.NewRows([]string{"error_code", "cnt"}).AddRow("RECONCILE_STALE", int64(1)))

	// Interior open raw handles pending_reconcile (status = 4) only.
	mock.ExpectQuery(`FROM media_activity_logs\s+WHERE created_at >= \$1 AND created_at < \$2 AND status = 4`).
		WithArgs(start, fullEnd).
		WillReturnRows(sqlmock.NewRows([]string{"op", "tot", "succ", "fail", "in_prog", "rev", "charged", "dur"}).
			AddRow(service.MediaActivityOpTTS, int64(1), int64(0), int64(0), int64(1), int64(0), 0.0, int64(400)))
	mock.ExpectQuery(`FROM media_activity_logs\s+WHERE created_at >= \$1 AND created_at < \$2 AND status = 4 AND error_code <> ''`).
		WithArgs(start, fullEnd).
		WillReturnRows(sqlmock.NewRows([]string{"error_code", "cnt"}).AddRow("AUDIO_TTS_PENDING_RECONCILE", int64(1)))

	// Trailing edge handles status IN (3, 4, 5).
	mock.ExpectQuery(`FROM media_activity_logs\s+WHERE created_at >= \$1 AND created_at <= \$2 AND status IN \(3, 4, 5\)`).
		WithArgs(fullEnd, end).
		WillReturnRows(sqlmock.NewRows([]string{"op", "tot", "succ", "fail", "in_prog", "rev", "charged", "dur"}))

	mock.ExpectRollback()

	r := &mediaActivityRepository{db: db}
	stats, err := r.Stats(t.Context(), service.MediaActivityListFilter{
		AdminView:    true,
		StartTime:    start,
		EndTime:      end,
		FailuresOnly: true,
	})
	require.NoError(t, err)
	require.True(t, stats.FromRollup)
	require.Equal(t, int64(2), stats.TotalRequests)
	require.Equal(t, int64(1), stats.ReviewCount)
	require.Equal(t, int64(1), stats.InProgressCount)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestMediaActivityStats_7dReviewFilterSkipsOpenQuery(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	start := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	fullEnd := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 20, 12, 15, 0, 0, time.UTC)
	review := service.MediaActivityStatusReview

	mock.ExpectBegin()
	mock.ExpectExec(`SET LOCAL statement_timeout = '2000ms'`).WillReturnResult(sqlmock.NewResult(0, 0))

	// Rollup handles status = 5; interior open query is skipped completely.
	mock.ExpectQuery(`FROM media_activity_hourly\s+WHERE bucket_hour >= \$1 AND bucket_hour < \$2 AND status = \$3`).
		WithArgs(start, fullEnd, review).
		WillReturnRows(sqlmock.NewRows([]string{"op", "tot", "succ", "fail", "in_prog", "rev", "charged", "dur"}).
			AddRow(service.MediaActivityOpVideo, int64(1), int64(0), int64(0), int64(0), int64(1), 0.0, int64(1000)))
	mock.ExpectQuery(`FROM media_activity_hourly\s+WHERE bucket_hour >= \$1 AND bucket_hour < \$2 AND status = \$3 AND error_code <> ''`).
		WithArgs(start, fullEnd, review).
		WillReturnRows(sqlmock.NewRows([]string{"error_code", "cnt"}).AddRow("RECONCILE_STALE", int64(1)))

	// Trailing edge checks status = 5 directly.
	mock.ExpectQuery(`FROM media_activity_logs\s+WHERE created_at >= \$1 AND created_at <= \$2 AND status = \$3`).
		WithArgs(fullEnd, end, review).
		WillReturnRows(sqlmock.NewRows([]string{"op", "tot", "succ", "fail", "in_prog", "rev", "charged", "dur"}))

	mock.ExpectRollback()

	r := &mediaActivityRepository{db: db}
	stats, err := r.Stats(t.Context(), service.MediaActivityListFilter{
		AdminView: true,
		StartTime: start,
		EndTime:   end,
		Status:    &review,
	})
	require.NoError(t, err)
	require.True(t, stats.FromRollup)
	require.Equal(t, int64(1), stats.ReviewCount)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestMediaActivityReviewRollupReversal(t *testing.T) {
	for _, st := range []int16{service.MediaActivityStatusSucceeded, service.MediaActivityStatusFailed} {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		created := time.Date(2026, 12, 24, 7, 51, 0, 0, time.UTC)
		cols := []string{"source", "operation", "status", "error_code", "charged_amount", "duration_ms", "created_at", "old_status", "old_code", "old_charge", "old_duration", "repeat_count", "old_operation"}
		code := ""
		if st == service.MediaActivityStatusFailed {
			code = "MODAL_UPLOAD_TIMEOUT"
		}
		pattern := `WITH prior AS .*status=5 AND \$1::smallint IN \(2,3\).*FOR UPDATE.*status=old_status.*RETURNING .*old_status,old_code,old_charge,old_duration,repeat_count,old_operation`
		mock.ExpectQuery(pattern).WillReturnRows(sqlmock.NewRows(cols).AddRow(1, 2, st, code, 3.5, 2500, created, 5, "BILLING_REVIEW", 1.5, 1250, 2, 2))
		mock.ExpectQuery(pattern).WillReturnRows(sqlmock.NewRows(cols))
		r := &mediaActivityRepository{db: db}
		u := []service.MediaActivityTerminalUpdate{{OperationID: "review", Status: st, CreatedHint: created}}
		d, err := r.UpdateTerminalBatch(t.Context(), u)
		require.NoError(t, err)
		require.Len(t, d, 2)
		require.Equal(t, service.MediaActivityHourlyDelta{BucketHour: created.Truncate(time.Hour), Source: 1, Operation: 2, Status: 5, ErrorCode: "BILLING_REVIEW", RequestCount: -1, RepeatSum: -2, ChargedSum: -1.5, DurationMsSum: -1250}, d[0])
		require.Equal(t, st, d[1].Status)
		require.Equal(t, code, d[1].ErrorCode)
		require.Equal(t, int64(0), d[0].RequestCount+d[1].RequestCount)
		require.Equal(t, int64(0), d[0].RepeatSum+d[1].RepeatSum)
		d, err = r.UpdateTerminalBatch(t.Context(), u)
		require.NoError(t, err)
		require.Empty(t, d)
		require.NoError(t, mock.ExpectationsWereMet())
		_ = db.Close()
	}
}
