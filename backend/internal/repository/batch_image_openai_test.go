package repository

import (
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestBatchImageEconomyAdmissionAndCheckpoint(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	r := &batchImageRepository{db: db, sql: db}
	id := int64(44)
	const provider = service.BatchImageProviderOpenAIBatch
	const count = `SELECT COUNT\(\*\) FROM batch_image_jobs WHERE account_id = \$1 AND provider = \$2 AND status IN \('created', 'uploading', 'submitted', 'running', 'indexing', 'settling'\)`
	mock.ExpectQuery(count).WithArgs(id, provider).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(4))
	n, err := r.CountInflightBatchImageJobsByAccountAndProvider(t.Context(), id, provider)
	require.NoError(t, err)
	require.Equal(t, 4, n)
	mock.ExpectBegin()
	mock.ExpectExec("SELECT pg_advisory_xact_lock").WithArgs(id).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(count).WithArgs(id, provider).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(5))
	mock.ExpectRollback()
	_, err = r.CreateBatchImageJob(t.Context(), service.CreateBatchImageJobParams{Provider: provider, AccountID: &id, MaxInflightPerAccount: 5})
	require.ErrorIs(t, err, service.ErrBatchImageNoAccountAvailable)
	for _, affected := range []int64{1, 0} {
		mock.ExpectExec(`UPDATE batch_image_jobs SET provider_input_ref = \$2, updated_at = NOW\(\) WHERE batch_id = \$1 AND status IN \('created', 'uploading'\) AND \(provider_input_ref IS NULL OR BTRIM\(provider_input_ref\) = ''\)`).WithArgs("batch", "file-in").WillReturnResult(sqlmock.NewResult(0, affected))
		err = r.UpdateBatchImageJobProviderInputRef(t.Context(), "batch", "file-in")
		if affected == 0 {
			require.ErrorIs(t, err, service.ErrBatchImageInvalidTransition)
		} else {
			require.NoError(t, err)
		}
	}
	require.NoError(t, mock.ExpectationsWereMet())
}
