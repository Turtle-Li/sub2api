//go:build integration

package repository

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestTeamBudgetRedisSummaryExactFastPath(t *testing.T) {
	ctx := t.Context()
	c := &billingCache{rdb: integrationRedis}
	const teamID = 432147
	dims := []service.TeamBudgetDimension{{Scope: "team", ID: teamID, Period: "daily", Key: "exact", Cap: 1000000000000}}
	keys, _ := teamBudgetArgs(teamID, dims, nil, "", "", 0)
	key := keys[0]
	t.Cleanup(func() { integrationRedis.Del(context.Background(), key, key+":sum", keys[1]) })

	// First read after a rolling upgrade. Use a value that cannot be
	// represented as a float with all 8 digits.
	require.NoError(t, integrationRedis.ZAdd(ctx, key, redis.Z{Member: "old:999999999999.99999998", Score: 9e12}).Err())
	require.NoError(t, integrationRedis.Expire(ctx, key, time.Minute).Err())
	read, err := c.ReadTeamBudgetInflight(ctx, teamID, dims)
	require.NoError(t, err)
	require.Equal(t, "999999999999.99999998", read[0].StringFixed(8))
	counters := []service.TeamBudgetCounter{{ExactSpent: "0.00000001", Generation: 2}}
	for range 2 {
		code, err := c.AdmitTeamBudget(ctx, teamID, dims, counters, "new", 0.00000001)
		require.NoError(t, err)
		require.Zero(t, code)
	}
	code, err := c.AdmitTeamBudget(ctx, teamID, dims, counters, "over", 0.00000001)
	require.NoError(t, err)
	require.Equal(t, 1, code)
	noScan := strings.ReplaceAll(teamBudgetSummaryLua, "redis.call('ZRANGE', key, 0, -1)", "error('unexpected budget scan')")
	require.NotEqual(t, teamBudgetSummaryLua, noScan)
	probe := redis.NewScript(noScan + `
        local w, f, n = inflight(KEYS[1], tonumber(redis.call('TIME')[1])*1000)
        return string.format('%.0f.%08d/%d', w, f, n)`)
	check := func(want string) {
		t.Helper()
		got, err := probe.Run(ctx, integrationRedis, []string{key}).Text()
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
	check("999999999999.99999999/2")
	require.NoError(t, c.ReleaseTeamBudget(ctx, teamID, dims, counters, "new", 0.00000001))
	check("999999999999.99999998/1")
}
