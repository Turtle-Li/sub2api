package repository

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestAccountListOrder_PinnedAlwaysFirst(t *testing.T) {
	cases := []struct {
		name       string
		params     pagination.PaginationParams
		wantSuffix string
	}{
		{
			name:       "default name asc",
			params:     pagination.PaginationParams{},
			wantSuffix: `"accounts"."name" ASC, "accounts"."id" ASC`,
		},
		{
			name:       "priority desc",
			params:     pagination.PaginationParams{SortBy: "priority", SortOrder: "desc"},
			wantSuffix: `"accounts"."priority" DESC, "accounts"."id" DESC`,
		},
		{
			name:       "last_used_at asc",
			params:     pagination.PaginationParams{SortBy: "last_used_at", SortOrder: "asc"},
			wantSuffix: `"accounts"."last_used_at" ASC, "accounts"."id" ASC`,
		},
		{
			name:       "upstream billing rate desc",
			params:     pagination.PaginationParams{SortBy: "upstream_billing_rate", SortOrder: "desc"},
			wantSuffix: `DESC NULLS LAST, "accounts"."id" DESC`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sel := entsql.Dialect(dialect.Postgres).Select("id").From(entsql.Table("accounts"))
			for _, orderFn := range accountListOrder(tc.params) {
				orderFn(sel)
			}
			query, _ := sel.Query()
			orderIdx := strings.Index(query, "ORDER BY ")
			require.NotEqual(t, -1, orderIdx, "expected ORDER BY clause in %s", query)
			orderClause := query[orderIdx+len("ORDER BY "):]

			pinnedExpr := accountPinnedSortExpression(`"accounts"."extra"`) + " ASC"
			require.True(t, strings.HasPrefix(orderClause, pinnedExpr+", "), "expected pinned ordering first, got: %s", orderClause)
			require.True(t, strings.HasSuffix(orderClause, tc.wantSuffix), "expected secondary sort %q, got: %s", tc.wantSuffix, orderClause)
		})
	}
}

func TestAccountPinnedExtraIsSchedulerNeutralAndProjected(t *testing.T) {
	require.False(t, shouldEnqueueSchedulerOutboxForExtraUpdates(map[string]any{
		service.AccountPinnedAtExtraKey: "2026-12-19T09:00:00.000000000Z",
	}))
	require.False(t, shouldEnqueueSchedulerOutboxForExtraUpdates(map[string]any{
		service.AccountPinnedAtExtraKey: nil,
	}))
	require.Contains(t, strings.Fields(panelExtraKeys), service.AccountPinnedAtExtraKey)

	cleared := applyPinnedAtClear("COALESCE(extra, '{}'::jsonb) || $1::jsonb", map[string]any{
		service.AccountPinnedAtExtraKey: nil,
	})
	require.Equal(t, "(COALESCE(extra, '{}'::jsonb) || $1::jsonb) - 'pinned_at'", cleared)

	kept := applyPinnedAtClear("COALESCE(extra, '{}'::jsonb) || $1::jsonb", map[string]any{
		service.AccountPinnedAtExtraKey: "2026-12-19T09:00:00.000000000Z",
	})
	require.Equal(t, "COALESCE(extra, '{}'::jsonb) || $1::jsonb", kept)
}

func TestAccountRepoBulkSetPinned_SQLAndNoOutbox(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	repo := newAccountRepositoryWithSQL(nil, db, nil)
	ts := "2026-12-19T09:30:00.000000000Z"

	mock.ExpectQuery(regexp.QuoteMeta("UPDATE accounts SET extra = COALESCE(extra, '{}'::jsonb) || jsonb_build_object('pinned_at', $1::text), updated_at = NOW() WHERE id = ANY($2) AND deleted_at IS NULL RETURNING id")).
		WithArgs(ts, pq.Array([]int64{10, 20})).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(int64(10)))

	updated, err := repo.BulkSetPinned(context.Background(), []int64{10, 20}, &ts)
	require.NoError(t, err)
	require.Equal(t, []int64{10}, updated)

	mock.ExpectQuery(regexp.QuoteMeta("UPDATE accounts SET extra = COALESCE(extra, '{}'::jsonb) - 'pinned_at', updated_at = NOW() WHERE id = ANY($1) AND deleted_at IS NULL RETURNING id")).
		WithArgs(pq.Array([]int64{10, 20})).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(int64(10)).AddRow(int64(20)))

	unpinned, err := repo.BulkSetPinned(context.Background(), []int64{10, 20}, nil)
	require.NoError(t, err)
	require.Equal(t, []int64{10, 20}, unpinned)

	require.NoError(t, mock.ExpectationsWereMet())
}
