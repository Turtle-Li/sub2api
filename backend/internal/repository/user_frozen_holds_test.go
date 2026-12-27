package repository

import (
	"context"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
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
		WillReturnRows(sqlmock.NewRows([]string{"id", "public_id", "native_id", "model", "state", "review_reason", "hold_amount", "currency", "created_at", "phase", "code", "attempts", "success_at", "retry"}).
			AddRow("11111111-1111-1111-1111-111111111111", "ccv_abc", "", "seedance-2.5", "review", "submission_unconfirmed", "3.50", "CNY", created, "", "", 0, nil, false))

	// Other video tables empty
	for _, tbl := range []string{"goodput_video_jobs", "workbuddy_video_jobs", "hiapi_video_jobs", "muse_studio_video_jobs"} {
		mock.ExpectQuery(`FROM ` + tbl).
			WithArgs(int64(42)).
			WillReturnRows(sqlmock.NewRows([]string{"id", "public_id", "native_id", "model", "state", "review_reason", "hold_amount", "currency", "created_at"}))
	}
	mock.ExpectQuery(`FROM digital_human_video_jobs`).WithArgs(int64(42)).
		WillReturnError(&pq.Error{Code: "42P01"})
	// batch_image_jobs empty
	mock.ExpectQuery(`FROM batch_image_jobs`).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"batch_id", "model", "status", "hold_amount", "currency", "created_at"}))
	// canvas_bgm_jobs empty
	mock.ExpectQuery(`FROM canvas_bgm_jobs`).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"asset_id", "request_id", "state", "hold_amount", "currency", "created_at", "deadline_at"}))
	// cli_team_budget_holds sync holds empty
	mock.ExpectQuery(`FROM cli_team_budget_holds h`).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"hold_ref", "held_amount", "created_at", "billed", "voice_status", "tts_idem_status", "voice_idem_status"}))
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

