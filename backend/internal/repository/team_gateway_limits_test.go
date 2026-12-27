package repository

import (
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestTeamBudgetExactSummaryLifecycle(t *testing.T) {
	ctx := t.Context()
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	defer func() { _ = client.Close() }()
	cache := &billingCache{rdb: client}
	dims := []service.TeamBudgetDimension{
		{Scope: "team", ID: 7, Period: "daily", Key: "d", Cap: 100000000000},
		{Scope: "member", ID: 42, Period: "monthly", Key: "m", Cap: 2},
	}
	counters := []service.TeamBudgetCounter{{ExactSpent: "99999999998.00000000", Generation: 1}, {ExactSpent: "0.00000000", Generation: 1}}
	keys, _ := teamBudgetArgs(7, dims, nil, "", "", 0)
	check := func(value string) {
		t.Helper()
		result, err := cache.ReadTeamBudgetInflight(ctx, 7, dims)
		require.NoError(t, err)
		for _, v := range result {
			require.Equal(t, value, v.StringFixed(8))
		}
	}
	admit := func(id string, amount float64, want int) {
		t.Helper()
		got, err := cache.AdmitTeamBudget(ctx, 7, dims, counters, id, amount)
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
	admit("a", 0.99999999, 0)
	admit("b", 0.00000002, 0)
	admit("b", 0.00000002, 0)
	check("1.00000001")
	for _, key := range keys[:2] {
		require.Equal(t, "2", client.HGet(ctx, key+":sum", "count").Val())
		require.Equal(t, server.TTL(key), server.TTL(key+":sum"))
	}
	dims[1].Cap = 1.5
	admit("blocked", 0.5, 2)
	check("1.00000001")
	dims[1].Cap = 2
	admit("exact", 0.99999999, 0)
	admit("", 0, 1)
	admit("more", 0.00000001, 1)
	for range 2 {
		require.NoError(t, cache.ReleaseTeamBudget(ctx, 7, dims, counters, "exact", 0.99999999))
	}
	check("1.00000001")
	server.FastForward(time.Minute)
	renewed, err := cache.RenewTeamBudget(ctx, 7, dims, "b", 0.00000002)
	require.NoError(t, err)
	require.True(t, renewed)
	require.Equal(t, 15*time.Minute, server.TTL(keys[0]+":sum"))
	require.NoError(t, client.Del(ctx, keys[0]+":sum").Err())
	require.NoError(t, client.HSet(ctx, keys[1]+":sum", "count", 999).Err())
	check("1.00000001")
	for _, key := range keys[:2] {
		require.Equal(t, "2", client.HGet(ctx, key+":sum", "count").Val())
		require.NoError(t, client.ZAdd(ctx, key, redis.Z{Member: "a:0.99999999", Score: 1}).Err())
	}
	check("0.00000002")
	require.NoError(t, cache.ReleaseTeamBudget(ctx, 7, dims, counters, "b", 0.00000002))
	check("0.00000000")
	require.False(t, server.Exists(keys[0]+":sum"))
	require.NoError(t, client.ZAdd(ctx, keys[0], redis.Z{Member: "broken", Score: 9e12}).Err())
	_, err = cache.ReadTeamBudgetInflight(ctx, 7, dims)
	require.Error(t, err)
	_, err = cache.AdmitTeamBudget(ctx, 7, dims, counters, "fail", 0.25)
	require.Error(t, err)
	require.Zero(t, client.ZCard(ctx, keys[1]).Val())
}
