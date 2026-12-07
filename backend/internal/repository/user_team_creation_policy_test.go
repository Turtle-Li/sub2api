package repository

import (
	"database/sql"
	"regexp"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestLoadTeamCreationPoliciesBatchesAndDefaults(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	t.Cleanup(func() { _ = client.Close() })
	repo := newUserRepositoryWithSQL(client, db)
	ids := []int64{41, 42}
	users := map[int64]*service.User{41: {ID: 41}, 42: {ID: 42}}
	const query = `SELECT user_id,billing_mode FROM user_team_creation_policies WHERE user_id=ANY($1::bigint[])`
	pattern := regexp.QuoteMeta(query)
	mock.ExpectQuery(pattern).WithArgs("{41,42}").WillReturnRows(sqlmock.NewRows([]string{"user_id", "billing_mode"}).AddRow(41, service.TeamBillingSeat))
	require.NoError(t, repo.loadTeamCreationPolicies(t.Context(), ids, users))
	require.Equal(t, service.TeamBillingSeat, users[41].TeamCreationBillingMode)
	require.Equal(t, service.TeamBillingBalance, users[42].TeamCreationBillingMode)

	mock.ExpectQuery(pattern).WithArgs("{41,42}").WillReturnError(&pq.Error{Code: "42P01"})
	require.NoError(t, repo.loadTeamCreationPolicies(t.Context(), ids, users))
	require.Equal(t, service.TeamBillingBalance, users[41].TeamCreationBillingMode)
	mock.ExpectQuery(pattern).WithArgs("{41,42}").WillReturnError(sql.ErrConnDone)
	require.ErrorIs(t, repo.loadTeamCreationPolicies(t.Context(), ids, users), sql.ErrConnDone)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestLoadTeamCreationPoliciesDefaultsOnLegacySQLite(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.SQLite, db)))
	t.Cleanup(func() { _ = client.Close() })
	user := &service.User{ID: 41}
	require.NoError(t, newUserRepositoryWithSQL(client, db).loadTeamCreationPolicies(t.Context(), []int64{user.ID}, map[int64]*service.User{user.ID: user}))
	require.Equal(t, service.TeamBillingBalance, user.TeamCreationBillingMode)
	require.NoError(t, mock.ExpectationsWereMet())
}