func TestUserFrozenHoldsProtectDigitalHumanBillingOwner(t *testing.T) {
	for _, tc := range []struct {
		name, state string
		owner       int64
		team        bool
	}{
		{"personal submitting", "submitting", 42, false},
		{"personal pending", "pending", 42, false},
		{"team review", "review", 900, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			t.Cleanup(func() { _ = db.Close() })
			repo := &userRepository{sql: db}
			const id = "11111111-1111-1111-1111-111111111111"
			created := time.Now().Add(-2 * time.Hour)
			expectLedgers := func(inTx bool) {
				empty := func() *sqlmock.Rows { return sqlmock.NewRows([]string{"unused"}) }
				for _, table := range []string{"cc_video_jobs", "goodput_video_jobs", "workbuddy_video_jobs", "hiapi_video_jobs", "muse_studio_video_jobs"} {
					mock.ExpectQuery("FROM " + table).WithArgs(tc.owner).WillReturnRows(empty())
				}
				if inTx {
					mock.ExpectQuery(`SELECT to_regclass\(\$1\) IS NOT NULL`).WithArgs("digital_human_video_jobs").
						WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
				}
				mock.ExpectQuery(`FROM digital_human_video_jobs WHERE COALESCE\(billing_user_id, user_id\) = \$1 AND state IN \('submitting', 'pending', 'review'\)`).
					WithArgs(tc.owner).
					WillReturnRows(sqlmock.NewRows([]string{"id", "public_id", "native_id", "model", "state", "review_reason", "hold_amount", "currency", "created_at", "phase", "code", "attempts", "success_at", "retry"}).
						AddRow(id, "dhv_test", "receipt", "pulse", tc.state, "", "3.50", "CNY", created, "", "", 0, nil, false))
				mock.ExpectQuery("FROM batch_image_jobs").WithArgs(tc.owner).WillReturnRows(empty())
				mock.ExpectQuery("FROM canvas_bgm_jobs").WithArgs(tc.owner).WillReturnRows(empty())
				syncRows := empty()
				if inTx {
					syncRows = sqlmock.NewRows([]string{"sum"}).AddRow("0")
				}
				mock.ExpectQuery(`FROM cli_team_budget_holds h.*AND \(h.hold_ref LIKE 'tts:%' OR h.hold_ref LIKE 'voice:%'\)`).
					WithArgs(tc.owner).WillReturnRows(syncRows)
				mock.ExpectQuery("FROM payment_wallet_fundings").WithArgs(tc.owner).WillReturnRows(empty())
			}

			mock.ExpectQuery(`SELECT COALESCE\(balance, 0\)::text`).WithArgs(tc.owner).
				WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen_balance", "wallet_frozen_paid"}).AddRow("10", "3.50", "0"))
			expectLedgers(false)
			report, err := repo.GetUserFrozenHolds(t.Context(), tc.owner)
			require.NoError(t, err)
			require.Equal(t, 3.5, report.TrackedHoldTotal)
			require.Zero(t, report.OrphanFrozenBalance)
			require.Len(t, report.Items, 1)
			item := report.Items[0]
			require.Equal(t, "digital_human_video_jobs", item.Source)
			require.Equal(t, tc.state, item.State)
			require.Equal(t, 3.5, item.HoldAmount)
			require.False(t, item.Releasable)
			require.NotEmpty(t, item.BlockReason)

			mock.ExpectBegin()
			mock.ExpectQuery(`SELECT COALESCE\(u.balance, 0\)::text.*FOR UPDATE`).WithArgs(tc.owner).
				WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen_balance", "wallet_frozen_paid", "is_team_principal"}).
					AddRow("10", "3.50", "0", tc.team))
			expectLedgers(true)
			mock.ExpectRollback()
			_, err = repo.ReleaseUserFrozenHold(t.Context(), tc.owner, service.ReleaseFrozenHoldInput{Source: service.FrozenHoldSourceOrphanResidual})
			require.Equal(t, "FROZEN_HOLD_NO_ORPHAN", infraerrors.Reason(err))

			mock.ExpectBegin()
			mock.ExpectRollback()
			_, err = repo.ReleaseUserFrozenHold(t.Context(), tc.owner, service.ReleaseFrozenHoldInput{Source: item.Source, RecordID: id})
			require.ErrorIs(t, err, service.ErrFrozenHoldInvalid)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestUserRepository_ReleaseUserFrozenHold_CCVideoReviewRefundsBalance(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := &userRepository{sql: db}
	jobID := "11111111-1111-1111-1111-111111111111"
	studioID := "22222222-2222-2222-2222-222222222222"

	mock.ExpectBegin()
	// Specific video hold locks cc_video_jobs FIRST (matching automatic settlement lock order), then users.
	mock.ExpectQuery(`SELECT id::text,\s+state.*FROM cc_video_jobs.*FOR UPDATE`).
		WithArgs(jobID, int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "state", "public_id", "native_id", "hold_amount", "currency", "api_key_id", "group_id", "model", "studio_request_id", "created_at", "user_id", "team_id"}).
			AddRow(jobID, "review", "ccv_abc", "", "3.50", "CNY", int64(0), int64(7), "seedance-2.5", studioID, time.Now().Add(-2*time.Hour), int64(42), int64(0)))
	mock.ExpectExec(`UPDATE cc_video_jobs SET state = \$2`).
		WithArgs(jobID, "failed", int64(42), "review", false).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`UPDATE video_studio_jobs`).
		WithArgs(int64(42), studioID, int64(7), "seedance-2.5").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`UPDATE ops_alert_events.*cc_video_job_id`).WithArgs(jobID).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`SELECT EXISTS\(SELECT 1 FROM team_principals.*FOR UPDATE OF u`).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"is_team_principal"}).AddRow(false))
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
	mock.ExpectQuery(`SELECT id::text,\s+state.*FROM cc_video_jobs.*FOR UPDATE`).
		WithArgs(jobID, int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "state", "public_id", "native_id", "hold_amount", "currency", "api_key_id", "group_id", "model", "studio_request_id", "created_at", "user_id", "team_id"}).
			AddRow(jobID, "pending", "ccv_abc", "nat_1", "3.50", "CNY", int64(0), int64(7), "seedance-2.5", "", time.Now().Add(-5*time.Minute), int64(42), int64(0)))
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
	mock.ExpectQuery(`SELECT COALESCE\(u\.balance, 0\)::text.*FOR UPDATE`).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen_balance", "wallet_frozen_paid", "is_team_principal"}).
			AddRow("10.00", "5.00", "2.00", false))
	for _, tbl := range []string{"cc_video_jobs", "goodput_video_jobs", "workbuddy_video_jobs", "hiapi_video_jobs", "muse_studio_video_jobs"} {
		mock.ExpectQuery(`FROM ` + tbl).
			WithArgs(int64(42)).
			WillReturnRows(sqlmock.NewRows([]string{"id", "public_id", "native_id", "model", "state", "review_reason", "hold_amount", "currency", "created_at"}))
	}
	mock.ExpectQuery(`SELECT to_regclass\(\$1\) IS NOT NULL`).WithArgs("digital_human_video_jobs").
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectQuery(`FROM batch_image_jobs`).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"batch_id", "model", "status", "hold_amount", "currency", "created_at"}))
	mock.ExpectQuery(`FROM canvas_bgm_jobs`).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"asset_id", "request_id", "state", "hold_amount", "currency", "created_at", "deadline_at"}))
	mock.ExpectQuery(`FROM cli_team_budget_holds h`).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"sum"}).AddRow("0"))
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

