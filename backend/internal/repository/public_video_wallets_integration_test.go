//go:build integration

package repository

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestPublishedVideoWalletsReserveWithoutPerUserGrants(t *testing.T) {
	ctx := t.Context()
	client := testEntClient(t)
	r := &usageBillingRepository{db: integrationDB}
	for _, tc := range []struct {
		model string
		table videoJobTable
		price float64
	}{
		{service.GoodPutWanVideoModel, goodPutVideoTable, 3.35}, {service.KlingVideoModel, workBuddyVideoTable, 1.80},
	} {
		t.Run(tc.model, func(t *testing.T) {
			ledger := videoJobLedger{r, tc.table}
			g := mustCreateGroup(t, client, &service.Group{Name: uuid.NewString(), Platform: service.PlatformOpenAI, SubscriptionType: service.SubscriptionTypeStandard})
			a := mustCreateAccount(t, client, &service.Account{Name: uuid.NewString(), Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey})
			u := mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.com", PasswordHash: "fixture", Balance: 20})
			k := mustCreateApiKey(t, client, &service.APIKey{UserID: u.ID, GroupID: &g.ID, Key: "sk-" + uuid.NewString(), Name: "fixture", Quota: 20})
			setModels := func(models string) {
				t.Helper()
				_, err := integrationDB.ExecContext(ctx, `UPDATE groups SET allow_image_generation=true,models_list_config=$2::jsonb WHERE id=$1`, g.ID, models)
				require.NoError(t, err)
			}
			setModels(`{"enabled":true,"models":["` + tc.model + `"]}`)
			job := service.DurableVideoJob{ID: uuid.NewString(), UserID: u.ID, GroupID: g.ID, AccountID: a.ID, APIKeyID: k.ID, Model: tc.model, Seconds: 5, Resolution: "720p", HoldAmount: tc.price, ReferenceAmount: tc.price, Multiplier: 1, Currency: "CNY", RelayOrigin: testWorkBuddyRelayOrigin}
			require.ErrorIs(t, ledger.ReserveVideoJob(ctx, job, false), service.ErrGoodPutVideoGroup)
			setModels(`{"enabled":true,"models":["` + tc.model + `","gpt-5.4"]}`)
			require.ErrorIs(t, ledger.ReserveVideoJob(ctx, job, true), service.ErrGoodPutVideoGroup)
			setModels(`{"enabled":true,"models":["` + tc.model + `","seedance-2.5","seedance-2.6","kling-4.5"]}`)
			ids, err := (&apiKeyRepository{sql: integrationDB}).VideoStudioGroupIDs(ctx, u.ID)
			require.NoError(t, err)
			require.Contains(t, ids, g.ID)
			require.NoError(t, ledger.ReserveVideoJob(ctx, job, true))
			assertWorkBuddyTestWallet(t, u.ID, 20-tc.price, tc.price)
			_, err = ledger.FinishVideoJob(ctx, job.ID, "failed")
			require.NoError(t, err)
			assertWorkBuddyTestWallet(t, u.ID, 20, 0)
			job.ID, job.APIKeyID, job.StudioRequestID = uuid.NewString(), 0, uuid.NewString()
			_, err = integrationDB.ExecContext(ctx, `INSERT INTO video_studio_jobs(user_id,id,api_key_id,group_id,model,seconds,size,fingerprint) VALUES($1,$2,0,$3,$4,5,'1280x720','fixture')`, u.ID, job.StudioRequestID, g.ID, tc.model)
			require.NoError(t, err)
			_, err = integrationDB.ExecContext(ctx, `UPDATE users SET restrict_public_groups=true WHERE id=$1`, u.ID)
			require.NoError(t, err)
			require.ErrorIs(t, ledger.ReserveVideoJob(ctx, job, true), service.ErrGoodPutVideoGroup)
			assertWorkBuddyTestWallet(t, u.ID, 20, 0)
			_, err = integrationDB.ExecContext(ctx, `UPDATE users SET restrict_public_groups=false WHERE id=$1`, u.ID)
			require.NoError(t, err)
			require.NoError(t, ledger.ReserveVideoJob(ctx, job, true))
			assertWorkBuddyTestWallet(t, u.ID, 20-tc.price, tc.price)
		})
	}
}

func TestVideoStudioFutureModelsAllowOnlyExistingTargets(t *testing.T) {
	ctx := t.Context()
	client := testEntClient(t)
	u := mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.com", PasswordHash: "fixture"})
	g := mustCreateGroup(t, client, &service.Group{Name: uuid.NewString(), Platform: service.PlatformOpenAI, SubscriptionType: service.SubscriptionTypeStandard})
	store := &apiKeyRepository{sql: integrationDB}
	setModels := func(models string, listed bool) {
		t.Helper()
		_, err := integrationDB.ExecContext(ctx, `UPDATE groups SET allow_image_generation=true,is_exclusive=false,models_list_config=$2::jsonb WHERE id=$1`, g.ID, `{"enabled":true,"models":`+models+`}`)
		require.NoError(t, err)
		ids, err := store.VideoStudioGroupIDs(ctx, u.ID)
		require.NoError(t, err)
		if listed {
			require.Contains(t, ids, g.ID)
		} else {
			require.NotContains(t, ids, g.ID)
		}
	}
	check := func(table videoJobTable, model string, allowed bool) {
		t.Helper()
		tx, err := integrationDB.BeginTx(ctx, nil)
		require.NoError(t, err)
		defer tx.Rollback()
		ledger := videoJobLedger{&usageBillingRepository{db: integrationDB}, table}
		job := service.DurableVideoJob{UserID: u.ID, GroupID: g.ID, Model: model}
		if table == ccVideoTable {
			job.Lane = service.VideoLaneCC
		}
		err = ledger.checkStudioReservation(ctx, tx, job)
		if allowed {
			require.NoError(t, err, model)
		} else {
			require.ErrorIs(t, err, service.ErrGoodPutVideoGroup, model)
		}
	}
	setModels(`["seedance-2.6"]`, false)
	check(ccVideoTable, service.CCVideoModel, false)
	setModels(`["seedance-2.5","seedance-2.6"]`, true)
	check(ccVideoTable, service.CCVideoModel, true)
	check(ccVideoTable, service.CCVideoKling45Model, false)
	setModels(`["seedance-2.5","wan/wan3.0-video","kling-4.5","seedance-2.6","minimax/h3","muse-video","kling-video-v3"]`, true)
	check(ccVideoTable, service.CCVideoModel, true)
	check(ccVideoTable, service.CCVideoKling45Model, true)
	check(goodPutVideoTable, service.GoodPutWanVideoModel, true)
	check(goodPutVideoTable, service.GoodPutH3Model, true)
	check(museStudioVideoTable, service.MuseVideoModel, true)
	check(workBuddyVideoTable, service.KlingVideoModel, true)
	setModels(`["seedance-2.5","gpt-5.4"]`, false)
	check(ccVideoTable, service.CCVideoModel, false)
	setModels(`["seedance-2.5","kimi-k2"]`, false)
	check(ccVideoTable, service.CCVideoModel, false)
	setModels(`["seedance-2.5","muse-image"]`, false)
	check(ccVideoTable, service.CCVideoModel, false)
	setModels(`["seedance-2.0-mini"]`, false)
	check(ccVideoTable, service.HiAPISeedanceMiniModel, false)
	setModels(`["seedance-2.0-mini","seedance-2.6"]`, false)
	check(ccVideoTable, service.HiAPISeedanceMiniModel, false)
}
