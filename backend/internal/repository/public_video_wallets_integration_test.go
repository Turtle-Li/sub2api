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
			setModels(`{"enabled":true,"models":["` + tc.model + `","unrelated"]}`)
			require.ErrorIs(t, ledger.ReserveVideoJob(ctx, job, true), service.ErrGoodPutVideoGroup)
			setModels(`{"enabled":true,"models":["` + tc.model + `"]}`)
			require.NoError(t, ledger.ReserveVideoJob(ctx, job, true))
			assertWorkBuddyTestWallet(t, u.ID, 20-tc.price, tc.price)
			_, err := ledger.FinishVideoJob(ctx, job.ID, "failed")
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
