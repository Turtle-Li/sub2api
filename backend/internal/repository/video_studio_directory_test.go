package repository

import (
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

func TestVideoCatalogueReadPreservesDecodeAndCursorErrors(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() {
		mock.ExpectClose()
		require.NoError(t, db.Close())
		require.NoError(t, mock.ExpectationsWereMet())
	})
	closeErr := errors.New("cursor cleanup failed")
	rows := sqlmock.NewRows([]string{"group_id", "revision", "card", "restricted", "allowed", "rate"}).
		AddRow(1, 1, `{"id":2}`, false, true, nil).CloseError(closeErr)
	mock.ExpectQuery(`SELECT d.group_id`).WillReturnRows(rows).RowsWillBeClosed()
	result, err := newAPIKeyRepositoryWithSQL(nil, db).VideoStudioCatalogueGroups(t.Context(), 1, 0, nil)
	require.ErrorContains(t, err, "card mismatch")
	require.ErrorIs(t, err, closeErr)
	require.Empty(t, result)
}
