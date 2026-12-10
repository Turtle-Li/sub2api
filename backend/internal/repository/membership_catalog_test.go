//go:build unit

package repository

import (
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

func TestMembershipCatalogPreservesScanAndCloseErrors(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	closeErr := errors.New("closing membership rows failed")
	rows := sqlmock.NewRows([]string{"revision", "level", "display_name", "required_recharge", "reference_concurrency", "benefit_note", "media_storage_quota_mb", "media_retention_days", "max_custom_voices"}).
		AddRow(1, "not-a-level", "", nil, nil, "", nil, nil, nil).CloseError(closeErr)
	mock.ExpectQuery("FROM membership_catalog_state").WillReturnRows(rows).RowsWillBeClosed()
	mock.ExpectClose()
	t.Cleanup(func() {
		require.NoError(t, db.Close())
		require.NoError(t, mock.ExpectationsWereMet())
	})

	catalog, err := readCatalog(t.Context(), db)
	require.Nil(t, catalog)
	require.ErrorContains(t, err, `name "level"`)
	require.ErrorIs(t, err, closeErr)
}
