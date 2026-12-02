//go:build integration

package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func requireRewardConsumed(t *testing.T, userID int64, amount float64) {
	t.Helper()
	var got float64
	require.NoError(t, integrationDB.QueryRowContext(t.Context(), `SELECT COALESCE(SUM(consumed_amount),0) FROM bonus_balance_buckets WHERE user_id=$1`, userID).Scan(&got))
	require.InDelta(t, amount, got, 1e-9)
}

func rewardBalanceFixture(t *testing.T, uid int64, buckets ...struct {
	key    string
	amount float64
	delta  time.Duration
}) {
	t.Helper()
	var sum float64
	for _, b := range buckets {
		_, err := integrationDB.ExecContext(t.Context(), `INSERT INTO bonus_balance_buckets(user_id,bucket_key,granted_amount,remaining_amount,expires_at) VALUES($1,$2,$3,$3,$4)`, uid, b.key, b.amount, time.Now().Add(b.delta))
		require.NoError(t, err)
		sum += b.amount
	}
	_, err := integrationDB.ExecContext(t.Context(), `UPDATE users SET bonus_balance=$2 WHERE id=$1`, uid, sum)
	require.NoError(t, err)
}
func requireRewardBalance(t *testing.T, uid int64, main, bonus float64) {
	t.Helper()
	var a, b float64
	require.NoError(t, integrationDB.QueryRowContext(t.Context(), `SELECT balance,bonus_balance FROM users WHERE id=$1`, uid).Scan(&a, &b))
	require.InDelta(t, main, a, 1e-9)
	require.InDelta(t, bonus, b, 1e-9)
}

