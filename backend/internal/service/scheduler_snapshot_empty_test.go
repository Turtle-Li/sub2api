//go:build unit

package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type confirmedEmptyBatchCache struct {
	*batchSnapshotCache
	confirmed map[SchedulerBucket]string
}

func (c *confirmedEmptyBatchCache) CaptureBucketWriteGuard(ctx context.Context, b SchedulerBucket) (SchedulerBucketWriteToken, string, error) {
	token, err := c.CaptureBucketWriteToken(ctx, b)
	return token, b.String(), err
}

func (c *confirmedEmptyBatchCache) ReopenBucketWithGuard(ctx context.Context, b SchedulerBucket) (SchedulerBucketWriteToken, string, error) {
	return c.CaptureBucketWriteGuard(ctx, b)
}

func (c *confirmedEmptyBatchCache) SetConfirmedEmptySnapshot(ctx context.Context, b SchedulerBucket, token SchedulerBucketWriteToken, guard string) error {
	c.confirmed[b] = guard
	return c.SetSnapshot(ctx, b, token, nil)
}

func TestSchedulerSnapshotEmptyRebuildRequiresSuccessfulDBQuery(t *testing.T) {
	ctx := context.Background()
	single := SchedulerBucket{GroupID: 301, Platform: PlatformOpenAI, Mode: SchedulerModeSingle}
	forced := single
	forced.Mode = SchedulerModeForced
	cache := &confirmedEmptyBatchCache{batchSnapshotCache: newBatchSnapshotCache(), confirmed: make(map[SchedulerBucket]string)}
	repo := newBatchAccountQueryRepo()
	key := batchAccountQueryKey{groupID: single.GroupID, platform: single.Platform}
	dbErr := errors.New("query failed")
	repo.results[key] = []batchAccountQueryResult{{err: dbErr}, {accounts: []Account{}}}
	svc := newBatchQueryTestService(cache, repo, config.RunModeStandard)
	require.ErrorIs(t, svc.rebuildBuckets(ctx, []SchedulerBucket{single}, "test"), dbErr)
	require.Empty(t, cache.confirmed)
	require.NoError(t, svc.rebuildBuckets(ctx, []SchedulerBucket{single, forced}, "test"))
	require.Equal(t, 2, repo.callCount(key))
	require.Equal(t, map[SchedulerBucket]string{single: single.String(), forced: forced.String()}, cache.confirmed)
}
