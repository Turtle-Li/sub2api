package repository

import (
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAcquireBGMPollReturnsHoldAmountAndCurrency(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	r := &canvasAudioAssetRepository{db: db}
	deadline := time.Now().UTC().Add(10 * time.Minute)
	rows := sqlmock.NewRows([]string{"asset_id", "user_id", "account_id", "hold_amount", "currency", "state", "deadline_at"}).
		AddRow("30720a30-c584-452b-8ed2-e7106c003ec9", int64(89), int64(266), 0.42, "CNY", "processing", deadline)

	mock.ExpectQuery(`UPDATE canvas_bgm_jobs SET poll_after=NOW\(\)\+INTERVAL '2 minutes',poll_token=\$2.*RETURNING asset_id::text,user_id,COALESCE\(account_id,0\),COALESCE\(hold_amount,0\)::double precision,COALESCE\(currency,''\),state,deadline_at`).
		WithArgs("30720a30-c584-452b-8ed2-e7106c003ec9", "lease-token").
		WillReturnRows(rows)

	job, err := r.AcquireBGMPoll(t.Context(), "30720a30-c584-452b-8ed2-e7106c003ec9", "lease-token")
	require.NoError(t, err)
	require.NotNil(t, job)
	require.Equal(t, int64(89), job.UserID)
	require.Equal(t, int64(266), job.AccountID)
	require.InDelta(t, 0.42, job.HoldAmount, 1e-9)
	require.Equal(t, "CNY", job.Currency)
	require.Equal(t, "processing", job.State)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestHydrateMissingMediaSpecsBackfillsBGMBilling(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	mock.ExpectBegin()
	tx, err := db.BeginTx(t.Context(), nil)
	require.NoError(t, err)

	completedID := "30720a30-c584-452b-8ed2-e7106c003ec9"
	failedID := "0d703023-2b48-4ae9-a5e3-55208c5c2002"
	otherUserID := "4bf33334-b171-4faf-ac1e-a403d9866ae7"
	alreadyPopulatedID := "060ff0ef-534c-4092-9e80-ff18d300bcf7"
	existingAmt := 0.42

	items := []service.MediaActivityEntry{
		{
			UserID:     89,
			Operation:  service.MediaActivityOpBGM,
			ResourceID: completedID,
			Status:     service.MediaActivityStatusSucceeded,
		},
		{
			UserID:     89,
			Operation:  service.MediaActivityOpBGM,
			ResourceID: failedID,
			Status:     service.MediaActivityStatusFailed,
		},
		{
			UserID:     99, // Does not match job owner 89; must never be hydrated across tenants.
			Operation:  service.MediaActivityOpBGM,
			ResourceID: otherUserID,
			Status:     service.MediaActivityStatusSucceeded,
		},
		{
			UserID:        89,
			Operation:     service.MediaActivityOpBGM,
			ResourceID:    alreadyPopulatedID,
			Status:        service.MediaActivityStatusSucceeded,
			HoldAmount:    &existingAmt,
			ChargedAmount: &existingAmt,
			Currency:      "CNY",
		},
	}

	rows := sqlmock.NewRows([]string{"user_id", "asset_id", "state", "hold_amount", "actual_amount", "currency"}).
		AddRow(int64(89), completedID, "completed", 0.42, 0.42, "CNY").
		AddRow(int64(89), failedID, "failed", 0.42, 0.0, "CNY").
		AddRow(int64(89), otherUserID, "completed", 0.42, 0.42, "CNY")

	mock.ExpectQuery(`SELECT\s+user_id, asset_id::text, COALESCE\(state,''\),\s+COALESCE\(hold_amount, 0\)::double precision,\s+COALESCE\(actual_amount, 0\)::double precision,\s+COALESCE\(currency, ''\)\s+FROM canvas_bgm_jobs\s+WHERE asset_id = ANY\(\$1::uuid\[\]\)`).
		WillReturnRows(rows)

	r := &mediaActivityRepository{db: db}
	r.hydrateMissingMediaSpecs(t.Context(), tx, items)

	// Completed historical BGM row is hydrated with hold, charged, and currency.
	require.NotNil(t, items[0].HoldAmount)
	require.InDelta(t, 0.42, *items[0].HoldAmount, 1e-9)
	require.NotNil(t, items[0].ChargedAmount)
	require.InDelta(t, 0.42, *items[0].ChargedAmount, 1e-9)
	require.Equal(t, "CNY", items[0].Currency)

	// Failed historical BGM row gets hold=0.42, charged=0, currency=CNY.
	require.NotNil(t, items[1].HoldAmount)
	require.InDelta(t, 0.42, *items[1].HoldAmount, 1e-9)
	require.NotNil(t, items[1].ChargedAmount)
	require.InDelta(t, 0.0, *items[1].ChargedAmount, 1e-9)
	require.Equal(t, "CNY", items[1].Currency)

	// Cross-user row stays untouched.
	require.Nil(t, items[2].HoldAmount)
	require.Nil(t, items[2].ChargedAmount)
	require.Empty(t, items[2].Currency)

	// Already populated row stays unchanged and was not queried.
	require.NotNil(t, items[3].ChargedAmount)
	require.InDelta(t, 0.42, *items[3].ChargedAmount, 1e-9)

	mock.ExpectRollback()
	require.NoError(t, tx.Rollback())
	require.NoError(t, mock.ExpectationsWereMet())
}