func TestRewardsBillingOrdersByExpiryAndKeepsPaidWalletSeparate(t *testing.T) {
	ctx := t.Context()
	client := testEntClient(t)
	f := newBatchBillingFixture(t, client, .5)
	type entry = struct {
		key    string
		amount float64
		delta  time.Duration
	}
	rewardBalanceFixture(t, f.userID, entry{"2026-W01", .4, 3 * time.Hour}, entry{"2026-W02", .6, time.Hour}, entry{"2026-W03", .9, -time.Hour})
	users := NewUserRepository(client, integrationDB).(*userRepository)
	effective, expiry, err := users.GetMeteredBalance(ctx, f.userID)
	require.NoError(t, err)
	require.InDelta(t, 1.5, effective, 1e-9)
	require.WithinDuration(t, time.Now().Add(time.Hour), expiry, time.Second)
	buckets, err := users.GetActiveBonusBuckets(ctx, f.userID)
	require.NoError(t, err)
	require.Len(t, buckets, 2)
	require.Equal(t, "2026-W02", buckets[0].BucketKey)
	repo := NewUsageBillingRepository(client, integrationDB)
	batch, err := service.NewBatchImageID()
	require.NoError(t, err)
	_, err = repo.ReserveBatchImageBalance(ctx, &service.BatchImageBalanceHoldCommand{RequestID: service.BatchImageHoldRequestID(batch), APIKeyID: service.ImageStudioWalletOwnerSlot, UserID: f.userID, BatchID: batch, HoldAmount: 1.51})
	require.ErrorIs(t, err, service.ErrBatchImageInsufficientBalance)
	requireRewardBalance(t, f.userID, .5, 1.9)
	videoGroup := mustCreateGroup(t, client, &service.Group{Name: "H3 bonus isolation " + uuid.NewString(), Platform: service.PlatformOpenAI})
	videoKey := mustCreateApiKey(t, client, &service.APIKey{UserID: f.userID, GroupID: &videoGroup.ID, Key: "sk-" + uuid.NewString(), Name: "H3"})
	video := service.DurableVideoJob{ID: uuid.NewString(), UserID: f.userID, APIKeyID: videoKey.ID, GroupID: videoGroup.ID, AccountID: f.accountP, Model: service.GoodPutH3Model, HoldAmount: .75, ReferenceAmount: .75, Seconds: 5, Currency: "USD", Multiplier: 1}
	require.ErrorIs(t, repo.(*usageBillingRepository).ReserveVideoJob(ctx, video, true), service.ErrGoodPutVideoFunds)
	requireRewardConsumed(t, f.userID, 0)
	requireRewardBalance(t, f.userID, .5, 1.9)
	result, err := repo.Apply(ctx, &service.UsageBillingCommand{RequestID: uuid.NewString(), APIKeyID: f.keyA, UserID: f.userID, BalanceCost: .1, VideoCount: 1, Model: "grok-imagine-video"})
	require.NoError(t, err)
	require.False(t, result.BonusBalanceChanged)
	require.Zero(t, result.BonusDeducted)
	requireRewardConsumed(t, f.userID, 0)
	requireRewardBalance(t, f.userID, .4, 1.9)
	result, err = repo.Apply(ctx, &service.UsageBillingCommand{RequestID: uuid.NewString(), APIKeyID: f.keyA, UserID: f.userID, BalanceCost: .8})
	require.NoError(t, err)
	require.True(t, result.BonusBalanceChanged)
	require.Equal(t, .8, result.BonusDeducted)
	require.False(t, result.BalanceOverdrafted)
	require.InDelta(t, .6, *result.NewBalance, 1e-9)
	requireRewardBalance(t, f.userID, .4, .2)
	var ordered, expired float64
	var status string
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT consumed_amount,status FROM bonus_balance_buckets WHERE user_id=$1 AND bucket_key='2026-W02'`, f.userID).Scan(&ordered, &status))
	require.Equal(t, .6, ordered)
	require.Equal(t, "consumed", status)
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT amount FROM bonus_credit_ledger WHERE user_id=$1 AND event_type='expired'`, f.userID).Scan(&expired))
	require.Equal(t, -.9, expired)
	outcomes, err := repo.ApplyBatch(ctx, []*service.UsageBillingCommand{
		{RequestID: uuid.NewString(), APIKeyID: f.keyA, UserID: f.userID, BalanceCost: .25},
		{RequestID: uuid.NewString(), APIKeyID: f.keyA, UserID: f.userID, BalanceCost: .4},
	})
	require.NoError(t, err)
	require.Len(t, outcomes, 2)
	require.InDelta(t, .35, *outcomes[0].Result.NewBalance, 1e-9)
	require.False(t, outcomes[0].Result.BalanceOverdrafted)
	require.False(t, outcomes[0].Result.BonusBalanceChanged)
	require.Equal(t, .2, outcomes[0].Result.BonusDeducted)
	require.Zero(t, outcomes[1].Result.BonusDeducted)
	require.True(t, outcomes[1].Result.BalanceOverdrafted)
	requireRewardBalance(t, f.userID, -.05, 0)
}

