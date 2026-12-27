package repository

import (
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

func expectMediaPartitionTx(mock sqlmock.Sqlmock) {
	mock.ExpectBegin()
	mock.ExpectExec("SET LOCAL lock_timeout = '1000ms'").WillReturnResult(sqlmock.NewResult(0, 0))
}

func TestMediaActivityMaintainPartitionsAtomicAndAdvisory(t *testing.T) {
	now := time.Date(2026, 7, 31, 0, 0, 0, 0, time.UTC)
	cutoff := now.AddDate(0, 0, -30)
	for _, dropFails := range []bool{false, true} {
		name := "commit"
		if dropFails {
			name = "rollback"
		}
		t.Run(name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer func() { _ = db.Close() }()
			for range 5 {
				expectMediaPartitionTx(mock)
				mock.ExpectExec("CREATE TABLE IF NOT EXISTS media_activity_logs_").WillReturnResult(sqlmock.NewResult(0, 0))
				mock.ExpectCommit()
			}
			mock.ExpectQuery("SELECT c.relname, n.nspname FROM pg_inherits").WillReturnRows(sqlmock.NewRows([]string{"relname", "schema"}).
				AddRow("media_activity_logs_202605", "public").
				AddRow("media_activity_logs_202606", "public"). // end == cutoff
				AddRow("media_activity_logs_202513", "public").
				AddRow("media_activity_logs_202501;DROP", "public").
				AddRow("media_activity_logs_default", "public")).RowsWillBeClosed()
			expectMediaPartitionTx(mock)
			mock.ExpectExec(`ALTER TABLE media_activity_logs DETACH PARTITION "public"\."media_activity_logs_202605"`).WillReturnResult(sqlmock.NewResult(0, 0))
			drop := mock.ExpectExec(`DROP TABLE IF EXISTS "public"\."media_activity_logs_202605"`)
			failure := errors.New("drop failed")
			if dropFails {
				drop.WillReturnError(failure)
				mock.ExpectRollback()
			} else {
				drop.WillReturnResult(sqlmock.NewResult(0, 0))
				mock.ExpectCommit()
			}
			mock.ExpectExec("DELETE FROM media_activity_hourly").WithArgs(cutoff).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectQuery("SELECT c.oid, n.nspname, c.relname").WillReturnError(errors.New("catalog unavailable"))
			mock.ExpectQuery("SELECT COUNT").WithArgs(cutoff, 5001).WillReturnError(errors.New("default unavailable"))
			err = (&mediaActivityRepository{db: db}).MaintainPartitions(t.Context(), now, 30)
			if dropFails {
				require.ErrorIs(t, err, failure)
			} else {
				require.NoError(t, err)
			}
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestMediaActivityOrphanRequiresLockedRecheck(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	cutoff := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	mock.ExpectQuery("SELECT c.oid, n.nspname, c.relname .*NOT c.relispartition .*NOT EXISTS .*pg_inherits").WillReturnRows(sqlmock.NewRows([]string{"oid", "schema", "name"}).
		AddRow(1, "public", "media_activity_logs_202604").
		AddRow(2, "public", "media_activity_logs_202605").
		AddRow(3, "public", "media_activity_logs_202606").
		AddRow(4, "public", "media_activity_logs_202401x").
		AddRow(5, "public", "media_activity_logs_202413")).RowsWillBeClosed()
	for i, table := range []string{`"public"."media_activity_logs_202604"`, `"public"."media_activity_logs_202605"`} {
		expectMediaPartitionTx(mock)
		mock.ExpectExec("LOCK TABLE ONLY " + table + " IN ACCESS EXCLUSIVE MODE").WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectQuery("SELECT EXISTS .*pg_inherits.*to_regclass.*NOT EXISTS .*created_at >=").WithArgs(i+1, table, cutoff).WillReturnRows(sqlmock.NewRows([]string{"safe"}).AddRow(i == 0))
		if i == 0 {
			mock.ExpectExec("DROP TABLE IF EXISTS " + table).WillReturnResult(sqlmock.NewResult(0, 0))
			mock.ExpectCommit()
		} else {
			mock.ExpectRollback()
		}
	}
	require.NoError(t, (&mediaActivityRepository{db: db}).pruneMediaOrphans(t.Context(), cutoff))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestMediaActivityDefaultPruningBounded(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	cutoff := time.Now().UTC()
	r := &mediaActivityRepository{db: db}
	for _, n := range []int{0, 1002, 5001} {
		mock.ExpectQuery("SELECT COUNT.*media_activity_logs_default WHERE created_at <").WithArgs(cutoff, 5001).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(n))
		for left := n; left > 0 && left > n-5000; left -= 1000 {
			expectMediaPartitionTx(mock)
			mock.ExpectExec("WITH expired AS .*media_activity_logs_default WHERE created_at < .* LIMIT .* FOR UPDATE SKIP LOCKED .*DELETE FROM media_activity_logs_default .*d.created_at=e.created_at AND d.id=e.id").
				WithArgs(cutoff, 1000).WillReturnResult(sqlmock.NewResult(0, int64(min(left, 1000))))
			mock.ExpectCommit()
		}
		require.NoError(t, r.pruneMediaDefault(t.Context(), cutoff))
	}
	require.NoError(t, mock.ExpectationsWereMet())
}
