package service

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestOpenAIStandbyNormalPool(t *testing.T) {
	const normal, partial int64 = 6, 7
	const native, plus, pro int64 = 20, 101, 202
	account := func(id int64, priority int, groups ...int64) Account {
		return Account{ID: id, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: priority, GroupIDs: groups}
	}
	for _, mode := range []string{"false", "true"} {
		t.Run("advanced="+mode, func(t *testing.T) {
			resetOpenAIAdvancedSchedulerSettingCacheForTest()
			t.Cleanup(resetOpenAIAdvancedSchedulerSettingCacheForTest)
			ctx := context.Background()
			repo := schedulerGroupAwareOpenAIAccountRepo{schedulerTestOpenAIAccountRepo{accounts: []Account{account(native, 0, normal, partial), account(plus, 1, normal, partial), account(pro, 2, normal)}}}
			cache := &schedulerTestGatewayCache{sessionBindings: map[string]int64{"openai:sticky": native}}
			cfg := newSchedulerTestSubscriptionPriorityConfig()
			cfg.RunMode = config.RunModeStandard
			cfg.Gateway.OpenAIStandby = config.OpenAIStandbyConfig{Enabled: true, AccountIDs: []int64{plus, pro}}
			s := &OpenAIGatewayService{cfg: cfg, accountRepo: repo, cache: cache, rateLimitService: newOpenAIAdvancedSchedulerRateLimitService(mode), concurrencyService: NewConcurrencyService(schedulerTestConcurrencyCache{})}
			require.Equal(t, mode == "true", s.isOpenAIAdvancedSchedulerEnabled(ctx))
			for _, kind := range []string{"responses", "images"} {
				t.Run(kind, func(t *testing.T) {
					pick := func(group int64, exclusions ...int64) (int64, error) {
						excluded := make(map[int64]struct{}, len(exclusions))
						for _, id := range exclusions {
							excluded[id] = struct{}{}
						}
						var r *AccountSelectionResult
						var err error
						if kind == "responses" {
							r, _, err = s.SelectAccountWithSchedulerForCapability(ctx, &group, "", "sticky", "gpt-5.1", excluded, OpenAIUpstreamTransportHTTPSSE, OpenAIEndpointCapabilityResponses, false, false, false)
						} else {
							r, _, err = s.SelectAccountWithSchedulerForImages(ctx, &group, "sticky", "gpt-image-1", excluded, OpenAIImagesCapabilityNative)
						}
						if err != nil {
							return 0, err
						}
						require.NotNil(t, r)
						require.NotNil(t, r.Account)
						if r.ReleaseFunc != nil {
							r.ReleaseFunc()
						}
						return r.Account.ID, nil
					}
					first, err := pick(normal)
					require.NoError(t, err)
					require.Contains(t, []int64{plus, pro}, first)
					for _, tc := range [][2]int64{{plus, pro}, {pro, plus}} {
						id, err := pick(normal, tc[0])
						require.NoError(t, err)
						require.Equal(t, tc[1], id)
					}
					_, err = pick(normal, plus, pro)
					require.ErrorIs(t, err, ErrNoAvailableAccounts)
					id, err := pick(partial)
					require.NoError(t, err)
					require.Equal(t, plus, id)
					_, err = pick(partial, plus)
					require.ErrorIs(t, err, ErrNoAvailableAccounts)
				})
			}
			require.Equal(t, native, cache.sessionBindings["openai:sticky"])
			g := int64(normal)
			store := s.getOpenAIWSStateStore()
			require.NoError(t, store.BindResponseAccount(ctx, g, "resp_primary", native, time.Hour))
			id, _, _, _ := s.resolveAccountByPreviousResponseIDForCapability(ctx, &g, "resp_primary", "gpt-5.1", nil, "", false)
			require.Zero(t, id)
			id, err := store.GetResponseAccount(ctx, g, "resp_primary")
			require.NoError(t, err)
			require.Equal(t, native, id)
			idResult, _, err := s.SelectAccountWithScheduler(WithPaidFallbackOnly(ctx), &g, "", "", "gpt-5.1", nil, OpenAIUpstreamTransportAny, false)
			require.Nil(t, idResult)
			require.ErrorIs(t, err, ErrNoAvailableAccounts)
			cfg.Gateway.OpenAIStandby = config.OpenAIStandbyConfig{}
			pool, err := s.listSchedulableAccounts(ctx, &g, PlatformOpenAI)
			require.NoError(t, err)
			require.Len(t, pool, 3)
			require.Equal(t, "openai:sticky", s.openAISessionCacheKey("sticky"))
		})
	}
}

func TestOpenAIStandbyChecksBeforeForward(t *testing.T) {
	cfg := &config.Config{RunMode: config.RunModeStandard}
	cfg.Gateway.OpenAIStandby = config.OpenAIStandbyConfig{Enabled: true, AccountIDs: []int64{101, 202}}
	s := &OpenAIGatewayService{cfg: cfg}
	ctx := context.Background()
	for _, a := range []*Account{nil, {ID: 2, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}, {ID: 101, Platform: PlatformOpenAI, Type: AccountTypeOAuth}, {ID: 202, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Extra: map[string]any{PaidFallbackExtraKey: true}}} {
		_, err := s.Forward(ctx, nil, a, nil)
		require.ErrorIs(t, err, ErrNoAvailableAccounts)
		_, err = s.ForwardImages(ctx, nil, a, nil, nil, "")
		require.ErrorIs(t, err, ErrNoAvailableAccounts)
	}
}