func TestRewardsAsyncImageFundingAndBonusUsageReceipts(t *testing.T) {
	ctx := t.Context()
	client := testEntClient(t)
	f := newBatchBillingFixture(t, client, .2)
	rewardBalanceFixture(t, f.userID, struct {
		key    string
		amount float64
		delta  time.Duration
	}{"2026-W01", .6, time.Hour})
	repo := NewUsageBillingRepository(client, integrationDB)
	batch, err := service.NewBatchImageID()
	require.NoError(t, err)
	cmd := &service.BatchImageBalanceHoldCommand{RequestID: service.BatchImageHoldRequestID(batch), APIKeyID: f.keyA, UserID: f.userID, BatchID: batch, HoldAmount: .7}
	_, err = repo.ReserveBatchImageBalance(ctx, cmd)
	require.NoError(t, err)
	requireRewardBalance(t, f.userID, .1, 0)
	requireRewardConsumed(t, f.userID, 0)
	cmd.RequestID, cmd.ActualAmount, cmd.RequestFingerprint = service.BatchImageCaptureRequestID(batch), .4, ""
	for i := range 2 {
		got, err := repo.CaptureBatchImageBalance(ctx, cmd)
		require.NoError(t, err)
		require.Equal(t, i == 0, got.Applied)
		require.Equal(t, .4, got.BonusDeducted)
	}
	requireRewardBalance(t, f.userID, .2, .2)
	requireRewardConsumed(t, f.userID, .4)
	// Grok and OpenAI asynchronous compatibility workers use regular metered
	// image usage, not the native batch hold. Settle through RecordUsage with
	// the async worker's task context and read the real persisted usage row.
	cfg := &config.Config{}
	logs := NewUsageLogRepository(client, integrationDB)
	gateway := service.NewOpenAIGatewayService(nil, logs, repo, nil, nil, nil, nil, cfg, nil, nil,
		service.NewBillingService(cfg, nil), nil, nil, nil, &service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil)
	t.Cleanup(gateway.CloseOpenAIWSPool)
	for _, tc := range []struct{ platform, model string }{
		{service.PlatformOpenAI, "gpt-image-1"}, {service.PlatformGrok, "grok-imagine-image"},
	} {
		price := .05
		group := mustCreateGroup(t, client, &service.Group{Name: uuid.NewString(), Platform: tc.platform})
		group.ImagePrice1K, group.RateMultiplier = &price, 1
		requestID := "async-image-" + uuid.NewString()
		input := &service.OpenAIRecordUsageInput{
			Result:  &service.OpenAIForwardResult{RequestID: requestID, Model: tc.model, ImageCount: 1, ImageSize: service.ImageBillingSize1K},
			APIKey:  &service.APIKey{ID: f.keyA, GroupID: &group.ID, Group: group},
			User:    &service.User{ID: f.userID},
			Account: &service.Account{ID: f.accountP, Platform: tc.platform},
		}
		worker := service.WithAsyncImageTaskStorage(ctx, "test-image-task")
		for range 2 {
			require.NoError(t, gateway.RecordUsage(worker, input))
		}
		var id int64
		require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT id FROM usage_logs WHERE request_id=$1 AND api_key_id=$2`, requestID, f.keyA).Scan(&id))
		stored, err := logs.GetByID(ctx, id)
		require.NoError(t, err)
		require.Equal(t, .05, stored.ActualCost)
		require.Equal(t, .05, stored.BonusCost)
	}
	requireRewardBalance(t, f.userID, .2, .1)
	requireRewardConsumed(t, f.userID, .5)
	// Releasing a reservation after the originating bucket expires must never
	// restore its unspent credit to the active wallet.
	expiring, err := service.NewBatchImageID()
	require.NoError(t, err)
	release := &service.BatchImageBalanceHoldCommand{RequestID: service.BatchImageHoldRequestID(expiring), APIKeyID: f.keyA, UserID: f.userID, BatchID: expiring, HoldAmount: .1}
	_, err = repo.ReserveBatchImageBalance(ctx, release)
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, `UPDATE bonus_balance_buckets SET expires_at=NOW()-INTERVAL '1 second' WHERE user_id=$1`, f.userID)
	require.NoError(t, err)
	release.RequestID, release.RequestFingerprint = service.BatchImageReleaseRequestID(expiring), ""
	_, err = repo.ReleaseBatchImageBalance(ctx, release)
	require.NoError(t, err)
	requireRewardBalance(t, f.userID, .2, 0)
	requireRewardConsumed(t, f.userID, .5)
	var expired float64
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT expired_amount FROM bonus_balance_buckets WHERE user_id=$1`, f.userID).Scan(&expired))
	require.Equal(t, .1, expired)
}

