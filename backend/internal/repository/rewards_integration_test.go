//go:build integration

package repository

import (
	"database/sql"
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
	s := service.NewRewardsService(integrationDB, nil, nil, balances)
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

func TestRewardsAdminLedgerFlowsWithPostgresAndRedis(t *testing.T) {
	ctx := t.Context()
	client := testEntClient(t)
	rdb := testRedis(t)
	users := NewUserRepository(client, integrationDB)
	cfg := &config.Config{}
	balances := service.NewBillingCacheService(NewBillingCache(rdb), users, nil, nil, nil, nil, cfg, nil)
	defer balances.Stop()
	svc := service.NewRewardsService(integrationDB, nil, nil, balances)
	user := func() *service.User {
		return mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.test", PasswordHash: "hash", Balance: 1})
	}
	u, admin := user(), user()

	var bucket service.RewardData
	var err error
	for range 2 {
		bucket, err = svc.AdminGrant(ctx, admin.ID, u.ID, 2, "manual compensation", "compensation-1")
		require.NoError(t, err)
	}
	requireRewardBalance(t, u.ID, 1, 2)
	_, err = svc.AdminGrant(ctx, admin.ID, u.ID, 3, "manual compensation", "compensation-1")
	requireRewardStatus(t, err, 409, "IDEMPOTENCY_KEY_CONFLICT")

	credits, err := svc.ExtCredits(ctx, u.ID, service.RewardPage{Page: 1, Size: 20}, "grant")
	require.NoError(t, err)
	require.Equal(t, int64(1), credits["ledger_total"])
	require.Equal(t, float64(2), credits["total_remaining"])

	page, err := svc.Buckets(ctx, service.RewardPage{Page: 1, Size: 20}, service.RewardBucketFilter{UserID: u.ID, Email: u.Email, Status: "active"})
	require.NoError(t, err)
	require.Equal(t, int64(1), page["total"])

	stats, err := svc.ExtCoreStats(ctx)
	require.NoError(t, err)
	require.GreaterOrEqual(t, stats["active_bonus_pool_total"].(float64), float64(2))
	require.GreaterOrEqual(t, stats["active_bonus_user_count"].(int64), int64(1))

	revoked, err := svc.RevokeBucket(ctx, admin.ID, bucket["id"].(int64), "test revoke")
	require.NoError(t, err)
	require.Equal(t, "revoked", revoked["status"])
	requireRewardBalance(t, u.ID, 1, 0)
	var actor sql.NullInt64
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT operator_id FROM bonus_credit_ledger WHERE user_id=$1 AND event_type='revoked'`, u.ID).Scan(&actor))
	require.Equal(t, admin.ID, actor.Int64)
	_, err = svc.RevokeBucket(ctx, admin.ID, bucket["id"].(int64), "duplicate revoke")
	requireRewardStatus(t, err, 409, "BUCKET_NOT_ACTIVE")
}

func requireRewardStatus(t *testing.T, err error, code int, reason string) {
	t.Helper()
	require.Error(t, err)
	actual, s := infraerrors.ToHTTP(err)
	require.Equal(t, code, actual)
	require.Equal(t, reason, s.Reason)
}
