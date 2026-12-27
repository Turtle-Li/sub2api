package repository

import (
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestCharacterCardExactHandleWithoutPaging(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	repo := NewTeamWorkspaceRepository(db, nil, nil)
	mock.ExpectQuery(`FROM digital_asset_shares das .*das.revoked_at IS NULL .*da.asset_type = 'character_card' AND LOWER\(COALESCE\(da.spec->>'handle', ''\)\) = LOWER\(\$2\).*da.id DESC$`).WithArgs(11, "a_%").WillReturnRows(sqlmock.NewRows(make([]string, 25)))
	rows, err := repo.FindCharacterCardsByHandle(t.Context(), 11, "a_%")
	require.NoError(t, err)
	require.Empty(t, rows)
	require.NoError(t, mock.ExpectationsWereMet())
}