func TestRewardsExpiredSweepAndFencedCache(t *testing.T) {
	ctx := t.Context()
	client := testEntClient(t)
	u := mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.test", PasswordHash: "hash", Balance: 2})
	type entry = struct {
		key    string
		amount float64
		delta  time.Duration
	}
	rewardBalanceFixture(t, u.ID, entry{"2026-W04", .7, -time.Hour}, entry{"2026-W05", .1, time.Hour})
	rdb := testRedis(t)
	cache := NewBillingCache(rdb)
	balances := service.NewBillingCacheService(cache, NewUserRepository(client, integrationDB), nil, nil, nil, nil, &config.Config{}, nil)
	defer balances.Stop()
	s := service.NewRewardsService(integrationDB, rdb, nil, nil, nil, balances)
	cached := cache.(*billingCache)
	require.NoError(t, cached.SetUserBalance(ctx, u.ID, 2.8))
	fence, err := cached.CaptureBalanceCacheFence(ctx, u.ID)
	require.NoError(t, err)
	require.NoError(t, s.SweepExpired(ctx))
	requireRewardBalance(t, u.ID, 2, .1)
	written, err := cached.SetUserBalanceIfFence(ctx, u.ID, 2.8, fence)
	require.NoError(t, err)
	require.False(t, written)
	effective, err := balances.GetUserBalance(ctx, u.ID)
	require.NoError(t, err)
	require.InDelta(t, 2.1, effective, 1e-9)
	redisNow, err := rdb.Time(ctx).Result()
	require.NoError(t, err)
	expiry := redisNow.Add(2 * time.Second)
	other := u.ID + 1000000
	fence, err = cached.CaptureBalanceCacheFence(ctx, other)
	require.NoError(t, err)
	written, err = cached.SetUserBalanceIfFenceUntil(ctx, other, 5, fence, expiry)
	require.NoError(t, err)
	require.True(t, written)
	require.NoError(t, cached.DeductUserBalance(ctx, other, 1))
	ttl, err := rdb.PTTL(ctx, billingBalanceKey(other)).Result()
	require.NoError(t, err)
	require.Positive(t, ttl)
	require.LessOrEqual(t, ttl, 2*time.Second)
}

