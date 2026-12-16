package repository

import (
	"context"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestUserRepository_GetUserFrozenHolds_ComputesTrackedAndOrphan(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := &userRepository{sql: db}
	created := time.Now().Add(-2 * time.Hour)

	mock.ExpectQuery(`SELECT COALESCE\(balance, 0\)::text`).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen_balance", "wallet_frozen_paid"}).
			AddRow("10.00", "7.50", "1.00"))

	// cc_video_jobs: 1 stuck review hold of 3.50
	mock.ExpectQuery(`FROM cc_video_jobs`).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "public_id", "native_id", "model", "state", "review_reason", "hold_amount", "currency", "created_at"}).
			AddRow("11111111-1111-1111-1111-111111111111", "ccv_abc", "", "seedance-2.5", "review", "submission_unconfirmed", "3.50", "CNY", created))

	// Other video tables empty
	for _, tbl := range []string{"goodput_video_jobs", "workbuddy_video_jobs", "hiapi_video_jobs", "muse_studio_video_jobs"} {
		mock.ExpectQuery(`FROM ` + tbl).
			WithArgs(int64(42)).
			WillReturnRows(sqlmock.NewRows([]string{"id", "public_id", "native_id", "model", "state", "review_reason", "hold_amount", "currency", "created_at"}))
	}
	// batch_image_jobs empty
	mock.ExpectQuery(`FROM batch_image_jobs`).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"batch_id", "model", "status", "hold_amount", "currency", "created_at"}))
	// canvas_bgm_jobs empty
	mock.ExpectQuery(`FROM canvas_bgm_jobs`).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"asset_id", "request_id", "state", "hold_amount", "currency", "created_at", "deadline_at"}))
	// payment_wallet_fundings: 1.00 protected refund hold
	mock.ExpectQuery(`FROM payment_wallet_fundings`).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"payment_order_id", "out_trade_no", "reserved", "updated_at"}).
			AddRow("99", "ORD-99", "1.00", created))

	report, err := repo.GetUserFrozenHolds(context.Background(), 42)
	require.NoError(t, err)
	require.InDelta(t, 10.0, report.Balance, 1e-8)
	require.InDelta(t, 7.5, report.FrozenBalance, 1e-8)
	require.InDelta(t, 1.0, report.WalletFrozenPaid, 1e-8)
	require.InDelta(t, 4.5, report.TrackedHoldTotal, 1e-8)
	// 7.50 frozen - 1.00 protected refund - 3.50 cc_video = 3.00 orphan
	require.InDelta(t, 3.0, report.OrphanFrozenBalance, 1e-8)
	require.Len(t, report.Items, 2)
	require.True(t, report.Items[0].Releasable || report.Items[1].Releasable)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestUserRepository_ReleaseUserFrozenHold_CCVideoReviewRefundsBalance(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := &userRepository{sql: db}
	jobID := "11111111-1111-1111-1111-111111111111"
	studioID := "22222222-2222-2222-2222-222222222222"

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT COALESCE\(balance, 0\)::text.*FOR UPDATE`).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen_balance", "wallet_frozen_paid"}).
			AddRow("10.00", "3.50", "0"))
	mock.ExpectQuery(`SELECT state.*FROM cc_video_jobs.*FOR UPDATE`).
		WithArgs(jobID, int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"state", "public_id", "native_id", "hold_amount", "currency", "api_key_id", "group_id", "model", "studio_request_id", "created_at"}).
			AddRow("review", "ccv_abc", "", "3.50", "CNY", int64(0), int64(7), "seedance-2.5", studioID, time.Now().Add(-2*time.Hour)))
	mock.ExpectExec(`UPDATE cc_video_jobs SET state = \$2`).
		WithArgs(jobID, "failed", int64(42), "review").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`UPDATE video_studio_jobs`).
		WithArgs(int64(42), studioID, int64(7), "seedance-2.5").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`UPDATE users\s+SET balance = balance \+ \$2::numeric`).
		WithArgs(int64(42), "3.5", "3.5").
		WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen_balance"}).AddRow("13.50", "0.00"))
	mock.ExpectCommit()

	res, err := repo.ReleaseUserFrozenHold(context.Background(), 42, service.ReleaseFrozenHoldInput{
		Source:   service.FrozenHoldSourceCCVideo,
		RecordID: jobID,
		Action:   service.FrozenHoldActionReleaseToBalance,
		Reason:   "upstream confirmed never submitted",
	})
	require.NoError(t, err)
	require.InDelta(t, 3.5, res.Amount, 1e-8)
	require.InDelta(t, 13.5, res.Balance, 1e-8)
	require.InDelta(t, 0.0, res.FrozenBalance, 1e-8)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestUserRepository_ReleaseUserFrozenHold_BlocksFreshPendingVideo(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := &userRepository{sql: db}
	jobID := "11111111-1111-1111-1111-111111111111"

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT COALESCE\(balance, 0\)::text.*FOR UPDATE`).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen_balance", "wallet_frozen_paid"}).
			AddRow("10.00", "3.50", "0"))
	mock.ExpectQuery(`SELECT state.*FROM cc_video_jobs.*FOR UPDATE`).
		WithArgs(jobID, int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"state", "public_id", "native_id", "hold_amount", "currency", "api_key_id", "group_id", "model", "studio_request_id", "created_at"}).
			AddRow("pending", "ccv_abc", "nat_1", "3.50", "CNY", int64(0), int64(7), "seedance-2.5", "", time.Now().Add(-5*time.Minute)))
	mock.ExpectRollback()

	_, err = repo.ReleaseUserFrozenHold(context.Background(), 42, service.ReleaseFrozenHoldInput{
		Source:   service.FrozenHoldSourceCCVideo,
		RecordID: jobID,
		Action:   service.FrozenHoldActionReleaseToBalance,
		Reason:   "attempt premature release",
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "30 分钟")
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestUserRepository_ReleaseUserFrozenHold_OrphanResidualProtectsRefundHold(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := &userRepository{sql: db}

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT COALESCE\(balance, 0\)::text.*FOR UPDATE`).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen_balance", "wallet_frozen_paid"}).
			AddRow("10.00", "5.00", "2.00"))
	for _, tbl := range []string{"cc_video_jobs", "goodput_video_jobs", "workbuddy_video_jobs", "hiapi_video_jobs", "muse_studio_video_jobs"} {
		mock.ExpectQuery(`FROM ` + tbl).
			WithArgs(int64(42)).
			WillReturnRows(sqlmock.NewRows([]string{"id", "public_id", "native_id", "model", "state", "review_reason", "hold_amount", "currency", "created_at"}))
	}
	mock.ExpectQuery(`FROM batch_image_jobs`).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"batch_id", "model", "status", "hold_amount", "currency", "created_at"}))
	mock.ExpectQuery(`FROM canvas_bgm_jobs`).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"asset_id", "request_id", "state", "hold_amount", "currency", "created_at", "deadline_at"}))
	mock.ExpectQuery(`FROM payment_wallet_fundings`).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"payment_order_id", "out_trade_no", "reserved", "updated_at"}))
	// Only 3.00 (= 5.00 - 2.00 wallet_frozen_paid) is released
	mock.ExpectQuery(`UPDATE users\s+SET balance = balance \+ \$2::numeric`).
		WithArgs(int64(42), "3", "3").
		WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen_balance"}).AddRow("13.00", "2.00"))
	mock.ExpectCommit()

	res, err := repo.ReleaseUserFrozenHold(context.Background(), 42, service.ReleaseFrozenHoldInput{
		Source: service.FrozenHoldSourceOrphanResidual,
		Action: service.FrozenHoldActionReleaseToBalance,
		Reason: "reconciled legacy orphan frozen balance",
	})
	require.NoError(t, err)
	require.InDelta(t, 3.0, res.Amount, 1e-8)
	require.InDelta(t, 13.0, res.Balance, 1e-8)
	require.InDelta(t, 2.0, res.FrozenBalance, 1e-8)
	require.NoError(t, mock.ExpectationsWereMet())
}
