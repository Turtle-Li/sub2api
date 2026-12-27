package repository

import (
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestUserRepoAdminBalanceTxPostgres(t *testing.T) {
	for _, principal := range []bool{false, true} {
		t.Run(map[bool]string{false: "lock before set", true: "protect principal with ordinary email"}[principal], func(t *testing.T) {
			repo, mock := newRedeemAdjustmentRepoMock(t)
			ctx := t.Context()
			mock.ExpectBegin()
			mock.ExpectQuery(`SELECT .*"email".*FROM "users".*"deleted_at" IS NULL.*FOR UPDATE`).
				WillReturnRows(sqlmock.NewRows([]string{"id", "email"}).AddRow(7, "member@example.test"))
			mock.ExpectQuery(`SELECT EXISTS .*FROM team_principals WHERE user_id=ANY`).
				WithArgs("{7}").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(principal))
			if principal {
				mock.ExpectRollback()
				_, err := repo.BeginAdminBalanceTx(ctx, 7)
				require.ErrorIs(t, err, service.ErrTeamPrincipalProtected)
			} else {
				store, err := repo.BeginAdminBalanceTx(ctx, 7)
				require.NoError(t, err)
				mock.ExpectQuery(`UPDATE users AS u .*deleted_at IS NULL.*RETURNING prev.balance, u.balance`).
					WithArgs(12.5, int64(7)).
					WillReturnRows(sqlmock.NewRows([]string{"old", "balance"}).AddRow(10, 12.5))
				change, err := store.Users.SetBalance(ctx, 7, 12.5)
				require.NoError(t, err)
				require.Equal(t, service.BalanceChange{Old: 10, New: 12.5}, change)
				mock.ExpectCommit()
				require.NoError(t, store.Tx.Commit())
			}
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
