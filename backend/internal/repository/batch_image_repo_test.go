package repository

import (
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

func TestBatchImageRepositoryFailStaleUnsubmittedOnlyAppliedAfterCommit(t *testing.T) {
	eventErr := errors.New("event insert failed")
	commitErr := errors.New("commit failed")
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"event error rolls back", eventErr},
		{"commit error", commitErr},
		{"committed", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			t.Cleanup(func() { _ = db.Close() })
			repo := &batchImageRepository{db: db, sql: db}
			const batchID = "imgbatch_stale"
			mock.ExpectBegin()
			mock.ExpectExec(`UPDATE batch_image_jobs SET status = 'failed'`).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectExec(`UPDATE batch_image_items SET status = 'failed'`).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectExec(`UPDATE batch_image_jobs SET success_count`).WillReturnResult(sqlmock.NewResult(0, 1))
			event := mock.ExpectExec(`INSERT INTO batch_image_events`).
				WithArgs(batchID, "billing_hold_recovery_failed_unsubmitted", sqlmock.AnyArg())
			if tc.err == eventErr {
				event.WillReturnError(eventErr)
				mock.ExpectRollback()
			} else {
				event.WillReturnResult(sqlmock.NewResult(1, 1))
				mock.ExpectCommit().WillReturnError(tc.err)
			}

			applied, err := repo.FailStaleUnsubmittedBatchImageJob(t.Context(), batchID, time.Now(), "SUBMIT_STALE_BEFORE_PROVIDER", "stale")
			require.ErrorIs(t, err, tc.err)
			require.Equal(t, tc.err == nil, applied)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
