package repository

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"testing/fstest"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

func TestOpenAIStandbySchema(t *testing.T) {
	files := fstest.MapFS{"001.sql": {Data: []byte("  SELECT 1;\n")}, "002.sql": {Data: []byte(" \n ")}}
	sum := fmt.Sprintf("%x", sha256.Sum256([]byte("SELECT 1;")))
	openDB := func(t *testing.T) (*sql.DB, sqlmock.Sqlmock) {
		t.Helper()
		db, m, err := sqlmock.New()
		require.NoError(t, err)
		t.Cleanup(func() {
			m.ExpectClose()
			require.NoError(t, db.Close())
			require.NoError(t, m.ExpectationsWereMet())
		})
		return db, m
	}
	for _, tc := range []struct {
		name  string
		atlas bool
		rows  [][2]string
		ok    bool
	}{
		{"exact", true, [][2]string{{"001.sql", sum}}, true},
		{"missing baseline", false, nil, false},
		{"unapplied", true, nil, false},
		{"newer db", true, [][2]string{{"001.sql", sum}, {"003.sql", sum}}, false},
		{"duplicate", true, [][2]string{{"001.sql", sum}, {"001.sql", sum}}, false},
		{"mismatch", true, [][2]string{{"001.sql", ""}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, m := openDB(t)
			m.ExpectBegin()
			m.ExpectQuery(`SELECT EXISTS \(SELECT 1 FROM public.atlas_schema_revisions\)`).WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(tc.atlas))
			if tc.atlas {
				r := sqlmock.NewRows([]string{"filename", "checksum"})
				for _, row := range tc.rows {
					r.AddRow(row[0], row[1])
				}
				m.ExpectQuery(`SELECT filename, checksum FROM public.schema_migrations`).WillReturnRows(r).RowsWillBeClosed()
			}
			if tc.ok {
				m.ExpectCommit()
			} else {
				m.ExpectRollback()
			}
			err := prepareRuntimeSchema(t.Context(), db, files, true)
			if tc.ok {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		})
	}
	t.Run("early manifest rejection retains cursor close error", func(t *testing.T) {
		db, m := openDB(t)
		closeErr := errors.New("fixture: close shared migration cursor")
		m.ExpectBegin()
		m.ExpectQuery(`SELECT EXISTS \(SELECT 1 FROM public.atlas_schema_revisions\)`).WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
		m.ExpectQuery(`SELECT filename, checksum FROM public.schema_migrations`).WillReturnRows(
			sqlmock.NewRows([]string{"filename", "checksum"}).AddRow("unrecognised.sql", sum).CloseError(closeErr),
		).RowsWillBeClosed()
		m.ExpectRollback()
		err := prepareRuntimeSchema(t.Context(), db, files, true)
		require.ErrorContains(t, err, "not in exact release manifest")
		require.ErrorIs(t, err, closeErr)
	})
	t.Run("primary still owns migrations", func(t *testing.T) {
		db, m := openDB(t)
		locked := errors.New("fixture: primary migration lock")
		m.ExpectQuery(`SELECT pg_try_advisory_lock`).WithArgs(migrationsAdvisoryLockID).WillReturnError(locked)
		require.ErrorIs(t, prepareRuntimeSchema(t.Context(), db, files, false), locked)
	})
}
