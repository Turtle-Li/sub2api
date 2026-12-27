package repository

import (
	"context"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

func TestDashboardAggregationBoundedRetention(t *testing.T) {
	for _, table := range []string{"usage_logs", "usage_billing_dedup"} {
		t.Run(table, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer func() { _ = db.Close() }()
			repo := &dashboardAggregationRepository{sql: db}
			cleanup := repo.cleanupUsageLogsBatches
			if table == "usage_billing_dedup" {
				cleanup = repo.CleanupUsageBillingDedup
			}
			now := time.Now().UTC()
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			require.ErrorIs(t, cleanup(ctx, now), context.Canceled)
			for range dashboardCleanupMaxBatches {
				mock.ExpectExec("DELETE FROM "+table).WithArgs(now, 1500).WillReturnResult(sqlmock.NewResult(0, 1500))
			}
			require.ErrorIs(t, cleanup(t.Context(), now), errDashboardCleanupIncomplete)
			mock.ExpectExec("DELETE FROM "+table).WithArgs(now, 1500).WillReturnResult(sqlmock.NewResult(0, 2))
			require.NoError(t, cleanup(t.Context(), now))
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
