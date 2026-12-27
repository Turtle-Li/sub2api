package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type dashboardStageBudgetRepo struct {
	*dashboardAggregationRollupRepoTestStub
	stages []context.Context
}

func (r *dashboardStageBudgetRepo) CleanupAggregates(ctx context.Context, _, _ time.Time) error {
	r.stages = append(r.stages, ctx)
	return ctx.Err()
}
func (r *dashboardStageBudgetRepo) CleanupUsageLogs(ctx context.Context, _ time.Time) error {
	r.stages = append(r.stages, ctx)
	return context.DeadlineExceeded
}
func (r *dashboardStageBudgetRepo) CleanupUsageBillingDedup(ctx context.Context, _ time.Time) error {
	r.stages = append(r.stages, ctx)
	return ctx.Err()
}

func TestDashboardAggregationIndependentStageBudgets(t *testing.T) {
	repo := &dashboardStageBudgetRepo{dashboardAggregationRollupRepoTestStub: &dashboardAggregationRollupRepoTestStub{dashboardAggregationRepoTestStub: &dashboardAggregationRepoTestStub{}}}
	s := &DashboardAggregationService{repo: repo}
	s.cfg.Enabled = true
	s.cfg.Retention.UsageLogsDays = 2
	s.runScheduledAggregation()
	require.Nil(t, s.lastRetentionCleanup.Load())
	require.Len(t, repo.stages, 3)
	require.Equal(t, 1, repo.groupRollupCalls)
	seen := make(map[context.Context]bool)
	for _, ctx := range append(repo.stages, repo.aggregateCtx, repo.groupRollupCtx) {
		require.False(t, seen[ctx])
		seen[ctx] = true
		d, ok := ctx.Deadline()
		require.True(t, ok)
		if ctx != repo.aggregateCtx && ctx != repo.groupRollupCtx {
			require.LessOrEqual(t, time.Until(d), dashboardRetentionStageTimeout)
		} else {
			require.Greater(t, time.Until(d), time.Minute)
		}
		require.ErrorIs(t, ctx.Err(), context.Canceled)
	}
}
