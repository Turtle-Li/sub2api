package repository

import (
	"context"
	"database/sql/driver"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/stretchr/testify/require"
)

func TestUsageLogRepositoryCursorQueries(t *testing.T) {
	before := time.Date(2026, 12, 28, 12, 34, 56, 123456000, time.UTC)
	for _, tc := range []struct {
		name    string
		sortBy  string
		filters UsageLogFilters
		query   string
		args    []driver.Value
	}{
		{
			name:    "default id",
			filters: UsageLogFilters{BeforeID: 42},
			query:   "WHERE id < $1 ORDER BY id DESC LIMIT $2",
			args:    []driver.Value{int64(42), 11},
		},
		{
			name:    "cursor takes precedence over exact count and user filter",
			sortBy:  "id",
			filters: UsageLogFilters{UserID: 7, BeforeID: 42, ExactTotal: true},
			query:   "WHERE user_id = $1 AND id < $2 ORDER BY id DESC LIMIT $3",
			args:    []driver.Value{int64(7), int64(42), 11},
		},
		{
			name:    "created_at uses id to break timestamp ties",
			sortBy:  "created_at",
			filters: UsageLogFilters{APIKeyID: 8, BeforeCreatedAt: &before, BeforeID: 42},
			query:   "WHERE api_key_id = $1 AND (created_at, id) < ($2, $3) ORDER BY created_at DESC, id DESC LIMIT $4",
			args:    []driver.Value{int64(8), before, int64(42), 11},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock := newSQLMock(t)
			repo := &usageLogRepository{sql: db}
			// One anchored SELECT excludes both a preceding COUNT and a trailing OFFSET.
			mock.ExpectQuery("^SELECT .* FROM usage_logs " + regexp.QuoteMeta(tc.query) + "$").
				WithArgs(tc.args...).WillReturnRows(sqlmock.NewRows([]string{"id"}))
			params := pagination.PaginationParams{Page: 1, PageSize: 10, SortBy: tc.sortBy}
			logs, page, err := repo.ListWithFilters(context.Background(), params, tc.filters)
			require.NoError(t, err)
			require.Empty(t, logs)
			require.Zero(t, page.Total)
			require.False(t, page.TotalIsLowerBound)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestUsageLogRepositoryCursorRejectsInvalidCombinations(t *testing.T) {
	ts := time.Now()
	id := UsageLogFilters{BeforeID: 42}
	pair := UsageLogFilters{BeforeID: 42, BeforeCreatedAt: &ts}
	for _, tc := range []struct {
		name    string
		params  pagination.PaginationParams
		filters UsageLogFilters
	}{
		{"page", pagination.PaginationParams{Page: 2}, id},
		{"ascending", pagination.PaginationParams{SortOrder: "ASC"}, id},
		{"model", pagination.PaginationParams{SortBy: "model"}, id},
		{"unknown sort", pagination.PaginationParams{SortBy: "missing"}, id},
		{"negative id", pagination.PaginationParams{}, UsageLogFilters{BeforeID: -1}},
		{"missing id", pagination.PaginationParams{SortBy: "created_at"}, UsageLogFilters{BeforeCreatedAt: &ts}},
		{"missing timestamp", pagination.PaginationParams{SortBy: "created_at"}, id},
		{"unexpected timestamp", pagination.PaginationParams{SortBy: "id"}, pair},
		{"default id with timestamp", pagination.PaginationParams{}, pair},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// No SQL executor: rejection must happen before any query.
			repo := &usageLogRepository{}
			_, _, err := repo.ListWithFilters(context.Background(), tc.params, tc.filters)
			require.Error(t, err)
		})
	}
}

func TestUsageLogRepositoryNumberedPaginationPreservesCountAndOffset(t *testing.T) {
	db, mock := newSQLMock(t)
	repo := &usageLogRepository{sql: db}
	params := pagination.PaginationParams{Page: 3, PageSize: 10, SortBy: "created_at"}
	for _, exact := range []bool{true, false} {
		limit := 11
		if exact {
			limit = 10
			mock.ExpectQuery("^SELECT COUNT\\(\\*\\) FROM usage_logs$").
				WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(20))
		}
		mock.ExpectQuery("^SELECT .* FROM usage_logs ORDER BY created_at DESC, id DESC LIMIT \\$1 OFFSET \\$2$").
			WithArgs(limit, 20).WillReturnRows(sqlmock.NewRows([]string{"id"}))
		_, page, err := repo.ListWithFilters(context.Background(), params, UsageLogFilters{ExactTotal: exact})
		require.NoError(t, err)
		require.Equal(t, int64(20), page.Total)
		require.Equal(t, 3, page.Page)
		require.False(t, page.TotalIsLowerBound)
	}
	require.NoError(t, mock.ExpectationsWereMet())
}
