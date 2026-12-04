package repository

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

func TestForkMigrationOrderAndChecksums(t *testing.T) {
	const index = "CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_t_a ON t(a);"
	names := []string{"006b_fixture.sql", "252_fixture.sql", "253_fixture.sql", "307_fixture.sql",
		"fork_202612041500_fixture.sql", "fork_202612041501_fixture_notx.sql"}
	fsy := fstest.MapFS{}
	ledger := sqlmock.NewRows([]string{"filename", "checksum"})
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	prepareMigrationsBootstrapExpectations(mock)
	for i, name := range names {
		stmt := fmt.Sprintf("SELECT %d;", i+1)
		notx := strings.HasSuffix(name, "_notx.sql")
		if notx {
			stmt = index
		}
		fsy[name] = &fstest.MapFile{Data: []byte("  " + stmt + "\n")}
		checksum := fmt.Sprintf("%x", sha256.Sum256([]byte(stmt)))
		ledger.AddRow(name, checksum)
		mock.ExpectQuery(`SELECT checksum FROM schema_migrations WHERE filename = \$1`).WithArgs(name).WillReturnError(sql.ErrNoRows)
		if !notx {
			mock.ExpectBegin()
		}
		mock.ExpectExec(regexp.QuoteMeta(strings.TrimSuffix(stmt, ";"))).WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectExec(`INSERT INTO schema_migrations \(filename, checksum\) VALUES \(\$1, \$2\)`).WithArgs(name, checksum).WillReturnResult(sqlmock.NewResult(0, 1))
		if !notx {
			mock.ExpectCommit()
		}
	}
	mock.ExpectExec(`SELECT pg_advisory_unlock\(\$1\)`).WithArgs(migrationsAdvisoryLockID).WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, applyMigrationsFS(t.Context(), db, fsy))
	version, description, hash, err := latestMigrationBaseline(fsy)
	require.NoError(t, err)
	require.Equal(t, "fork_202612041501_fixture_notx", version)
	require.Equal(t, version, description)
	require.Equal(t, fmt.Sprintf("%x", sha256.Sum256([]byte(index))), hash)
	_, err = validateMigrationExecutionMode(names[4], index)
	require.Error(t, err)
	notx, err := validateMigrationExecutionMode(names[5], index)
	require.NoError(t, err)
	require.True(t, notx)
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT EXISTS \(SELECT 1 FROM public.atlas_schema_revisions\)`).WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectQuery(`SELECT filename, checksum FROM public.schema_migrations`).WillReturnRows(ledger).RowsWillBeClosed()
	mock.ExpectCommit()
	require.NoError(t, verifyStandbySchema(t.Context(), db, fsy))
	require.NoError(t, mock.ExpectationsWereMet())
}
