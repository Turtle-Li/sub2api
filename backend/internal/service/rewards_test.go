package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func testRewardConfig(t *testing.T) RewardSystemConfig {
	t.Helper()
	raw, err := migrations.FS.ReadFile("301_rewards_and_games.sql")
	require.NoError(t, err)
	var cfg RewardSystemConfig
	require.NoError(t, json.Unmarshal([]byte(strings.Split(string(raw), "$seed$")[1]), &cfg))
	return cfg
}

func TestRewardWeekISOYearAndDST(t *testing.T) {
	cfg := testRewardConfig(t)
	date := rewardDates(time.Date(2026, 12, 6, 15, 59, 59, 0, time.UTC), cfg)
	require.Equal(t, "2026-W49", date.week)
	require.Equal(t, "2026-12-13T16:00:00Z", date.expires.UTC().Format(time.RFC3339))
	next := rewardDates(date.now.Add(time.Second), cfg)
	require.Equal(t, "2026-W50", next.week)
	date = rewardDates(time.Date(2021, 1, 1, 0, 0, 0, 0, time.UTC), cfg)
	require.Equal(t, "2020-W53", date.week)
	cfg.Timezone = "America/Los_Angeles"
	date = rewardDates(time.Date(2026, 3, 6, 8, 0, 0, 0, time.UTC), cfg)
	require.Equal(t, "2026-03-16T00:00:00-07:00", date.expires.Format(time.RFC3339))
}

func TestRewardDefaultsValidationEligibilityAndStreak(t *testing.T) {
	cfg := testRewardConfig(t)
	require.NoError(t, cfg.validate())
	require.False(t, rewardEligibility(cfg, &Membership{TotalRecharged: 49.99}))
	require.True(t, rewardEligibility(cfg, &Membership{TotalRecharged: 50}))
	require.True(t, rewardEligibility(cfg, &Membership{Level: 1}))
	cfg.Eligibility.MatchMode = "and"
	require.False(t, rewardEligibility(cfg, &Membership{Level: 1}))
	require.True(t, rewardEligibility(cfg, &Membership{Level: 1, TotalRecharged: 50}))
	require.Equal(t, "0.115", rewardMultiply(rewardDecimal(.1), cfg.Checkin.LevelMultipliers[1]).String())
	date := rewardDates(time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC), cfg)
	streak, used, protected := rewardStreak(rewardWallet{Streak: 6, LastDate: "2026-11-30", MakeupMonth: "2026-11", MakeupUsed: 1}, date, 1)
	require.Equal(t, 6, streak)
	require.Zero(t, used)
	require.True(t, protected)
	streak, used, protected = rewardStreak(rewardWallet{Streak: 6, LastDate: "2026-11-30", MakeupMonth: "2026-12", MakeupUsed: 1}, date, 1)
	require.Zero(t, streak)
	require.Equal(t, 1, used)
	require.False(t, protected)
	cfg.Checkin.LevelMultipliers[0] = 999
	require.Error(t, cfg.validate())
	cfg.Checkin.LevelMultipliers[0] = 1000
	cfg.Farm.PlotsByLevel[0] = 17
	require.Error(t, cfg.validate())
	cfg.Farm.PlotsByLevel[0] = 1
	for i := range cfg.Lottery.Prizes {
		cfg.Lottery.Prizes[i].Weight = 0
	}
	require.Error(t, cfg.validate())
}

func TestRewardChallengeDelayIdentityAndSingleUse(t *testing.T) {
	ctx := context.Background()
	at := time.Now()
	now := at
	s := NewRewardsService(nil, nil, nil, nil, nil, nil)
	s.now = func() time.Time { return now }
	client := RewardClient{IP: "192.0.2.8", UserAgent: "browser"}
	key := rewardChallengeKey(42, "checkin")
	ch := rewardChallenge{ID: uuid.NewString(), UserID: 42, Action: "checkin", IP: client.IP, UAHash: sha256.Sum256([]byte(client.UserAgent)), Created: at}
	s.challenges.Store(key, ch)
	require.Error(t, s.consumeChallenge(ctx, 42, client, "checkin", ch.ID, 800))
	now = at.Add(800 * time.Millisecond)
	require.ErrorIs(t, s.consumeChallenge(ctx, 42, RewardClient{IP: "192.0.2.9", UserAgent: "browser"}, "checkin", ch.ID, 800), errRewardChallenge)
	require.ErrorIs(t, s.consumeChallenge(ctx, 42, client, "lottery", ch.ID, 800), errRewardChallenge)
	var success atomic.Int64
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if s.consumeChallenge(ctx, 42, client, "checkin", ch.ID, 800) == nil {
				success.Add(1)
			}
		})
	}
	wg.Wait()
	require.Equal(t, int64(1), success.Load())
	s.challenges.Store(key, ch)
	now = at.Add(60 * time.Second)
	require.ErrorIs(t, s.consumeChallenge(ctx, 42, client, "checkin", ch.ID, 800), errRewardChallenge)
}

