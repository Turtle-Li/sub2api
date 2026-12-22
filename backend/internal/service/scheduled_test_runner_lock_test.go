//go:build unit

package service

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type countingPlanRepo struct {
	ScheduledTestPlanRepository
	listDue   atomic.Int64
	onListDue func()
}

func (r *countingPlanRepo) ListDue(context.Context, time.Time) ([]*ScheduledTestPlan, error) {
	r.listDue.Add(1)
	if r.onListDue != nil {
		r.onListDue()
	}
	return nil, nil
}

func TestScheduledTestRunner_SkipsWhilePeerRuns(t *testing.T) {
	ctx := context.Background()
	cache := &fakeLeaderLockCache{}
	repo := &countingPlanRepo{}
	runner := NewScheduledTestRunnerService(repo, nil, &AccountTestService{}, nil, nil)
	runner.leaderLock = newSingletonJobLock(cache, nil, "scheduled-test-runner", 2*time.Minute)

	ok, err := cache.TryAcquireLeaderLock(ctx, runner.leaderLock.key, "peer", time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	runner.runDuePlans()
	require.Zero(t, repo.listDue.Load(), "a peer holds the lock: due plans must not be scanned")

	require.NoError(t, cache.ReleaseLeaderLock(ctx, runner.leaderLock.key, "peer"))
	repo.onListDue = func() {
		require.Contains(t, cache.heldBy(runner.leaderLock.key), runner.leaderLock.owner+":")
	}
	runner.runDuePlans()
	require.EqualValues(t, 1, repo.listDue.Load())
	require.Empty(t, cache.heldBy(runner.leaderLock.key))
}

func TestScheduledTestRunner_NoLockRunsUngated(t *testing.T) {
	repo := &countingPlanRepo{}
	runner := NewScheduledTestRunnerService(repo, nil, &AccountTestService{}, nil, nil)
	runner.runDuePlans()
	require.EqualValues(t, 1, repo.listDue.Load())
}
