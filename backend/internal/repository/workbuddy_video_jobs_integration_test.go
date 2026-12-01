//go:build integration

package repository

import (
	"database/sql"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"
)

const testWorkBuddyRelayOrigin = "https://video-relay.example"

func TestWorkBuddyVideoWalletKeepsSingleStudioJobAcrossFallback(t *testing.T) {
	ctx := t.Context()
	client := testEntClient(t)
	repo := &usageBillingRepository{db: integrationDB}
	workBuddy := repo.WorkBuddyVideoJobs()
	group := mustCreateGroup(t, client, &service.Group{Name: "H3 preferred " + uuid.NewString(), Platform: service.PlatformOpenAI})
	preferred := mustCreateAccount(t, client, &service.Account{Name: "preferred test " + uuid.NewString(), Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey})
	standby := mustCreateAccount(t, client, &service.Account{Name: "standby test " + uuid.NewString(), Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey})
	user := mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.com", PasswordHash: "hash", Balance: 3})
	_, err := integrationDB.ExecContext(ctx, `UPDATE groups SET allow_image_generation=true,models_list_config='{"enabled":true,"models":["minimax/h3","minimax/h3-fast"]}' WHERE id=$1`, group.ID)
	require.NoError(t, err)
	studioID := uuid.NewString()
	_, err = integrationDB.ExecContext(ctx, `INSERT INTO video_studio_jobs(user_id,id,api_key_id,group_id,model,seconds,size,fingerprint) VALUES ($1,$2,0,$3,'minimax/h3',5,'1344x768','fixture')`, user.ID, studioID, group.ID)
	require.NoError(t, err)
	job := service.DurableVideoJob{ID: uuid.NewString(), StudioRequestID: studioID, UserID: user.ID, GroupID: group.ID,
		AccountID: preferred.ID, Model: service.GoodPutH3Model, Seconds: 5, HoldAmount: .75, ReferenceAmount: .75,
		Multiplier: 1, Currency: "USD", Resolution: "720p", RelayOrigin: testWorkBuddyRelayOrigin}
	goodPut := job
	goodPut.ID, goodPut.AccountID = uuid.NewString(), standby.ID

	require.NoError(t, workBuddy.ReserveVideoJob(ctx, job, true))
	require.ErrorIs(t, repo.ReserveVideoJob(ctx, goodPut, true), service.ErrGoodPutVideoLimit)
	assertWorkBuddyTestWallet(t, user.ID, 2.25, .75)
	released, err := workBuddy.ReleaseWorkBuddyVideoForFallback(ctx, job.ID)
	require.NoError(t, err)
	require.True(t, released)
	assertWorkBuddyTestWallet(t, user.ID, 3, 0)
	var state string
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT state FROM video_studio_jobs WHERE user_id=$1 AND id=$2`, user.ID, studioID).Scan(&state))
	require.Equal(t, "submitting", state, "safe fallback reuses the same Studio submission identity")
	require.NoError(t, repo.ReserveVideoJob(ctx, goodPut, true))
	publicID := "gpv_" + uuid.NewString()
	require.NoError(t, repo.AttachVideoReceipt(ctx, goodPut.ID, publicID, "video_safe_fallback"))
	charged, err := repo.CompleteGoodPutVideoJob(ctx, goodPut.ID, 4)
	require.NoError(t, err)
	require.True(t, charged)
	assertWorkBuddyTestWallet(t, user.ID, 2.4, 0)
	var receipt string
	var debit float64
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT state,receipt,charged_amount FROM video_studio_jobs WHERE user_id=$1 AND id=$2`, user.ID, studioID).Scan(&state, &receipt, &debit))
	require.Equal(t, "completed", state)
	require.Equal(t, publicID, receipt)
	require.InDelta(t, .60, debit, 1e-8)
}