func TestRewardPlotSelectionAndPestStability(t *testing.T) {
	planted := time.Now()
	mature := planted.Add(time.Hour)
	p := rewardFarmPlot{Index: 0, Unlocked: true, Planted: &planted, Mature: &mature}
	require.False(t, rewardShouldSpawnPest(42, p, planted.Add(5*time.Minute)))
	var found bool
	for uid := int64(1); uid <= 100; uid++ {
		if rewardShouldSpawnPest(uid, p, mature) {
			found = true
			require.True(t, rewardShouldSpawnPest(uid, p, mature.Add(time.Minute)))
			p.Cleared = &mature
			require.False(t, rewardShouldSpawnPest(uid, p, mature.Add(time.Minute)))
			break
		}
	}
	require.True(t, found)
	require.Error(t, func() error { _, err := rewardPlots([]rewardFarmPlot{p}, []int{0, 0}, false); return err }())
	require.Error(t, func() error { _, err := rewardPlots([]rewardFarmPlot{p}, []int{-1}, false); return err }())
}

func TestRewardLotteryWeightsSkipDisabledAndZero(t *testing.T) {
	prizes := []RewardPrize{{ID: "disabled", Weight: 900}, {ID: "zero", Enabled: true}, {ID: "a", Enabled: true, Weight: 1}, {ID: "b", Enabled: true, Weight: 4}}
	require.Equal(t, 5.0, lotteryWeight(prizes))
	p, ok := pickRewardPrize(prizes, .99)
	require.True(t, ok)
	require.Equal(t, "a", p.ID)
	p, ok = pickRewardPrize(prizes, 1)
	require.True(t, ok)
	require.Equal(t, "b", p.ID)
}

func TestPublicWheelPrizeOmitsAmountAndProbability(t *testing.T) {
	p := RewardPrize{ID: "bonus_small", Name: "微光算力礼", Type: "bonus_credit", Amount: 0.30, Weight: 36, Enabled: true}
	pub := publicWheelPrize(p)
	require.Equal(t, "bonus_small", pub["id"])
	require.Equal(t, "微光算力礼", pub["name"])
	require.Equal(t, "bonus_credit", pub["type"])
	_, hasAmount := pub["amount"]
	_, hasProb := pub["probability_percent"]
	require.False(t, hasAmount)
	require.False(t, hasProb)
}

func TestCheckinBonusItemsAndRetentionValidation(t *testing.T) {
	cfg := RewardSystemConfig{Timezone: "Asia/Shanghai"}
	cfg.Eligibility.MatchMode = "or"
	cfg.AntiAbuse.MaxCheckinsPerIPDaily = 3
	cfg.BonusPolicy.ExpireWeeks = 1
	cfg.Checkin.RewardMode = "random_range"
	cfg.Checkin.MinCredit = 0.3
	cfg.Checkin.MaxCredit = 1.0
	cfg.Checkin.CycleDays = 7
	cfg.Checkin.DailyWaterDrops = 1
	cfg.Checkin.LevelMultipliers = []int{10000, 11500, 13000, 15000, 17500, 20000, 25000}
	cfg.Checkin.MonthlyMakeup = []int{0, 0, 1, 1, 2, 2, 3}
	cfg.Farm.PlotsByLevel = []int{4, 5, 6, 7, 8, 9, 12}
	cfg.Lottery.DailyDrawLimit = 10
	cfg.Lottery.Prizes = []RewardPrize{{ID: "p1", Name: "微光算力礼", Type: "bonus_credit", Amount: 0.3, Weight: 10, Enabled: true}}
	cfg.Minigames.Thresholds = map[string]int{"turtle_run": 300, "2048": 256, "minesweeper": 1}

	require.Equal(t, 30, cfg.effectiveLedgerRetentionDays())
	require.NoError(t, cfg.validate())

	cfg.BonusPolicy.LedgerRetentionDays = 3
	require.Error(t, cfg.validate())
	cfg.BonusPolicy.LedgerRetentionDays = 30
	require.NoError(t, cfg.validate())

	// Legacy fallback grants daily_water_drops when mode & items are empty.
	items, err := resolveCheckinBonusItems(cfg)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, "water_drops", items[0].Type)

	// Disabled mode grants nothing.
	cfg.Checkin.DailyBonusMode = "disabled"
	items, err = resolveCheckinBonusItems(cfg)
	require.NoError(t, err)
	require.Empty(t, items)

	// Configurable random_one picks exactly one enabled positive-weight item.
	cfg.Checkin.DailyBonusMode = "random_one"
	cfg.Checkin.DailyBonusItems = []CheckinBonusItem{
		{ID: "shards", Name: "图鉴星屑", Type: "card_shards", Amount: 8, Weight: 10, Enabled: true},
		{ID: "off", Name: "停用项", Type: "water_drops", Amount: 2, Weight: 99, Enabled: false},
	}
	require.NoError(t, cfg.validate())
	items, err = resolveCheckinBonusItems(cfg)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, "card_shards", items[0].Type)
	require.Equal(t, 8, items[0].Amount)
}
