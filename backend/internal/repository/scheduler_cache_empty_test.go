package repository

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func emptySnapshotTestCache(t *testing.T) (*schedulerCache, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	cache, ok := newSchedulerCacheWithChunkSizes(client, 8, 1).(*schedulerCache)
	require.True(t, ok)
	return cache, mr
}

func TestSchedulerStagedMembersExpireAndActivationPersists(t *testing.T) {
	ctx := context.Background()
	cache, mr := emptySnapshotTestCache(t)
	b := service.SchedulerBucket{GroupID: 5, Platform: service.PlatformOpenAI, Mode: service.SchedulerModeSingle}
	token, err := cache.CaptureBucketWriteToken(ctx, b)
	require.NoError(t, err)
	stage := func() string {
		v, err := cache.allocateSnapshotVersion(ctx, b, token)
		require.NoError(t, err)
		require.NoError(t, cache.writeSnapshotAccountIDs(ctx, b, v, []int64{4, 8, 2}))
		require.Equal(t, 10*time.Minute, mr.TTL(schedulerSnapshotKey(b, v)))
		return v
	}
	orphan := stage()
	active := stage()
	require.NoError(t, cache.activateSnapshotVersion(ctx, b, token, active))
	key := schedulerSnapshotKey(b, active)
	require.Zero(t, mr.TTL(key))
	mr.FastForward(11 * time.Minute)
	require.False(t, mr.Exists(schedulerSnapshotKey(b, orphan)))
	require.True(t, mr.Exists(key))
	require.NoError(t, cache.activateSnapshotVersion(ctx, b, token, stage()))
	require.Equal(t, time.Duration(snapshotGraceTTLSeconds)*time.Second, mr.TTL(key))
}

type emptyPoolRepo struct {
	service.AccountRepository
	reads    atomic.Int32
	accounts []service.Account
}

func (r *emptyPoolRepo) ListModelAvailabilityCandidates(context.Context, *int64, []string, bool) ([]service.Account, error) {
	r.reads.Add(1)
	return r.accounts, nil
}

func TestSchedulerConfirmedEmptyAvoidsDBAndHonorsChanges(t *testing.T) {
	ctx := context.Background()
	cache, mr := emptySnapshotTestCache(t)
	repo := &emptyPoolRepo{}
	cfg := &config.Config{RunMode: config.RunModeStandard}
	cfg.Gateway.Scheduling.DbFallbackEnabled = true
	svc := service.NewSchedulerSnapshotService(cache, nil, repo, nil, cfg)
	b := service.SchedulerBucket{GroupID: 6, Platform: service.PlatformOpenAI, Mode: service.SchedulerModeSingle}
	read := func(n int, wantReads int32) {
		t.Helper()
		accounts, _, err := svc.ListSchedulableAccounts(ctx, &b.GroupID, b.Platform, false)
		require.NoError(t, err)
		require.Len(t, accounts, n)
		require.Equal(t, wantReads, repo.reads.Load())
	}
	read(0, 1)
	read(0, 1)
	require.NotNil(t, cache.lookupSnapshotEntry(b.String()))
	other := NewSchedulerCache(cache.rdb)
	got, hit, err := other.GetSnapshot(ctx, b)
	require.NoError(t, err)
	require.True(t, hit)
	require.Empty(t, got)
	mr.FastForward(21 * time.Second)
	read(0, 2)
	read(0, 2)
	repo.accounts = []service.Account{{ID: 11, Platform: b.Platform, GroupIDs: []int64{b.GroupID}, Status: service.StatusActive, Schedulable: true}}
	require.NoError(t, other.SetAccount(ctx, &repo.accounts[0]))
	read(1, 3)
	read(1, 3)
}

func TestSchedulerEmptyGuardFencesLateResultsAndCorruption(t *testing.T) {
	ctx := context.Background()
	cache, _ := emptySnapshotTestCache(t)
	b := service.SchedulerBucket{GroupID: 8, Platform: service.PlatformAnthropic, Mode: service.SchedulerModeMixed}
	token, guard, err := cache.CaptureBucketWriteGuard(ctx, b)
	require.NoError(t, err)
	publish := func() {
		t.Helper()
		token, guard, err = cache.CaptureBucketWriteGuard(ctx, b)
		require.NoError(t, err)
		require.NoError(t, cache.SetConfirmedEmptySnapshot(ctx, b, token, guard))
		_, hit, err := cache.GetSnapshot(ctx, b)
		require.NoError(t, err)
		require.True(t, hit)
	}
	miss := func() {
		t.Helper()
		_, hit, err := cache.GetSnapshot(ctx, b)
		require.NoError(t, err)
		require.False(t, hit)
	}
	publish()
	require.NoError(t, cache.SetAccount(ctx, &service.Account{ID: 17, Platform: service.PlatformAntigravity}))
	miss()
	publish()
	token, guard, err = cache.CaptureBucketWriteGuard(ctx, b)
	require.NoError(t, err)
	require.NoError(t, cache.SetSnapshot(ctx, b, token, []service.Account{{ID: 12, Platform: b.Platform}}))
	require.ErrorIs(t, cache.SetConfirmedEmptySnapshot(ctx, b, token, guard), service.ErrSchedulerBucketWriteFenced)
	got, hit, err := cache.GetSnapshot(ctx, b)
	require.NoError(t, err)
	require.True(t, hit)
	require.Len(t, got, 1)
	publish()
	require.NoError(t, cache.SetSnapshot(ctx, b, token, nil))
	miss()
	publish()
	bad := time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
	require.NoError(t, cache.SetSnapshot(ctx, b, token, []service.Account{{ID: 12, Platform: b.Platform, ExpiresAt: &bad}}))
	miss()
	publish()
	require.NoError(t, cache.RetireBucket(ctx, b))
	miss()
	_, err = cache.ReopenBucket(ctx, b)
	require.NoError(t, err)
	miss()
}
