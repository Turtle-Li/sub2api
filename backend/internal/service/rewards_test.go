package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestRewardWeekISOYearAndDST(t *testing.T) {
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	require.NoError(t, err)
	date := rewardDates(time.Date(2026, 12, 6, 15, 59, 59, 0, time.UTC), shanghai, defaultRewardExpireWeeks)
	require.Equal(t, "2026-W49", date.week)
	require.Equal(t, "2026-12-13T16:00:00Z", date.expires.UTC().Format(time.RFC3339))
	next := rewardDates(date.now.Add(time.Second), shanghai, defaultRewardExpireWeeks)
	require.Equal(t, "2026-W50", next.week)
	date = rewardDates(time.Date(2021, 1, 1, 0, 0, 0, 0, time.UTC), shanghai, defaultRewardExpireWeeks)
	require.Equal(t, "2020-W53", date.week)
	la, err := time.LoadLocation("America/Los_Angeles")
	require.NoError(t, err)
	date = rewardDates(time.Date(2026, 3, 6, 8, 0, 0, 0, time.UTC), la, defaultRewardExpireWeeks)
	require.Equal(t, "2026-03-16T00:00:00-07:00", date.expires.Format(time.RFC3339))
}

func TestExtRewardsPolicyUsageCurveAndValidation(t *testing.T) {
	now := time.Now().UTC()
	var cards CardConfig
	cards.Enabled = true
	cards.Sources.API.Enabled = true
	cards.Sources.API.DailySoftCap = 10
	cards.Sources.API.MaxChance = 0.5
	cards.Sources.API.ImageMultiplier = 1.5
	cards.Sources.API.Curve = []CardCurvePoint{{Amount: 1, Chance: 0.1}, {Amount: 10, Chance: 0.4}}

	snap, err := (ExtRewardsPolicy{
		Revision:            1,
		UpdatedAt:           now,
		Timezone:            "Asia/Shanghai",
		LedgerRetentionDays: 30,
		Cards:               &cards,
	}).snapshot(now)
	require.NoError(t, err)
	require.True(t, snap.cards.usageEnabled)
	require.InDelta(t, 0.05, snap.cards.usageChance(0.5, false), 1e-9)
	require.InDelta(t, 0.1, snap.cards.usageChance(1, false), 1e-9)
	require.InDelta(t, 0.15, snap.cards.usageChance(1, true), 1e-9)
	require.InDelta(t, 0.5, snap.cards.usageChance(10, true), 1e-9)
	require.Zero(t, snap.cards.usageChance(0, false))

	_, err = (ExtRewardsPolicy{
		Revision:            1,
		UpdatedAt:           now,
		Timezone:            "Asia/Shanghai",
		LedgerRetentionDays: 3,
		Cards:               &cards,
	}).snapshot(now)
	require.Error(t, err)
}
