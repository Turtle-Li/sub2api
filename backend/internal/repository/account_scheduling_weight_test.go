package repository

import (
	"context"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestSchedulerExtraSchedulingWeight(t *testing.T) {
	updates := map[string]any{service.AccountExtraSchedulingWeight: 300}
	require.Equal(t, updates, filterSchedulerExtra(updates))
	require.True(t, shouldEnqueueSchedulerOutboxForExtraUpdates(updates))
	updates[service.AccountExtraSchedulingWeight] = nil
	require.True(t, shouldEnqueueSchedulerOutboxForExtraUpdates(updates))
	require.NotContains(t, filterSchedulerExtra(updates), service.AccountExtraSchedulingWeight)
}

func TestBulkUpdateSchedulingWeight(t *testing.T) {
	for _, extra := range []map[string]any{{"other": true}, {service.AccountExtraSchedulingWeight: 300}, {service.AccountExtraSchedulingWeight: nil, "other": true}} {
		exec := &recordingSQLExecutor{result: rowsAffectedResult(2)}
		repo := newAccountRepositoryWithSQL(nil, exec, nil)
		_, err := repo.BulkUpdate(context.Background(), []int64{1, 2}, service.AccountBulkUpdate{Extra: extra})
		require.NoError(t, err)
		query := normalizeSQLWhitespace(exec.execQueries[0])
		require.Contains(t, query, "COALESCE(extra, '{}'::jsonb) || $1::jsonb")
		if v, ok := extra[service.AccountExtraSchedulingWeight]; ok && v == nil {
			require.Contains(t, query, "$1::jsonb) - 'scheduling_weight'")
		} else {
			require.NotContains(t, query, "- 'scheduling_weight'")
		}
	}
}

func TestUpdateExtraSchedulingWeightClear(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	t.Cleanup(func() { _ = client.Close() })
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE accounts SET extra = \(COALESCE\(extra, '\{\}'::jsonb\) \|\| \$1::jsonb\) - 'scheduling_weight'`).
		WithArgs(`{"scheduling_weight":null}`, int64(27)).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO scheduler_outbox").WithArgs(service.SchedulerOutboxEventAccountChanged, int64(27), nil, nil, sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()
	repo := newAccountRepositoryWithSQL(client, db, nil)
	require.NoError(t, repo.UpdateExtra(context.Background(), 27, map[string]any{service.AccountExtraSchedulingWeight: nil}))
	require.NoError(t, mock.ExpectationsWereMet())
}