func TestUserRepository_ReleaseUserFrozenHold_TeamVideoReleasesTeamHoldWithoutInflatingBalance(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := &userRepository{sql: db}
	principalID := int64(900)
	memberID := int64(42)
	teamID := int64(7)
	rawInputID := "11111111-1111-1111-1111-11111111111A"
	canonicalID := "11111111-1111-1111-1111-11111111111a"
	holdRef := "video:cc_video_jobs:" + canonicalID

	mock.ExpectBegin()
	// Lock order MUST be cc_video_jobs -> cli_team_budget_holds -> users -> team_budget_counters.
	mock.ExpectQuery(`SELECT id::text,\s+state.*FROM cc_video_jobs.*COALESCE\(billing_user_id, user_id\) = \$2.*FOR UPDATE`).
		WithArgs(rawInputID, principalID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "state", "public_id", "native_id", "hold_amount", "currency", "api_key_id", "group_id", "model", "studio_request_id", "created_at", "user_id", "team_id"}).
			AddRow(canonicalID, "review", "ccv_team", "", "3.50", "CNY", int64(0), int64(7), "seedance-2.5", "", time.Now().Add(-2*time.Hour), memberID, teamID))
	mock.ExpectExec(`UPDATE cc_video_jobs SET state = \$2,retry_payload=NULL,archive_lease_token=''.*WHERE id=\$1::uuid AND COALESCE\(billing_user_id,user_id\)=\$3 AND state=\$4.*upstream_succeeded_at IS NULL.*archive_stalled`).WithArgs(rawInputID, "failed", principalID, "review", false).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`UPDATE ops_alert_events.*cc_video_job_id`).WithArgs(rawInputID).WillReturnResult(sqlmock.NewResult(0, 1))
	// Team hold release uses canonical lowercase UUID, validates team ownership, lowers ONLY frozen_balance, marks hold released, and bumps generation.
	mock.ExpectQuery(`SELECT h\.status, h\.team_id, t\.principal_user_id, h\.member_user_id, h\.daily_key, h\.monthly_key, h\.held_amount\s+FROM cli_team_budget_holds h\s+JOIN teams t ON t\.id = h\.team_id\s+WHERE h\.hold_ref = \$1\s+FOR UPDATE OF h`).
		WithArgs(holdRef).
		WillReturnRows(sqlmock.NewRows([]string{"status", "team_id", "principal_user_id", "member_user_id", "daily_key", "monthly_key", "held_amount"}).
			AddRow("held", teamID, principalID, memberID, "2026-12-17", "2026-12", "3.50"))
	mock.ExpectQuery(`UPDATE users\s+SET frozen_balance = COALESCE\(frozen_balance, 0\) - \$1`).
		WithArgs(sqlmock.AnyArg(), principalID).
		WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen_balance"}).AddRow(100.0, 0.0))
	mock.ExpectExec(`UPDATE cli_team_budget_holds\s+SET status = 'released'`).
		WithArgs(holdRef).
		WillReturnResult(sqlmock.NewResult(0, 1))
	for i := 0; i < 4; i++ {
		mock.ExpectExec(`INSERT INTO team_budget_counters`).
			WillReturnResult(sqlmock.NewResult(0, 1))
	}
	mock.ExpectCommit()

	res, err := repo.ReleaseUserFrozenHold(context.Background(), principalID, service.ReleaseFrozenHoldInput{
		Source:   service.FrozenHoldSourceCCVideo,
		RecordID: rawInputID,
		Action:   service.FrozenHoldActionReleaseToBalance,
		Reason:   "team video hold manual release",
	})
	require.NoError(t, err)
	require.Equal(t, canonicalID, res.RecordID)
	require.InDelta(t, 3.5, res.Amount, 1e-8)
	require.InDelta(t, 100.0, res.Balance, 1e-8)
	require.InDelta(t, 0.0, res.FrozenBalance, 1e-8)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestUserRepository_ReleaseUserFrozenHold_TeamPrincipalOrphanDoesNotInflateBalance(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := &userRepository{sql: db}
	principalID := int64(900)

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT COALESCE\(u\.balance, 0\)::text.*FOR UPDATE`).
		WithArgs(principalID).
		WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen_balance", "wallet_frozen_paid", "is_team_principal"}).
			AddRow("100.00", "4.00", "0", true))
	for _, tbl := range []string{"cc_video_jobs", "goodput_video_jobs", "workbuddy_video_jobs", "hiapi_video_jobs", "muse_studio_video_jobs"} {
		mock.ExpectQuery(`FROM ` + tbl).
			WithArgs(principalID).
			WillReturnRows(sqlmock.NewRows([]string{"id", "public_id", "native_id", "model", "state", "review_reason", "hold_amount", "currency", "created_at"}))
	}
	mock.ExpectQuery(`SELECT to_regclass\(\$1\) IS NOT NULL`).WithArgs("digital_human_video_jobs").
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectQuery(`FROM batch_image_jobs`).
		WithArgs(principalID).
		WillReturnRows(sqlmock.NewRows([]string{"batch_id", "model", "status", "hold_amount", "currency", "created_at"}))
	mock.ExpectQuery(`FROM canvas_bgm_jobs`).
		WithArgs(principalID).
		WillReturnRows(sqlmock.NewRows([]string{"asset_id", "request_id", "state", "hold_amount", "currency", "created_at", "deadline_at"}))
	mock.ExpectQuery(`FROM cli_team_budget_holds h`).
		WithArgs(principalID).
		WillReturnRows(sqlmock.NewRows([]string{"sum"}).AddRow("0"))
	mock.ExpectQuery(`FROM payment_wallet_fundings`).
		WithArgs(principalID).
		WillReturnRows(sqlmock.NewRows([]string{"payment_order_id", "out_trade_no", "reserved", "updated_at"}))
	// For team principal, refundToBalance MUST be "0" while frozen_balance decreases by "4".
	mock.ExpectQuery(`UPDATE users\s+SET balance = balance \+ \$2::numeric`).
		WithArgs(principalID, "0", "4").
		WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen_balance"}).AddRow("100.00", "0.00"))
	mock.ExpectCommit()

	res, err := repo.ReleaseUserFrozenHold(context.Background(), principalID, service.ReleaseFrozenHoldInput{
		Source: service.FrozenHoldSourceOrphanResidual,
		Action: service.FrozenHoldActionReleaseToBalance,
		Reason: "release orphan frozen on team principal",
	})
	require.NoError(t, err)
	require.InDelta(t, 4.0, res.Amount, 1e-8)
	require.InDelta(t, 100.0, res.Balance, 1e-8)
	require.InDelta(t, 0.0, res.FrozenBalance, 1e-8)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestUserRepository_ReleaseUserFrozenHold_CLITeamSyncBlocksDoubleChargeAndAllowsRelease(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := &userRepository{sql: db}
	principalID := int64(900)
	teamID := int64(7)
	memberID := int64(42)
	op := "op-tts-reconcile-1"
	holdRef := "tts:" + op
	oldTime := time.Now().Add(-30 * time.Minute)

	// 1. If usage_billing_dedup (or archive) already recorded a debit for op, ConfirmCaptured MUST be rejected 409 (after acquiring FOR UPDATE lock on hold).
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT h\.team_id, t\.principal_user_id\s+FROM cli_team_budget_holds h\s+JOIN teams t ON t\.id = h\.team_id`).
		WithArgs(holdRef).
		WillReturnRows(sqlmock.NewRows([]string{"team_id", "principal_user_id"}).AddRow(teamID, principalID))
	mock.ExpectQuery(`SELECT h\.member_user_id, h\.status, h\.held_amount::text, h\.created_at\s+FROM cli_team_budget_holds h\s+WHERE h\.hold_ref = \$1\s+FOR UPDATE OF h`).
		WithArgs(holdRef).
		WillReturnRows(sqlmock.NewRows([]string{"member_user_id", "status", "held_amount", "created_at"}).
			AddRow(memberID, "held", "0.50", oldTime))
	mock.ExpectQuery(`EXISTS\(SELECT 1 FROM usage_billing_dedup WHERE request_id = \$1.*OR EXISTS\(SELECT 1 FROM usage_billing_dedup_archive`).
		WithArgs(op, int64(0)).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectRollback()

	_, err = repo.ReleaseUserFrozenHold(context.Background(), principalID, service.ReleaseFrozenHoldInput{
		Source:   service.FrozenHoldSourceCLITeamSync,
		RecordID: holdRef,
		Action:   service.FrozenHoldActionConfirmCaptured,
		Reason:   "attempt double capture on already billed sync hold",
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "重复")

	// 2. ReleaseToBalance cleanly releases a stale unbilled sync hold under lock and atomically rewrites cli_idempotency_keys (status + resource_id + response_status + response_body).
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT h\.team_id, t\.principal_user_id\s+FROM cli_team_budget_holds h\s+JOIN teams t ON t\.id = h\.team_id`).
		WithArgs(holdRef).
		WillReturnRows(sqlmock.NewRows([]string{"team_id", "principal_user_id"}).AddRow(teamID, principalID))
	mock.ExpectQuery(`SELECT h\.member_user_id, h\.status, h\.held_amount::text, h\.created_at\s+FROM cli_team_budget_holds h\s+WHERE h\.hold_ref = \$1\s+FOR UPDATE OF h`).
		WithArgs(holdRef).
		WillReturnRows(sqlmock.NewRows([]string{"member_user_id", "status", "held_amount", "created_at"}).
			AddRow(memberID, "held", "0.50", oldTime))
	mock.ExpectQuery(`EXISTS\(SELECT 1 FROM usage_billing_dedup WHERE request_id = \$1.*OR EXISTS\(SELECT 1 FROM usage_billing_dedup_archive`).
		WithArgs(op, int64(0)).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectQuery(`SELECT status FROM cli_idempotency_keys`).
		WithArgs(memberID, op).
		WillReturnRows(sqlmock.NewRows([]string{"status"}).AddRow("pending_reconcile"))
	mock.ExpectQuery(`SELECT h\.status, h\.team_id, t\.principal_user_id, h\.member_user_id, h\.daily_key, h\.monthly_key, h\.held_amount\s+FROM cli_team_budget_holds h\s+JOIN teams t ON t\.id = h\.team_id`).
		WithArgs(holdRef).
		WillReturnRows(sqlmock.NewRows([]string{"status", "team_id", "principal_user_id", "member_user_id", "daily_key", "monthly_key", "held_amount"}).
			AddRow("held", teamID, principalID, memberID, "2026-12-17", "2026-12", "0.50"))
	mock.ExpectQuery(`UPDATE users\s+SET frozen_balance = COALESCE\(frozen_balance, 0\) - \$1`).
		WithArgs(sqlmock.AnyArg(), principalID).
		WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen_balance"}).AddRow(100.0, 0.0))
	mock.ExpectExec(`UPDATE cli_team_budget_holds\s+SET status = 'released'`).
		WithArgs(holdRef).
		WillReturnResult(sqlmock.NewResult(0, 1))
	for i := 0; i < 4; i++ {
		mock.ExpectExec(`INSERT INTO team_budget_counters`).
			WillReturnResult(sqlmock.NewResult(0, 1))
	}
	mock.ExpectExec(`UPDATE cli_idempotency_keys\s+SET status = \$3,\s+resource_id = COALESCE\(resource_id, ''\),\s+response_status = \$4,\s+response_body = \$5::jsonb`).
		WithArgs(memberID, op, "failed", 422, sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	res, err := repo.ReleaseUserFrozenHold(context.Background(), principalID, service.ReleaseFrozenHoldInput{
		Source:   service.FrozenHoldSourceCLITeamSync,
		RecordID: holdRef,
		Action:   service.FrozenHoldActionReleaseToBalance,
		Reason:   "upstream confirmed failed",
	})
	require.NoError(t, err)
	require.InDelta(t, 0.5, res.Amount, 1e-8)
	require.InDelta(t, 100.0, res.Balance, 1e-8)
	require.InDelta(t, 0.0, res.FrozenBalance, 1e-8)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestMediaActivityRepository_ReconcileBilledPendingVoices_RecoversActiveAndArchivedTeams(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := &mediaActivityRepository{db: db}
	mock.ExpectQuery(`FROM user_custom_voices v\s+WHERE v\.status = 'pending_reconcile'[\s\S]*usage_billing_dedup_archive`).
		WithArgs(sqlmock.AnyArg(), 20).
		WillReturnRows(sqlmock.NewRows([]string{"id", "public_id", "user_id", "actor_id", "team_id", "api_key_id", "enrollment_operation_id", "upstream_voice_id", "preferred_name", "target_model"}).
			AddRow(int64(101), "cv_billed_active", int64(900), int64(42), int64(7), int64(501), "op-v-active", "dash-v-1", "主播A", "qwen3-tts").
			AddRow(int64(102), "cv_billed_archived", int64(901), int64(43), int64(8), int64(502), "op-v-arch", "dash-v-2", "主播B", "qwen3-tts"))

	// 1. Active team (archive or hot billing proof matching api_key_id): recovered to 'ready' + idempotency receipt completed (201)
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT status, deleted_at FROM teams WHERE id = \$1 FOR NO KEY UPDATE`).
		WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"status", "deleted_at"}).AddRow("active", nil))
	mock.ExpectQuery(`EXISTS\(SELECT 1 FROM usage_billing_dedup WHERE request_id = \$1.*usage_billing_dedup_archive`).
		WithArgs("op-v-active", int64(501)).
		WillReturnRows(sqlmock.NewRows([]string{"still_billed", "has_active_hold"}).AddRow(true, false))
	mock.ExpectExec(`UPDATE user_custom_voices\s+SET status = \$2`).
		WithArgs(int64(101), "ready", false).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`UPDATE cli_idempotency_keys\s+SET status = 'completed'`).
		WithArgs(int64(42), "op-v-active", "cv_billed_active", 201, sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	// 2. Archived team: recovered to 'disabled_locally' (queued for Reaper) + idempotency receipt completed (200)
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT status, deleted_at FROM teams WHERE id = \$1 FOR NO KEY UPDATE`).
		WithArgs(int64(8)).
		WillReturnRows(sqlmock.NewRows([]string{"status", "deleted_at"}).AddRow("archived", nil))
	mock.ExpectQuery(`EXISTS\(SELECT 1 FROM usage_billing_dedup WHERE request_id = \$1.*usage_billing_dedup_archive`).
		WithArgs("op-v-arch", int64(502)).
		WillReturnRows(sqlmock.NewRows([]string{"still_billed", "has_active_hold"}).AddRow(true, false))
	mock.ExpectExec(`UPDATE user_custom_voices\s+SET status = \$2`).
		WithArgs(int64(102), "disabled_locally", true).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`UPDATE cli_idempotency_keys\s+SET status = 'completed'`).
		WithArgs(int64(43), "op-v-arch", "cv_billed_archived", 200, sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	recovered, err := repo.reconcileBilledPendingVoices(context.Background(), 2*time.Minute, 20)
	require.NoError(t, err)
	require.Equal(t, 2, recovered)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestUserRepository_ReleaseUserFrozenHold_CLITeamSyncStateActionMatrixAndArchiveProof(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := &userRepository{sql: db}
	principalID := int64(900)
	teamID := int64(7)
	memberID := int64(42)
	oldTime := time.Now().Add(-30 * time.Minute)

	// Case 1 (P1-C): Explicitly failed TTS operation MUST reject ConfirmCaptured with 409 FROZEN_HOLD_ALREADY_FAILED.
	failOp := "op-tts-explicit-failed"
	failRef := "tts:" + failOp
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT h\.team_id, t\.principal_user_id\s+FROM cli_team_budget_holds h\s+JOIN teams t ON t\.id = h\.team_id`).
		WithArgs(failRef).
		WillReturnRows(sqlmock.NewRows([]string{"team_id", "principal_user_id"}).AddRow(teamID, principalID))
	mock.ExpectQuery(`SELECT h\.member_user_id, h\.status, h\.held_amount::text, h\.created_at\s+FROM cli_team_budget_holds h\s+WHERE h\.hold_ref = \$1\s+FOR UPDATE OF h`).
		WithArgs(failRef).
		WillReturnRows(sqlmock.NewRows([]string{"member_user_id", "status", "held_amount", "created_at"}).
			AddRow(memberID, "held", "0.50", oldTime))
	mock.ExpectQuery(`EXISTS\(SELECT 1 FROM usage_billing_dedup WHERE request_id = \$1.*usage_billing_dedup_archive`).
		WithArgs(failOp, int64(0)).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectQuery(`SELECT status FROM cli_idempotency_keys`).
		WithArgs(memberID, failOp).
		WillReturnRows(sqlmock.NewRows([]string{"status"}).AddRow("failed"))
	mock.ExpectRollback()

	_, err = repo.ReleaseUserFrozenHold(context.Background(), principalID, service.ReleaseFrozenHoldInput{
		Source:   service.FrozenHoldSourceCLITeamSync,
		RecordID: failRef,
		Action:   service.FrozenHoldActionConfirmCaptured,
		Reason:   "must be blocked on explicitly failed op",
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "明确失败")

	// Case 2 (P1-C + P1-D): Already-billed (e.g. via archive table) voice enrollment in pending_reconcile with residual hold:
	// ReleaseToBalance MUST release residual hold, restore active-team voice to 'ready' (NOT disabled_locally!),
	// keep grant unrefunded, and mark idempotency receipt completed (201).
	vOp := "op-voice-billed-archive"
	vRef := "voice:" + vOp
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT h\.team_id, t\.principal_user_id\s+FROM cli_team_budget_holds h\s+JOIN teams t ON t\.id = h\.team_id`).
		WithArgs(vRef).
		WillReturnRows(sqlmock.NewRows([]string{"team_id", "principal_user_id"}).AddRow(teamID, principalID))
	mock.ExpectQuery(`SELECT status, deleted_at FROM teams WHERE id = \$1 FOR NO KEY UPDATE`).
		WithArgs(teamID).
		WillReturnRows(sqlmock.NewRows([]string{"status", "deleted_at"}).AddRow("active", nil))
	mock.ExpectQuery(`SELECT id, COALESCE\(public_id, ''\), status, COALESCE\(upstream_voice_id, ''\), team_voice_grant_id, COALESCE\(api_key_id, 0\)`).
		WithArgs(vOp).
		WillReturnRows(sqlmock.NewRows([]string{"id", "public_id", "status", "upstream_voice_id", "team_voice_grant_id", "api_key_id"}).
			AddRow(int64(77), "cv_paid_77", "pending_reconcile", "dash-paid-77", int64(88), int64(501)))
	mock.ExpectQuery(`SELECT h\.member_user_id, h\.status, h\.held_amount::text, h\.created_at\s+FROM cli_team_budget_holds h\s+WHERE h\.hold_ref = \$1\s+FOR UPDATE OF h`).
		WithArgs(vRef).
		WillReturnRows(sqlmock.NewRows([]string{"member_user_id", "status", "held_amount", "created_at"}).
			AddRow(memberID, "held", "7.00", oldTime))
	mock.ExpectQuery(`EXISTS\(SELECT 1 FROM usage_billing_dedup WHERE request_id = \$1.*usage_billing_dedup_archive`).
		WithArgs(vOp, int64(501)).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectQuery(`SELECT h\.status, h\.team_id, t\.principal_user_id, h\.member_user_id, h\.daily_key, h\.monthly_key, h\.held_amount\s+FROM cli_team_budget_holds h\s+JOIN teams t ON t\.id = h\.team_id`).
		WithArgs(vRef).
		WillReturnRows(sqlmock.NewRows([]string{"status", "team_id", "principal_user_id", "member_user_id", "daily_key", "monthly_key", "held_amount"}).
			AddRow("held", teamID, principalID, memberID, "2026-12-17", "2026-12", "7.00"))
	mock.ExpectQuery(`UPDATE users\s+SET frozen_balance = COALESCE\(frozen_balance, 0\) - \$1`).
		WithArgs(sqlmock.AnyArg(), principalID).
		WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen_balance"}).AddRow(100.0, 0.0))
	mock.ExpectExec(`UPDATE cli_team_budget_holds\s+SET status = 'released'`).
		WithArgs(vRef).
		WillReturnResult(sqlmock.NewResult(0, 1))
	for i := 0; i < 4; i++ {
		mock.ExpectExec(`INSERT INTO team_budget_counters`).WillReturnResult(sqlmock.NewResult(0, 1))
	}
	// Crucial assertion: voice transitions to 'ready' (markDeleted=false), NEVER 'disabled_locally'!
	mock.ExpectExec(`UPDATE user_custom_voices\s+SET status = \$2`).
		WithArgs(int64(77), "ready", false).
		WillReturnResult(sqlmock.NewResult(0, 1))
	// Crucial assertion: NO team_voice_quota_requests refund query, and idempotency receipt is 'completed' (201)!
	mock.ExpectExec(`UPDATE cli_idempotency_keys\s+SET status = \$3,\s+resource_id = CASE`).
		WithArgs(memberID, vOp, "completed", "cv_paid_77", 201, sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	res, err := repo.ReleaseUserFrozenHold(context.Background(), principalID, service.ReleaseFrozenHoldInput{
		Source:   service.FrozenHoldSourceCLITeamSync,
		RecordID: vRef,
		Action:   service.FrozenHoldActionReleaseToBalance,
		Reason:   "clean residual hold for already billed voice",
	})
	require.NoError(t, err)
	require.InDelta(t, 7.0, res.Amount, 1e-8)

	// Case 3 (P1-C + P2-02): Already-billed TTS with residual hold -> ReleaseToBalance MUST mark receipt completed/200 (NOT failed/422).
	tOp := "op-tts-billed-archive"
	tRef := "tts:" + tOp
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT h\.team_id, t\.principal_user_id\s+FROM cli_team_budget_holds h\s+JOIN teams t ON t\.id = h\.team_id`).
		WithArgs(tRef).
		WillReturnRows(sqlmock.NewRows([]string{"team_id", "principal_user_id"}).AddRow(teamID, principalID))
	mock.ExpectQuery(`SELECT h\.member_user_id, h\.status, h\.held_amount::text, h\.created_at\s+FROM cli_team_budget_holds h\s+WHERE h\.hold_ref = \$1\s+FOR UPDATE OF h`).
		WithArgs(tRef).
		WillReturnRows(sqlmock.NewRows([]string{"member_user_id", "status", "held_amount", "created_at"}).
			AddRow(memberID, "held", "0.50", oldTime))
	mock.ExpectQuery(`EXISTS\(SELECT 1 FROM usage_billing_dedup WHERE request_id = \$1.*usage_billing_dedup_archive`).
		WithArgs(tOp, int64(0)).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectQuery(`SELECT status FROM cli_idempotency_keys`).
		WithArgs(memberID, tOp).
		WillReturnRows(sqlmock.NewRows([]string{"status"}).AddRow("pending_reconcile"))
	mock.ExpectQuery(`SELECT h\.status, h\.team_id, t\.principal_user_id, h\.member_user_id, h\.daily_key, h\.monthly_key, h\.held_amount\s+FROM cli_team_budget_holds h\s+JOIN teams t ON t\.id = h\.team_id`).
		WithArgs(tRef).
		WillReturnRows(sqlmock.NewRows([]string{"status", "team_id", "principal_user_id", "member_user_id", "daily_key", "monthly_key", "held_amount"}).
			AddRow("held", teamID, principalID, memberID, "2026-12-17", "2026-12", "0.50"))
	mock.ExpectQuery(`UPDATE users\s+SET frozen_balance = COALESCE\(frozen_balance, 0\) - \$1`).
		WithArgs(sqlmock.AnyArg(), principalID).
		WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen_balance"}).AddRow(100.0, 0.0))
	mock.ExpectExec(`UPDATE cli_team_budget_holds\s+SET status = 'released'`).
		WithArgs(tRef).
		WillReturnResult(sqlmock.NewResult(0, 1))
	for i := 0; i < 4; i++ {
		mock.ExpectExec(`INSERT INTO team_budget_counters`).WillReturnResult(sqlmock.NewResult(0, 1))
	}
	mock.ExpectExec(`UPDATE cli_idempotency_keys\s+SET status = \$3,\s+resource_id = COALESCE\(resource_id, ''\),\s+response_status = \$4,\s+response_body = \$5::jsonb`).
		WithArgs(memberID, tOp, "completed", 200, sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	res2, err := repo.ReleaseUserFrozenHold(context.Background(), principalID, service.ReleaseFrozenHoldInput{
		Source:   service.FrozenHoldSourceCLITeamSync,
		RecordID: tRef,
		Action:   service.FrozenHoldActionReleaseToBalance,
		Reason:   "clean residual hold for already billed tts",
	})
	require.NoError(t, err)
	require.InDelta(t, 0.5, res2.Amount, 1e-8)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestMediaActivityRepository_ReconcileStaleCLITeamSyncHolds_SafeRecoveryMatrix(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := &mediaActivityRepository{db: db}
	mock.ExpectQuery(`FROM cli_team_budget_holds h\s+JOIN teams t ON t\.id = h\.team_id`).
		WithArgs(sqlmock.AnyArg(), 20).
		WillReturnRows(sqlmock.NewRows([]string{"hold_ref", "team_id", "principal_user_id", "member_user_id", "held_amount"}).
			AddRow("tts:op-failed", int64(7), int64(900), int64(42), 0.5).
			AddRow("tts:op-billed", int64(7), int64(900), int64(42), 0.5).
			AddRow("tts:op-uncertain", int64(7), int64(900), int64(42), 0.5))

	// 1. op-failed: cli_idempotency_keys='failed' + no dedup (hot or archive) -> auto-released safely!
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT status FROM cli_idempotency_keys`).
		WithArgs(int64(42), "op-failed").
		WillReturnRows(sqlmock.NewRows([]string{"status"}).AddRow("failed"))
	mock.ExpectQuery(`EXISTS\(SELECT 1 FROM usage_billing_dedup WHERE request_id = \$1.*usage_billing_dedup_archive`).
		WithArgs("op-failed", int64(0)).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectQuery(`FROM cli_team_budget_holds h\s+JOIN teams t ON t\.id = h\.team_id`).
		WithArgs("tts:op-failed").
		WillReturnRows(sqlmock.NewRows([]string{"status", "team_id", "principal_user_id", "member_user_id", "daily_key", "monthly_key", "held_amount"}).
			AddRow("held", int64(7), int64(900), int64(42), "2026-12-17", "2026-12", "0.50"))
	mock.ExpectQuery(`UPDATE users\s+SET frozen_balance = COALESCE\(frozen_balance, 0\) - \$1`).
		WithArgs(sqlmock.AnyArg(), int64(900)).
		WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen_balance"}).AddRow(100.0, 1.0))
	mock.ExpectExec(`UPDATE cli_team_budget_holds\s+SET status = 'released'`).
		WithArgs("tts:op-failed").
		WillReturnResult(sqlmock.NewResult(0, 1))
	for i := 0; i < 4; i++ {
		mock.ExpectExec(`INSERT INTO team_budget_counters`).WillReturnResult(sqlmock.NewResult(0, 1))
	}
	mock.ExpectCommit()

	// 2. op-billed: dedup (hot or archive) exists -> skipped (rolled back, never double-charged or blindly released)
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT status FROM cli_idempotency_keys`).
		WithArgs(int64(42), "op-billed").
		WillReturnRows(sqlmock.NewRows([]string{"status"}).AddRow("failed"))
	mock.ExpectQuery(`EXISTS\(SELECT 1 FROM usage_billing_dedup WHERE request_id = \$1.*usage_billing_dedup_archive`).
		WithArgs("op-billed", int64(0)).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectRollback()

	// 3. op-uncertain: pending_reconcile + no dedup -> NEVER blind-refunded (rolled back)
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT status FROM cli_idempotency_keys`).
		WithArgs(int64(42), "op-uncertain").
		WillReturnRows(sqlmock.NewRows([]string{"status"}).AddRow("pending_reconcile"))
	mock.ExpectQuery(`EXISTS\(SELECT 1 FROM usage_billing_dedup WHERE request_id = \$1.*usage_billing_dedup_archive`).
		WithArgs("op-uncertain", int64(0)).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectRollback()

	released, err := repo.reconcileStaleCLITeamSyncHolds(context.Background(), 2*time.Minute, 20)
	require.NoError(t, err)
	require.Equal(t, 1, released)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestCLITeamSyncVoice_BillingProofMatchesVoiceAPIKeyAcrossAllPaths(t *testing.T) {
	// P1-02: Same request_id exists for another api_key_id (502), while voice is bound to api_key_id 501.
	// Frozen hold listing, automatic stale-hold reconciler, and manual reconciliation transaction MUST all
	// scope hot+archive billing proof to api_key_id=501 and agree that this voice hold is NOT billed.
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	now := time.Now()
	oldTime := now.Add(-30 * time.Minute)
	op := "op-voice-key-501"
	holdRef := "voice:" + op

	// 1. Frozen hold listing (queryCLITeamSyncFrozenHoldItems) joins LATERAL voice api_key_id into BOTH dedup & archive checks.
	mock.ExpectQuery(`LEFT JOIN LATERAL[\s\S]*COALESCE\(v\.api_key_id, 0\) AS api_key_id`).
		WithArgs(int64(900)).
		WillReturnRows(sqlmock.NewRows([]string{"hold_ref", "held_amount", "created_at", "billed", "voice_status", "tts_idem_status", "voice_idem_status"}).
			AddRow(holdRef, "7.00", oldTime, false, "failed", "", "failed"))
	items, total, err := queryCLITeamSyncFrozenHoldItems(context.Background(), db, 900, now)
	require.NoError(t, err)
	require.Equal(t, "7", total.String())
	require.Len(t, items, 1)
	require.Equal(t, "failed_pending_release", items[0].State)
	require.True(t, items[0].Releasable)
	require.False(t, items[0].AllowConfirmCaptured)

	// 2. Automatic stale-hold reconciler scopes BOTH candidate SQL (via LATERAL lv.api_key_id) AND transaction check to api_key_id=501.
	mediaRepo := &mediaActivityRepository{db: db}
	mock.ExpectQuery(`LEFT JOIN LATERAL[\s\S]*COALESCE\(v\.api_key_id, 0\) AS api_key_id[\s\S]*ud\.api_key_id = lv\.api_key_id[\s\S]*uda\.api_key_id = lv\.api_key_id`).
		WithArgs(sqlmock.AnyArg(), 20).
		WillReturnRows(sqlmock.NewRows([]string{"hold_ref", "team_id", "principal_user_id", "member_user_id", "held_amount"}).
			AddRow(holdRef, int64(7), int64(900), int64(42), 7.0))
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT status, COALESCE\(api_key_id, 0\) FROM user_custom_voices WHERE enrollment_operation_id = \$1`).
		WithArgs(op).
		WillReturnRows(sqlmock.NewRows([]string{"status", "api_key_id"}).AddRow("failed", int64(501)))
	mock.ExpectQuery(`EXISTS\(SELECT 1 FROM usage_billing_dedup WHERE request_id = \$1 AND \(\$2 <= 0 OR api_key_id = \$2\)\).*usage_billing_dedup_archive`).
		WithArgs(op, int64(501)).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectQuery(`FROM cli_team_budget_holds h\s+JOIN teams t ON t\.id = h\.team_id`).
		WithArgs(holdRef).
		WillReturnRows(sqlmock.NewRows([]string{"status", "team_id", "principal_user_id", "member_user_id", "daily_key", "monthly_key", "held_amount"}).
			AddRow("held", int64(7), int64(900), int64(42), "2026-12-17", "2026-12", "7.00"))
	mock.ExpectQuery(`UPDATE users\s+SET frozen_balance = COALESCE\(frozen_balance, 0\) - \$1`).
		WithArgs("7", int64(900)).
		WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen_balance"}).AddRow(100.0, 0.0))
	mock.ExpectExec(`UPDATE cli_team_budget_holds\s+SET status = 'released'`).
		WithArgs(holdRef).
		WillReturnResult(sqlmock.NewResult(0, 1))
	for i := 0; i < 4; i++ {
		mock.ExpectExec(`INSERT INTO team_budget_counters`).WillReturnResult(sqlmock.NewResult(0, 1))
	}
	mock.ExpectCommit()

	released, err := mediaRepo.reconcileStaleCLITeamSyncHolds(context.Background(), 2*time.Minute, 20)
	require.NoError(t, err)
	require.Equal(t, 1, released)

	// 3. Manual reconciliation transaction also scopes dedup+archive check to voice api_key_id=501 (not 502) and blocks ConfirmCaptured on failed op.
	userRepo := &userRepository{sql: db}
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT h\.team_id, t\.principal_user_id\s+FROM cli_team_budget_holds h\s+JOIN teams t ON t\.id = h\.team_id`).
		WithArgs(holdRef).
		WillReturnRows(sqlmock.NewRows([]string{"team_id", "principal_user_id"}).AddRow(int64(7), int64(900)))
	mock.ExpectQuery(`SELECT status, deleted_at FROM teams WHERE id = \$1 FOR NO KEY UPDATE`).
		WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"status", "deleted_at"}).AddRow("active", nil))
	mock.ExpectQuery(`SELECT id, COALESCE\(public_id, ''\), status, COALESCE\(upstream_voice_id, ''\), team_voice_grant_id, COALESCE\(api_key_id, 0\)`).
		WithArgs(op).
		WillReturnRows(sqlmock.NewRows([]string{"id", "public_id", "status", "upstream_voice_id", "team_voice_grant_id", "api_key_id"}).
			AddRow(int64(99), "cv_fail_99", "failed", "", nil, int64(501)))
	mock.ExpectQuery(`SELECT h\.member_user_id, h\.status, h\.held_amount::text, h\.created_at\s+FROM cli_team_budget_holds h\s+WHERE h\.hold_ref = \$1\s+FOR UPDATE OF h`).
		WithArgs(holdRef).
		WillReturnRows(sqlmock.NewRows([]string{"member_user_id", "status", "held_amount", "created_at"}).
			AddRow(int64(42), "held", "7.00", oldTime))
	mock.ExpectQuery(`EXISTS\(SELECT 1 FROM usage_billing_dedup WHERE request_id = \$1 AND \(\$2 <= 0 OR api_key_id = \$2\)\).*usage_billing_dedup_archive`).
		WithArgs(op, int64(501)).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectRollback()

	_, err = userRepo.ReleaseUserFrozenHold(context.Background(), 900, service.ReleaseFrozenHoldInput{
		Source:   service.FrozenHoldSourceCLITeamSync,
		RecordID: holdRef,
		Action:   service.FrozenHoldActionConfirmCaptured,
		Reason:   "verify unbilled + failed consistency for api_key_id 501",
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "明确失败")
	require.NoError(t, mock.ExpectationsWereMet())
}
