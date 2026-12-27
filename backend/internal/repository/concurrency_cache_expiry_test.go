package repository

import (
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestConcurrencyCacheExpiryIndexMixedWritersAndRepair(t *testing.T) {
	ctx := t.Context()
	c, server := newAuthorizationFenceCacheForTest(t)
	defer func() { _ = c.rdb.Close() }()
	now := time.Unix(1800000000, 500000000)
	server.SetTime(now)
	const id = 41
	key := accountSlotKey(id)
	exp, index := slotExpiryKey(key), key+":expz"
	acquire := func(member string) {
		t.Helper()
		ok, err := c.AcquireAccountSlot(ctx, id, 10, member)
		require.NoError(t, err)
		require.True(t, ok)
	}
	count := func(want int) {
		t.Helper()
		got, err := c.GetAccountConcurrency(ctx, id)
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
	acquire("short")
	require.Equal(t, float64(now.Unix()+900), c.rdb.ZScore(ctx, index, "short").Val())
	server.SetTime(now.Add(time.Minute))
	acquire("short")
	require.Equal(t, float64(now.Unix()+960), c.rdb.ZScore(ctx, index, "short").Val())
	// An older WP4 writer refreshed in place but did not update expz.
	require.NoError(t, c.rdb.HSet(ctx, exp, "short", 3600).Err())
	server.SetTime(now.Add(1000 * time.Second))
	count(1)
	require.Equal(t, float64(now.Unix()+3660), c.rdb.ZScore(ctx, index, "short").Val())
	require.NoError(t, c.rdb.Del(ctx, index).Err())
	count(1)
	require.Equal(t, float64(now.Unix()+3660), c.rdb.ZScore(ctx, index, "short").Val())
	// Legacy writer without an expiry hash. A stale score cannot override its PTTL.
	require.NoError(t, c.rdb.ZAdd(ctx, key, redis.Z{Member: "legacy", Score: float64(now.Unix() - 3000)}).Err())
	require.NoError(t, c.rdb.Expire(ctx, key, 40*time.Minute).Err())
	count(2)
	require.False(t, c.rdb.HExists(ctx, exp, "legacy").Val())
	acquire("new")
	require.True(t, c.rdb.HExists(ctx, exp, "legacy").Val())
	require.Equal(t, int64(3), c.rdb.ZCard(ctx, index).Val())
	require.GreaterOrEqual(t, server.TTL(index), 40*time.Minute)
	require.GreaterOrEqual(t, server.TTL(key), 40*time.Minute)
	server.SetTime(now.Add(2000 * time.Second))
	count(2)
	require.False(t, c.rdb.HExists(ctx, exp, "new").Val())
	require.Equal(t, int64(2), c.rdb.ZCard(ctx, index).Val())
	require.NoError(t, c.ReleaseAccountSlot(ctx, id, "legacy"))
	require.NoError(t, c.ReleaseAccountSlot(ctx, id, "short"))
	require.False(t, server.Exists(index))
	require.False(t, server.Exists(exp))
}

func TestConcurrencyCacheExpiryIndexFastPathAndFence(t *testing.T) {
	ctx := t.Context()
	c, server := newAuthorizationFenceCacheForTest(t)
	defer func() { _ = c.rdb.Close() }()
	now := time.Unix(1800000000, 0)
	server.SetTime(now)
	key := apiKeySlotKey(37)
	index := key + ":expz"
	require.NoError(t, c.TrackAPIKeySlot(ctx, 37, "a"))
	server.SetTime(now.Add(time.Minute))
	require.NoError(t, c.TrackAPIKeySlot(ctx, 37, "b"))
	// Fail immediately if a steady-state read or a due-only prune enters
	// the compatibility scan. Keep the bounded endpoint checks enabled.
	noScan := strings.ReplaceAll(luaPruneSlotsHelper, "redis.call('ZRANGE', slotKey, 0, -1, 'WITHSCORES')", "error('unexpected full scan')")
	require.NotEqual(t, luaPruneSlotsHelper, noScan)
	probe := redis.NewScript(noScan + `
		local removed, _, err = verifyAndPruneSlots(KEYS[1],KEYS[2],KEYS[3],KEYS[4],tonumber(redis.call('TIME')[1]),900)
		if err then return redis.error_reply(err) end
		return removed`)
	keys := []string{key, slotExpiryKey(key), clusterSlotTTLContractKey, clusterSlotTTLEpochKey}
	removed, err := probe.Run(ctx, c.rdb, keys).Int()
	require.NoError(t, err)
	require.Zero(t, removed)
	server.SetTime(now.Add(901 * time.Second))
	require.NoError(t, c.rdb.Set(ctx, clusterSlotTTLContractKey, 1800, 0).Err())
	_, err = c.GetAPIKeyConcurrencyBatch(ctx, []int64{37})
	require.ErrorContains(t, err, "ERR_CLUSTER_SLOT_TTL_MISMATCH")
	require.Equal(t, int64(2), c.rdb.ZCard(ctx, key).Val())
	require.NoError(t, c.rdb.Del(ctx, clusterSlotTTLContractKey).Err())
	removed, err = probe.Run(ctx, c.rdb, keys).Int()
	require.NoError(t, err)
	require.Equal(t, 1, removed)
	got, err := c.GetAPIKeyConcurrencyBatch(ctx, []int64{37})
	require.NoError(t, err)
	require.Equal(t, 1, got[37])
	require.NoError(t, c.ReleaseAPIKeySlot(ctx, 37, "b"))
	require.False(t, server.Exists(index))
}