func TestWorkBuddyVideoKlingSettlesQuoteAndOwnsReceipt(t *testing.T) {
	ctx := t.Context()
	client := testEntClient(t)
	repo := (&usageBillingRepository{db: integrationDB}).WorkBuddyVideoJobs()
	group := mustCreateGroup(t, client, &service.Group{Name: "Kling " + uuid.NewString(), Platform: service.PlatformOpenAI, IsExclusive: true})
	account := mustCreateAccount(t, client, &service.Account{Name: "Kling relay " + uuid.NewString(), Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey})
	user := mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.com", PasswordHash: "hash", Balance: 3})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID, GroupID: &group.ID, Key: "sk-" + uuid.NewString(), Name: "Kling", Quota: 3})
	job := service.DurableVideoJob{ID: uuid.NewString(), UserID: user.ID, APIKeyID: key.ID, GroupID: group.ID,
		AccountID: account.ID, Model: service.KlingVideoModel, Seconds: 5, HoldAmount: 1.60, ReferenceAmount: 1.60,
		Multiplier: 1, Currency: "USD", Resolution: "720p", RelayOrigin: testWorkBuddyRelayOrigin}
	require.NoError(t, repo.ReserveVideoJob(ctx, job, false))
	assertWorkBuddyTestWallet(t, user.ID, 1.4, 1.6)
	id := "vjob_" + uuid.NewString()
	require.NoError(t, repo.AttachVideoReceipt(ctx, job.ID, id, "123-WandVideo-verified"))
	require.Error(t, repo.AttachVideoReceipt(ctx, job.ID, id, "123-WandVideo-other"))
	bound, err := repo.FindVideoJob(ctx, id, user.ID, key.ID, group.ID)
	require.NoError(t, err)
	require.Equal(t, account.ID, bound.AccountID)
	require.Equal(t, testWorkBuddyRelayOrigin, bound.RelayOrigin)
	for _, owner := range [][3]int64{{user.ID + 1, key.ID, group.ID}, {user.ID, key.ID + 1, group.ID}, {user.ID, key.ID, group.ID + 1}} {
		absent, err := repo.FindVideoJob(ctx, id, owner[0], owner[1], owner[2])
		require.NoError(t, err)
		require.Nil(t, absent)
	}
	applied, err := repo.CompleteWorkBuddyVideoJob(ctx, job.ID, 6)
	require.NoError(t, err)
	require.False(t, applied)
	assertWorkBuddyTestWallet(t, user.ID, 1.4, 1.6)
	var contenders errgroup.Group
	for range 2 {
		contenders.Go(func() error { _, err := repo.CompleteWorkBuddyVideoJob(ctx, job.ID, 5); return err })
	}
	require.NoError(t, contenders.Wait())
	assertWorkBuddyTestWallet(t, user.ID, 1.4, 0)
	var count int
	var charged float64
	var duration sql.NullInt64
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(actual_cost),0),MAX(video_duration_seconds) FROM usage_logs WHERE api_key_id=$1 AND model=$2`, key.ID, job.Model).Scan(&count, &charged, &duration))
	require.Equal(t, 1, count)
	require.InDelta(t, 1.60, charged, 1e-8)
	require.Equal(t, sql.NullInt64{Int64: 5, Valid: true}, duration)
}

func TestWorkBuddyVideoUnacknowledgedHoldBlocksStandby(t *testing.T) {
	ctx := t.Context()
	client := testEntClient(t)
	repo := &usageBillingRepository{db: integrationDB}
	workBuddy := repo.WorkBuddyVideoJobs()
	group := mustCreateGroup(t, client, &service.Group{Name: "H3 uncertain " + uuid.NewString(), Platform: service.PlatformOpenAI})
	account := mustCreateAccount(t, client, &service.Account{Name: "H3 uncertain relay " + uuid.NewString(), Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey})
	user := mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.com", PasswordHash: "hash", Balance: 2})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID, GroupID: &group.ID, Key: "sk-" + uuid.NewString(), Name: "H3"})
	job := service.DurableVideoJob{ID: uuid.NewString(), UserID: user.ID, APIKeyID: key.ID, GroupID: group.ID,
		AccountID: account.ID, Model: service.GoodPutH3Model, Seconds: 5, HoldAmount: .75, ReferenceAmount: .75,
		Multiplier: 1, Currency: "USD", Resolution: "720p", RelayOrigin: testWorkBuddyRelayOrigin}
	require.NoError(t, workBuddy.ReserveVideoJob(ctx, job, true))
	_, err := integrationDB.ExecContext(ctx, `UPDATE workbuddy_video_jobs SET next_poll_at=NOW() WHERE id=$1`, job.ID)
	require.NoError(t, err)
	claimed, err := workBuddy.ClaimVideoJob(ctx)
	require.NoError(t, err)
	require.Equal(t, "review", claimed.State)
	require.Empty(t, claimed.NativeID)
	applied, err := workBuddy.ReleaseWorkBuddyVideoForFallback(ctx, job.ID)
	require.NoError(t, err)
	require.False(t, applied)
	job.ID = uuid.NewString()
	require.ErrorIs(t, repo.ReserveVideoJob(ctx, job, true), service.ErrGoodPutVideoLimit)
	assertWorkBuddyTestWallet(t, user.ID, 1.25, .75)
}

func assertWorkBuddyTestWallet(t *testing.T, userID int64, balance, frozen float64) {
	t.Helper()
	assertVideoTestWallet(t, integrationDB, userID, balance, frozen)
}

func assertVideoTestWallet(t *testing.T, db *sql.DB, userID int64, balance, frozen float64) {
	t.Helper()
	var b, f float64
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT balance,frozen_balance FROM users WHERE id=$1`, userID).Scan(&b, &f))
	require.InDelta(t, balance, b, 1e-8)
	require.InDelta(t, frozen, f, 1e-8)
}
