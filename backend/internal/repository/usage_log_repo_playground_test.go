package repository

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestPlaygroundUsageQueryUsesOnlyUsageLogsAndOwner(t *testing.T) {
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	repo := &usageLogRepository{sql: db}
	cols, _, _ := strings.Cut(strings.TrimPrefix(playgroundUsageQuery, "SELECT "), "FROM usage_logs")
	for _, secret := range []string{"account_id", "api_keys", "accounts", "JOIN", "ip_address", "user_agent", "session_id"} {
		require.NotContains(t, playgroundUsageQuery, secret)
	}
	require.Contains(t, playgroundUsageQuery, "WHERE user_id = $1 AND request_id = ANY($2) ORDER BY id DESC LIMIT 1")
	columns := strings.Split(cols, ",")
	for i := range columns {
		columns[i] = strings.TrimSpace(columns[i])
	}
	const reqID = "client:550e8400-e29b-41d4-a716-446655440000"
	ids := []string{reqID, "resp_other"}
	wantArray := `{"` + reqID + `","resp_other"}`
	now := time.Now().UTC()
	mock.ExpectQuery(playgroundUsageQuery).WithArgs(int64(7), wantArray).WillReturnRows(sqlmock.NewRows(columns).AddRow(
		reqID, "settled-model", "requested-model", nil, "response-model", 8, 9, 10,
		100, 20, 10, 99, 10, 0, .02, .01, .001, .01, .041, .021, .5, "USD", 0, "token", false, true, 320, 420, now,
	)).RowsWillBeClosed()
	row, err := repo.GetUserUsageByRequestIDs(context.Background(), 7, ids)
	require.NoError(t, err)
	require.Equal(t, int64(7), row.UserID)
	require.Equal(t, reqID, row.RequestID)
	require.Equal(t, 99, row.CacheReadTokens)
	require.Equal(t, "requested-model", row.RequestedModel)
	require.Equal(t, "response-model", *row.UpstreamResponseModel)
	require.Nil(t, row.APIKey)
	require.Nil(t, row.Account)
	mock.ExpectQuery(playgroundUsageQuery).WithArgs(int64(8), wantArray).WillReturnRows(sqlmock.NewRows(columns)).RowsWillBeClosed()
	row, err = repo.GetUserUsageByRequestIDs(context.Background(), 8, ids)
	require.ErrorIs(t, err, service.ErrUsageLogNotFound)
	require.Nil(t, row)
	require.NoError(t, mock.ExpectationsWereMet())
}
