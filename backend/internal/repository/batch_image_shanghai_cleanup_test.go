//go:build unit

package repository

import (
	"database/sql"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestShanghaiSlotCleanupLeaseAndGeneration(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	ctx := t.Context()
	r := &batchImageRepository{sql: db}
	task := service.ShanghaiSlotCleanup{SlotID: "slot", BatchID: "batch", CustomID: "item", ObjectKey: "object", State: "staged", Reason: "stage_failed", ExpectedSHA256: "digest", ExpectedBytes: 40}
	now := time.Now()
	lease := now.Add(45 * time.Second)
	mock.ExpectQuery(`INSERT INTO shanghai_slot_cleanup_tasks.*ON CONFLICT .*lease_until=NULL.*RETURNING updated_at`).
		WithArgs("slot", "batch", "item", "object", "staged", "digest", 40, "stage_failed").
		WillReturnRows(sqlmock.NewRows([]string{"updated_at"}).AddRow(now))
	require.NoError(t, r.PutShanghaiSlotCleanup(ctx, &task))
	require.Equal(t, now, task.UpdatedAt)
	mock.ExpectQuery(`WITH due AS .*next_retry_at.*lease_until.*staged.*10 minutes.*NOT EXISTS.*batch_image_jobs.*running.*indexing.*FOR UPDATE SKIP LOCKED.*SET lease_until=.*RETURNING`).
		WillReturnRows(sqlmock.NewRows([]string{"slot", "batch", "custom", "key", "state", "digest", "bytes", "reason", "attempts", "updated", "lease"}).
			AddRow("slot", "batch", "item", "object", "staged", "digest", 40, "stage_failed", 0, now, lease))
	got, err := r.ClaimShanghaiSlotCleanup(ctx)
	require.NoError(t, err)
	task.LeaseUntil = lease
	require.Equal(t, &task, got)
	mock.ExpectQuery(`SELECT EXISTS .*updated_at=\$2 AND t.lease_until=\$3.*batch_image_jobs`).WithArgs("slot", now, lease).
		WillReturnRows(sqlmock.NewRows([]string{"current"}).AddRow(false))
	current, err := r.ShanghaiSlotCleanupCurrent(ctx, task)
	require.NoError(t, err)
	require.False(t, current)
	task.State = "cancel_pending"
	mock.ExpectExec(`UPDATE shanghai_slot_cleanup_tasks SET state=.*attempts=attempts\+1.*lease_until=NULL.*WHERE slot_id=.*updated_at=.*lease_until IS NOT DISTINCT FROM`).
		WithArgs("slot", now, lease, task.State, "digest", 40, task.Reason, 10.0, "busy").
		WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, r.FinishShanghaiSlotCleanup(ctx, task, "busy", 10*time.Second))
	mock.ExpectExec(`DELETE FROM shanghai_slot_cleanup_tasks WHERE slot_id=.*updated_at=.*lease_until IS NOT DISTINCT FROM`).WithArgs("slot", now, lease).
		WillReturnResult(sqlmock.NewResult(0, 0))
	require.NoError(t, r.FinishShanghaiSlotCleanup(ctx, task, "", 0))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestShanghaiVideoArchiveKeysAreLeaseFenced(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	usage := &usageBillingRepository{db: db}
	cc := videoJobLedger{usage, ccVideoTable}
	dh := digitalHumanVideoLedger{usage}
	ctx := t.Context()
	rows := func(s string) *sqlmock.Rows { return sqlmock.NewRows([]string{"archive_attempt_key"}).AddRow(s) }
	mock.ExpectQuery(`UPDATE cc_video_jobs SET archive_attempt_key=.*COALESCE.*archive_lease_token=.*archive_lease_until>clock_timestamp.*RETURNING archive_attempt_key`).
		WithArgs("job", "lease", "new", "").WillReturnRows(rows("prior"))
	key, err := cc.PersistCCArchiveAttempt(ctx, "job", "lease", "", "new")
	require.NoError(t, err)
	require.Equal(t, "prior", key)
	mock.ExpectQuery(`UPDATE cc_video_jobs .*archive_attempt_key=\$4.*RETURNING`).
		WithArgs("job", "expired", "other", "prior").WillReturnError(sql.ErrNoRows)
	_, err = cc.PersistCCArchiveAttempt(ctx, "job", "expired", "prior", "other")
	require.ErrorIs(t, err, sql.ErrNoRows)
	lease := time.Now().Add(time.Minute)
	mock.ExpectQuery(`UPDATE digital_human_video_jobs SET archive_attempt_key=.*COALESCE.*state='pending' AND owner_instance=.*state='review' AND next_poll_at=\$5.*archive_attempt_key=\$4.*RETURNING`).
		WithArgs("job", service.DigitalHumanOwnerInstance, "new", "bad", lease).WillReturnRows(rows("new"))
	key, err = dh.PersistDigitalHumanArchiveAttempt(ctx, "job", lease, "bad", "new")
	require.NoError(t, err)
	require.Equal(t, "new", key)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestShanghaiVideoArchiveSameKeyCommitIsIdempotent(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	r := &mediaCloudRepository{db: db}
	m := service.VideoStudioArchiveMetadata{UserID: 1, JobID: "job", MediaObjectKey: "same", DigitalHumanReceipt: "receipt"}
	mock.ExpectExec("UPDATE video_studio_jobs .*media_object_key IS NULL").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery("SELECT EXISTS .*media_object_key=.*receipt=.*media_deleted_at IS NULL").
		WithArgs(1, "job", "same", "receipt").WillReturnRows(sqlmock.NewRows([]string{"saved"}).AddRow(true))
	saved, err := r.SaveVideoStudioArchive(t.Context(), m)
	require.NoError(t, err)
	require.True(t, saved)
	require.NoError(t, mock.ExpectationsWereMet())
}