func TestRewardsServiceFlowsWithPostgresAndRedis(t *testing.T) {
	ctx := t.Context()
	client := testEntClient(t)
	rdb := testRedis(t)
	users := NewUserRepository(client, integrationDB)
	members := NewMembershipRepository(integrationDB)
	cfg := &config.Config{}
	settings := service.NewSettingService(NewSettingRepository(client), cfg)
	auth := service.NewAuthService(client, users, nil, nil, cfg, settings, nil, nil, nil, nil, nil, nil, nil)
	balances := service.NewBillingCacheService(NewBillingCache(rdb), users, nil, nil, nil, nil, cfg, nil)
	defer balances.Stop()
	cards := service.ProvideCardCollectionService(integrationDB, rdb, nil, nil)
	defer cards.Stop()
	svc := service.NewRewardsService(integrationDB, rdb, members, auth, settings, balances, cards)
	assertCardDrop := func(v service.RewardData, source service.CardSource) {
		t.Helper()
		drops, ok := v["card_drops"].([]service.CardDropResult)
		require.True(t, ok)
		require.Len(t, drops, 1)
		require.Equal(t, source, drops[0].Source)
		require.Positive(t, drops[0].EventID)
	}
	user := func() *service.User {
		return mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.test", PasswordHash: "hash", Balance: 1})
	}
	u, admin, unqualified := user(), user(), user()
	m := 1
	_, err := members.SetOverride(ctx, u.ID, admin.ID, &m, "test title")
	require.NoError(t, err)
	original, err := svc.Config(ctx)
	require.NoError(t, err)
	originalRaw, err := json.Marshal(original.Config)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = integrationDB.Exec(`UPDATE reward_system_configs SET config_json=$1,revision=$2,updated_by=NULL WHERE id=1`, string(originalRaw), original.Revision)
	})
	initial := original.Config
	initial.AntiAbuse.RequireCaptcha = true
	initial.AntiAbuse.MinChallengeDelayMS = 0
	initial.Checkin.RewardMode = "fixed"
	initial.Checkin.FixedCredit = 0.1
	initial.Checkin.DailyBonusMode = ""
	initial.Checkin.DailyBonusItems = nil
	initial.AntiAbuse.MaxCheckinsPerIPDaily = 1
	initial.Cards.Sources.Checkin.DailyChance = 1
	initial.Cards.Sources.Checkin.StreakNodeChance = 1
	initial.Cards.Sources.Lottery.Chance = 1
	initial.Cards.Sources.Farm.CropChances["flash_sprout"] = 1
	initial.Cards.Sources.Minigame.Chance = 1
	published, err := svc.PublishConfig(ctx, admin.ID, original.Revision, initial)
	require.NoError(t, err)
	require.Equal(t, original.Revision+1, published.Revision)
	_, err = svc.PublishConfig(ctx, admin.ID, original.Revision, initial)
	requireRewardStatus(t, err, 409, "REVISION_CONFLICT")
	browser := service.RewardClient{IP: "192.0.2.25", UserAgent: "rewards integration"}
	challenge := func(id int64, action string) service.RewardProof {
		r, e := svc.Challenge(ctx, id, browser, action)
		require.NoError(t, e)
		return service.RewardProof{ChallengeID: r["challenge_id"].(string)}
	}
	_, err = svc.Checkin(ctx, unqualified.ID, browser, service.RewardProof{})
	requireRewardStatus(t, err, 403, "RECHARGE_OR_LEVEL_REQUIRED")
	_, err = svc.DrawLottery(ctx, unqualified.ID, browser, service.RewardProof{})
	requireRewardStatus(t, err, 403, "RECHARGE_OR_LEVEL_REQUIRED")
	_, err = svc.ClaimMinigame(ctx, unqualified.ID, browser, "2048", 800, service.RewardProof{})
	requireRewardStatus(t, err, 403, "RECHARGE_OR_LEVEL_REQUIRED")
	for _, item := range []string{"ex_credit_020", "ex_lottery_ticket", "ex_water_drop"} {
		_, err = svc.ExchangeFarm(ctx, unqualified.ID, browser, item, service.RewardProof{})
		requireRewardStatus(t, err, 403, "RECHARGE_OR_LEVEL_REQUIRED")
	}
	initialFarm, err := svc.Farm(ctx, unqualified.ID)
	require.NoError(t, err)
	require.Equal(t, int64(0), initialFarm["wallet"].(service.RewardData)["farm_coins"])
	_, err = svc.Checkin(ctx, u.ID, browser, challenge(u.ID, "checkin"))
	requireRewardStatus(t, err, 503, "CAPTCHA_NOT_CONFIGURED")
	initial.AntiAbuse.RequireCaptcha = false
	published, err = svc.PublishConfig(ctx, admin.ID, published.Revision, initial)
	require.NoError(t, err)
	browser.IP = "2001:db8:1234:5678::1"
	checkin, err := svc.Checkin(ctx, u.ID, browser, challenge(u.ID, "checkin"))
	require.NoError(t, err)
	assertCardDrop(checkin, "checkin")
	require.Equal(t, 11500, checkin["multiplier_bps"])
	require.Equal(t, .115, checkin["final_credit"])
	requireRewardBalance(t, u.ID, 1, .115)
	_, err = svc.Checkin(ctx, u.ID, browser, service.RewardProof{})
	requireRewardStatus(t, err, 409, "ALREADY_CHECKED_IN")
	_, err = members.SetOverride(ctx, unqualified.ID, admin.ID, &m, "second test title")
	require.NoError(t, err)
	browser.IP = "2001:db8:1234:5678::ffff"
	_, err = svc.Checkin(ctx, unqualified.ID, browser, challenge(unqualified.ID, "checkin"))
	requireRewardStatus(t, err, 429, "IP_DAILY_LIMIT")
	initial.AntiAbuse.DailyGlobalCreditBudget = .115
	published, err = svc.PublishConfig(ctx, admin.ID, published.Revision, initial)
	require.NoError(t, err)
	browser.IP = "192.0.2.26"
	_, err = svc.Checkin(ctx, unqualified.ID, browser, challenge(unqualified.ID, "checkin"))
	requireRewardStatus(t, err, 429, "DAILY_BUDGET_EXHAUSTED")
	for range 2 {
		_, err = svc.AdminGrant(ctx, admin.ID, admin.ID, 2, "manual compensation", "compensation-1")
		require.NoError(t, err)
	}
	requireRewardBalance(t, admin.ID, 1, 2)
	var issued float64
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT issued_credit FROM reward_daily_budgets WHERE budget_date=$1`, checkin["checkin_date"]).Scan(&issued))
	require.Equal(t, .115, issued)
	initial.AntiAbuse.DailyGlobalCreditBudget = 200
	published, err = svc.PublishConfig(ctx, admin.ID, published.Revision, initial)
	require.NoError(t, err)
	overview, err := svc.Overview(ctx, u.ID)
	require.NoError(t, err)
	require.NotContains(t, overview, "cards")
	require.NotContains(t, overview, "card_drops")
	require.True(t, overview["checkin"].(service.RewardData)["checked_in_today"].(bool))
	credits, err := svc.Credits(ctx, u.ID, service.RewardPage{Page: 1, Size: 20}, "grant")
	require.NoError(t, err)
	require.Equal(t, int64(1), credits["total"])
	lock, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer lock.Rollback()
	_, err = lock.ExecContext(ctx, `SELECT id FROM users WHERE id=$1 FOR UPDATE`, u.ID)
	require.NoError(t, err)
	// Read-only Farm does not wait on even an exclusive users row lock.
	readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	farm, err := svc.Farm(readCtx, u.ID)
	require.NoError(t, err)
	require.NoError(t, lock.Rollback())
	require.Equal(t, int64(50), farm["wallet"].(service.RewardData)["farm_coins"])
	require.Equal(t, 5, farm["unlocked_plots"])
	farm, err = svc.Farm(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, int64(50), farm["wallet"].(service.RewardData)["farm_coins"])
	var persisted bool
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM user_farm_plots WHERE user_id=$1)`, u.ID).Scan(&persisted))
	require.False(t, persisted)
	_, err = svc.Plant(ctx, u.ID, []int{0, 0}, "flash_sprout")
	require.Error(t, err)
	planted, err := svc.Plant(ctx, u.ID, []int{0}, "flash_sprout")
	require.NoError(t, err)
	require.Equal(t, int64(10), planted["cost_coins"])
	_, err = svc.Water(ctx, u.ID, 0)
	require.NoError(t, err)
	_, err = svc.Water(ctx, u.ID, 0)
	require.Error(t, err)
	_, err = integrationDB.ExecContext(ctx, `UPDATE user_farm_plots SET pest_active=true,planted_at=NOW()-INTERVAL '3 hours',mature_at=NOW()-INTERVAL '1 hour' WHERE user_id=$1 AND plot_index=0`, u.ID)
	require.NoError(t, err)
	_, err = svc.Harvest(ctx, u.ID, []int{0})
	requireRewardStatus(t, err, 409, "PLOT_NOT_READY")
	clear, err := svc.ClearPest(ctx, u.ID, 0)
	require.NoError(t, err)
	require.Equal(t, 5, clear["coins_gained"])
	harvest, err := svc.Harvest(ctx, u.ID, nil)
	require.NoError(t, err)
	assertCardDrop(harvest, "farm_harvest")
	var harvestDetail string
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT source_detail FROM user_card_drop_events WHERE id=$1`, harvest["card_drops"].([]service.CardDropResult)[0].EventID).Scan(&harvestDetail))
	require.Equal(t, "flash_sprout", harvestDetail)
	emptyHarvest, err := svc.Harvest(ctx, u.ID, nil)
	require.NoError(t, err)
	require.Equal(t, []service.CardDropResult{}, emptyHarvest["card_drops"])
	require.Equal(t, int64(22), harvest["coins_gained"])
	exchange, err := svc.ExchangeFarm(ctx, u.ID, browser, "ex_water_drop", service.RewardProof{})
	require.NoError(t, err)
	require.Equal(t, 1, exchange["used_this_week"])
	_, err = integrationDB.ExecContext(ctx, `UPDATE user_reward_wallets SET lottery_tickets=2,farm_coins=1000 WHERE user_id=$1`, u.ID)
	require.NoError(t, err)
	for i := range initial.Lottery.Prizes {
		initial.Lottery.Prizes[i].Enabled = initial.Lottery.Prizes[i].Type == "farm_coins"
	}
	initial.AntiAbuse.MaxActiveBonusBalance = .25
	initial.Farm.ExchangeItems[0].WeeklyLimit = 1
	published, err = svc.PublishConfig(ctx, admin.ID, published.Revision, initial)
	require.NoError(t, err)
	draw, err := svc.DrawLottery(ctx, u.ID, browser, service.RewardProof{})
	require.NoError(t, err)
	assertCardDrop(draw, "lottery")
	require.Equal(t, int64(1), draw["remaining_tickets"])
	lottery, err := svc.Lottery(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, 1, lottery["daily_draws_used"])
	_, err = svc.ExchangeFarm(ctx, u.ID, browser, "ex_lottery_ticket", service.RewardProof{})
	requireRewardStatus(t, err, 400, "INVALID_CHALLENGE")
	_, err = svc.ExchangeFarm(ctx, u.ID, browser, "ex_credit_020", challenge(u.ID, "farm_exchange"))
	requireRewardStatus(t, err, 409, "BONUS_BALANCE_CAP_REACHED")
	for i := range initial.Lottery.Prizes {
		initial.Lottery.Prizes[i].Enabled = initial.Lottery.Prizes[i].Type == "bonus_credit"
		if initial.Lottery.Prizes[i].Enabled {
			initial.Lottery.Prizes[i].Amount = .20
		}
	}
	published, err = svc.PublishConfig(ctx, admin.ID, published.Revision, initial)
	require.NoError(t, err)
	_, err = svc.DrawLottery(ctx, u.ID, browser, service.RewardProof{})
	requireRewardStatus(t, err, 409, "BONUS_BALANCE_CAP_REACHED")
	lottery, err = svc.Lottery(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, 1, lottery["daily_draws_used"])
	require.Equal(t, int64(1), lottery["tickets"])
	var coins int64
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT farm_coins FROM user_reward_wallets WHERE user_id=$1`, u.ID).Scan(&coins))
	require.GreaterOrEqual(t, coins, int64(1000))
	initial.AntiAbuse.MaxActiveBonusBalance = .315
	published, err = svc.PublishConfig(ctx, admin.ID, published.Revision, initial)
	require.NoError(t, err)
	exchange, err = svc.ExchangeFarm(ctx, u.ID, browser, "ex_credit_020", challenge(u.ID, "farm_exchange"))
	require.NoError(t, err)
	require.Equal(t, .20, exchange["reward_amount"])
	require.Equal(t, 1, exchange["used_this_week"])
	requireRewardBalance(t, u.ID, 1, .315)
	_, err = svc.ExchangeFarm(ctx, u.ID, browser, "ex_credit_020", challenge(u.ID, "farm_exchange"))
	requireRewardStatus(t, err, 429, "FARM_WEEKLY_LIMIT")
	score, err := svc.SaveMinigameScore(ctx, u.ID, "2048", 800, nil)
	require.NoError(t, err)
	require.Equal(t, 1, score["play_count"])
	scoreLock, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer scoreLock.Rollback()
	_, err = scoreLock.ExecContext(ctx, `SELECT id FROM users WHERE id=$1 FOR UPDATE`, u.ID)
	require.NoError(t, err)
	scoreCtx, scoreCancel := context.WithTimeout(ctx, 2*time.Second)
	defer scoreCancel()
	score, err = svc.SaveMinigameScore(scoreCtx, u.ID, "2048", 400, nil)
	require.NoError(t, err)
	require.NoError(t, scoreLock.Rollback())
	require.Equal(t, 800, score["best_score"])
	require.Equal(t, false, score["is_new_record"])
	minigame, err := svc.Minigames(ctx, u.ID)
	require.NoError(t, err)
	require.Len(t, minigame["records"], 1)
	proof := challenge(u.ID, "minigame_claim")
	var accepted atomic.Int32
	minigameResult := make(chan service.RewardData, 8)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if v, err := svc.ClaimMinigame(ctx, u.ID, browser, "2048", 800, proof); err == nil {
				accepted.Add(1)
				minigameResult <- v
			}
		})
	}
	wg.Wait()
	require.Equal(t, int32(1), accepted.Load())
	assertCardDrop(<-minigameResult, "minigame")
	_, err = svc.ClaimMinigame(ctx, u.ID, browser, "turtle_run", 400, challenge(u.ID, "minigame_claim"))
	requireRewardStatus(t, err, 409, "MINIGAME_ALREADY_CLAIMED")
	bucket, err := svc.AdminGrant(ctx, admin.ID, u.ID, .1, "test grant", "")
	require.NoError(t, err)
	requireRewardBalance(t, u.ID, 1, .415)
	page, err := svc.Buckets(ctx, service.RewardPage{Page: 1, Size: 20}, service.RewardBucketFilter{UserID: u.ID, Email: u.Email, Status: "active"})
	require.NoError(t, err)
	require.Equal(t, int64(1), page["total"])
	revoked, err := svc.RevokeBucket(ctx, admin.ID, bucket["id"].(int64), "test revoke")
	require.NoError(t, err)
	require.Equal(t, "revoked", revoked["status"])
	requireRewardBalance(t, u.ID, 1, 0)
	var actor sql.NullInt64
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT operator_id FROM bonus_credit_ledger WHERE user_id=$1 AND event_type='revoked'`, u.ID).Scan(&actor))
	require.Equal(t, admin.ID, actor.Int64)
	stats, err := svc.Stats(ctx)
	require.NoError(t, err)
	require.GreaterOrEqual(t, stats["today_minigame_claims"].(int64), int64(1))
	t.Run("concurrent users cannot overspend the shared budget", func(t *testing.T) {
		var spent float64
		require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT issued_credit FROM reward_daily_budgets WHERE budget_date=$1`, checkin["checkin_date"]).Scan(&spent))
		initial.AntiAbuse.DailyGlobalCreditBudget = spent + .115
		limit, err := svc.PublishConfig(ctx, admin.ID, published.Revision, initial)
		require.NoError(t, err)
		published = limit
		type attempt struct {
			uid     int64
			browser service.RewardClient
			proof   service.RewardProof
		}
		const n = 8
		attempts := make([]attempt, 0, n)
		for i := range n {
			candidate := user()
			_, err := members.SetOverride(ctx, candidate.ID, admin.ID, &m, "concurrency test")
			require.NoError(t, err)
			browser := service.RewardClient{IP: fmt.Sprintf("198.51.100.%d", i+1), UserAgent: "budget concurrency"}
			reply, err := svc.Challenge(ctx, candidate.ID, browser, "checkin")
			require.NoError(t, err)
			attempts = append(attempts, attempt{candidate.ID, browser, service.RewardProof{ChallengeID: reply["challenge_id"].(string)}})
		}
		errs := make(chan error, len(attempts))
		for _, a := range attempts {
			go func() {
				_, err := svc.Checkin(ctx, a.uid, a.browser, a.proof)
				errs <- err
			}()
		}
		accepted := 0
		for range attempts {
			if err := <-errs; err == nil {
				accepted++
			} else {
				requireRewardStatus(t, err, 429, "DAILY_BUDGET_EXHAUSTED")
			}
		}
		require.Equal(t, 1, accepted)
		var total float64
		require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT issued_credit FROM reward_daily_budgets WHERE budget_date=$1`, checkin["checkin_date"]).Scan(&total))
		require.InDelta(t, spent+.115, total, 1e-9)
	})
}

func requireRewardStatus(t *testing.T, err error, code int, reason string) {
	t.Helper()
	require.Error(t, err)
	actual, s := infraerrors.ToHTTP(err)
	require.Equal(t, code, actual)
	require.Equal(t, reason, s.Reason)
}
