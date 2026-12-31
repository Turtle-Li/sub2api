//go:build unit

package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type walletPoolTestAccountRepo struct {
	schedulerTestOpenAIAccountRepo
	byID map[int64]*Account
}

func (r walletPoolTestAccountRepo) GetByID(_ context.Context, id int64) (*Account, error) {
	if acc, ok := r.byID[id]; ok {
		copied := *acc
		return &copied, nil
	}
	for i := range r.accounts {
		if r.accounts[i].ID == id {
			copied := r.accounts[i]
			return &copied, nil
		}
	}
	return nil, nil
}

func (r walletPoolTestAccountRepo) GetByIDs(_ context.Context, ids []int64) ([]*Account, error) {
	out := make([]*Account, 0, len(ids))
	for _, id := range ids {
		if acc, ok := r.byID[id]; ok {
			copied := *acc
			out = append(out, &copied)
		}
	}
	return out, nil
}

func TestOpenAIImageWalletAccountsPoolMergesForUnifiedGroupOnly(t *testing.T) {
	groupID := int64(45)
	otherGroupID := int64(6)

	directAcc := Account{
		ID:          251,
		Name:        "rainflow",
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Credentials: map[string]any{
			"api_key":       "sk-direct",
			"model_mapping": map[string]any{"gpt-image-2": "gpt-image-2"},
		},
	}
	walletGPT := Account{
		ID:          249,
		Name:        "gpt-26",
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Credentials: map[string]any{
			"api_key":       "sk-249",
			"model_mapping": map[string]any{"gpt-image-2.6-sunburst": "gpt-image-2.6-sunburst"},
		},
	}
	walletMuse := Account{
		ID:          227,
		Name:        "muse",
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Credentials: map[string]any{
			"api_key":       "sk-227",
			"model_mapping": map[string]any{"muse-image": "muse-image"},
		},
	}
	walletGemini := Account{
		ID:          3,
		Name:        "gemini",
		Platform:    PlatformGemini,
		Type:        AccountTypeOAuth,
		Status:      StatusActive,
		Schedulable: true,
	}

	repo := walletPoolTestAccountRepo{
		schedulerTestOpenAIAccountRepo: schedulerTestOpenAIAccountRepo{accounts: []Account{directAcc}},
		byID: map[int64]*Account{
			249: &walletGPT,
			227: &walletMuse,
			3:   &walletGemini,
		},
	}
	svc := &OpenAIGatewayService{accountRepo: repo}

	// Without wallet context: only direct account 251 is seen; 2.6-sunburst is unavailable.
	baseDiag := svc.DiagnoseModelAvailabilityForPlatform(context.Background(), &groupID, "gpt-image-2.6-sunburst", PlatformOpenAI)
	require.True(t, baseDiag.HasAccountsInPool)
	require.False(t, baseDiag.HasModelSupport)

	// With wallet context matching group 45: merges 249 and 227, skips Gemini account 3.
	walletCtx := WithOpenAIImageWalletAccounts(context.Background(), groupID, []int64{3, 227, 249})
	list, err := svc.listSchedulableAccounts(walletCtx, &groupID, PlatformOpenAI)
	require.NoError(t, err)
	require.Len(t, list, 3)

	walletDiag := svc.DiagnoseModelAvailabilityForPlatform(walletCtx, &groupID, "gpt-image-2.6-sunburst", PlatformOpenAI)
	require.True(t, walletDiag.HasAccountsInPool)
	require.True(t, walletDiag.HasModelSupport)

	museDiag := svc.DiagnoseModelAvailabilityForPlatform(walletCtx, &groupID, "muse-image", PlatformOpenAI)
	require.True(t, museDiag.HasModelSupport)

	// Non-matching group must NEVER inherit group 45's wallet accounts.
	otherList, err := svc.listSchedulableAccounts(walletCtx, &otherGroupID, PlatformOpenAI)
	require.NoError(t, err)
	require.Len(t, otherList, 1)
	require.Equal(t, int64(251), otherList[0].ID)

	// Scheduling group membership check must accept wallet pool accounts only for the matching group.
	walletGPTWithOtherGroup := walletGPT
	walletGPTWithOtherGroup.GroupIDs = []int64{6}
	require.False(t, svc.openAIAccountMatchesSchedulingGroupCtx(context.Background(), &walletGPTWithOtherGroup, &groupID))
	require.True(t, svc.openAIAccountMatchesSchedulingGroupCtx(walletCtx, &walletGPTWithOtherGroup, &groupID))
	require.True(t, svc.openAIAccountMatchesSchedulingGroupCtx(walletCtx, &walletGPTWithOtherGroup, &otherGroupID))
	otherUnbound := walletMuse
	otherUnbound.GroupIDs = []int64{27}
	require.True(t, svc.openAIAccountMatchesSchedulingGroupCtx(walletCtx, &otherUnbound, &groupID))
	require.False(t, svc.openAIAccountMatchesSchedulingGroupCtx(walletCtx, &otherUnbound, &otherGroupID))

	// Production path (schedulerSnapshot != nil): DB recheck must pass wallet account #249
	// for matching group 45 even when #249 only belongs to group 6 or no group in DB,
	// and must still reject it when wallet context is absent or group does not match.
	prodRepo := walletPoolTestAccountRepo{
		schedulerTestOpenAIAccountRepo: schedulerTestOpenAIAccountRepo{accounts: []Account{directAcc}},
		byID: map[int64]*Account{
			249: &walletGPTWithOtherGroup,
			227: &otherUnbound,
		},
	}
	prodSvc := &OpenAIGatewayService{
		accountRepo:       prodRepo,
		schedulerSnapshot: &SchedulerSnapshotService{},
	}
	require.Nil(t, prodSvc.recheckSelectedOpenAIAccountFromDB(context.Background(), &walletGPTWithOtherGroup, &groupID, PlatformOpenAI, "gpt-image-2.6-sunburst", false, ""))
	rechecked := prodSvc.recheckSelectedOpenAIAccountFromDB(walletCtx, &walletGPTWithOtherGroup, &groupID, PlatformOpenAI, "gpt-image-2.6-sunburst", false, "")
	require.NotNil(t, rechecked)
	require.Equal(t, int64(249), rechecked.ID)
	require.Nil(t, prodSvc.recheckSelectedOpenAIAccountFromDB(walletCtx, &otherUnbound, &otherGroupID, PlatformOpenAI, "muse-image", false, ""))
}

func TestGatewayServiceListSchedulableAccountsByIDsAndPlatform(t *testing.T) {
	accGeminiHigh := Account{ID: 30, Platform: PlatformGemini, Status: StatusActive, Schedulable: true, Priority: 20}
	accGeminiLow := Account{ID: 3, Platform: PlatformGemini, Status: StatusActive, Schedulable: true, Priority: 10}
	accGeminiPaused := Account{ID: 9, Platform: PlatformGemini, Status: StatusActive, Schedulable: false, Priority: 1}
	accOpenAI := Account{ID: 249, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Priority: 1}

	repo := walletPoolTestAccountRepo{
		byID: map[int64]*Account{
			30:  &accGeminiHigh,
			3:   &accGeminiLow,
			9:   &accGeminiPaused,
			249: &accOpenAI,
		},
	}
	gw := &GatewayService{accountRepo: repo}
	got, err := gw.ListSchedulableAccountsByIDsAndPlatform(context.Background(), []int64{30, 249, 9, 3, 3}, PlatformGemini)
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.Equal(t, int64(3), got[0].ID)
	require.Equal(t, int64(30), got[1].ID)
}

func TestAggregatedGroupGeminiRealtimeImageBillingMatchesGroupModelPricing(t *testing.T) {
	litePrice := 0.103488
	proPrice := 0.413952
	gpt26Price := 0.2
	fallback1K := 0.2
	groupID := int64(45)
	group := &Group{
		ID:               groupID,
		Name:             "生图",
		Platform:         PlatformOpenAI,
		SubscriptionType: SubscriptionTypeStandard,
		RateMultiplier:   1.0,
		ImagePrice1K:     &fallback1K,
		ModelPricing: []ChannelModelPricing{
			{
				Platform:    PlatformOpenAI,
				Models:      []string{"gpt-image-2.6-sunburst"},
				BillingMode: BillingModeImage,
				Currency:    "CNY",
				Intervals: []PricingInterval{
					{TierLabel: "1K", PerRequestPrice: &gpt26Price},
				},
			},
			{
				Platform:    PlatformOpenAI,
				Models:      []string{"gemini-3.1-flash-lite-image"},
				BillingMode: BillingModeImage,
				Currency:    "CNY",
				Intervals: []PricingInterval{
					{TierLabel: "1K", PerRequestPrice: &litePrice},
				},
			},
			{
				Platform:    PlatformOpenAI,
				Models:      []string{"gemini-3-pro-image"},
				BillingMode: BillingModeImage,
				Currency:    "CNY",
				Intervals: []PricingInterval{
					{TierLabel: "1K", PerRequestPrice: &proPrice},
				},
			},
		},
	}
	apiKey := &APIKey{
		ID:      205,
		UserID:  1,
		GroupID: &groupID,
		Group:   group,
		User:    &User{ID: 1, Status: StatusActive},
	}

	billingSvc := currencyTestBilling(PricingSettlementCurrencyCNY)
	resolver := NewModelPricingResolver(nil, billingSvc)
	gw := &GatewayService{
		billingService: billingSvc,
		resolver:       resolver,
	}

	// 1x gemini-3.1-flash-lite-image 1K -> exact CNY 0.103488 from group 45 model_pricing.
	liteCost := gw.calculateRecordUsageCost(context.Background(), &ForwardResult{
		Model:          "gemini-3.1-flash-lite-image",
		UpstreamModel:  "gemini-3.1-flash-lite-image",
		ImageEndpoint:  true,
		ImageCount:     1,
		ImageSize:      ImageBillingSize1K,
		ImageInputSize: ImageBillingSize1K,
	}, apiKey, "gemini-3.1-flash-lite-image", 1.0, 1.0, group.CreatedAt)
	finalizeUsageCurrency(liteCost, apiKey, false)
	require.NotNil(t, liteCost)
	require.Equal(t, PricingSettlementCurrencyCNY, costCurrency(liteCost))
	require.InDelta(t, 0.103488, liteCost.ActualCost, 1e-9)

	// 2x gemini-3-pro-image 1K -> exact CNY 0.827904.
	proCost := gw.calculateRecordUsageCost(context.Background(), &ForwardResult{
		Model:          "gemini-3-pro-image",
		UpstreamModel:  "gemini-3-pro-image",
		ImageEndpoint:  true,
		ImageCount:     2,
		ImageSize:      ImageBillingSize1K,
		ImageInputSize: ImageBillingSize1K,
	}, apiKey, "gemini-3-pro-image", 1.0, 1.0, group.CreatedAt)
	finalizeUsageCurrency(proCost, apiKey, false)
	require.NotNil(t, proCost)
	require.Equal(t, PricingSettlementCurrencyCNY, costCurrency(proCost))
	require.InDelta(t, 0.827904, proCost.ActualCost, 1e-9)

	// 1x gpt-image-2.6-sunburst 1K via OpenAI realtime image path -> exact CNY 0.20 (not divided by FX again).
	openAIGW := &OpenAIGatewayService{
		billingService: billingSvc,
		resolver:       resolver,
	}
	gptCost := openAIGW.calculateOpenAIImageCost(context.Background(), "gpt-image-2.6-sunburst", apiKey, &OpenAIForwardResult{
		Model:         "gpt-image-2.6-sunburst",
		ImageEndpoint: true,
		ImageCount:    1,
		ImageSize:     ImageBillingSize1K,
	}, 1.0)
	finalizeUsageCurrency(gptCost, apiKey, false)
	require.NotNil(t, gptCost)
	require.Equal(t, PricingSettlementCurrencyCNY, costCurrency(gptCost))
	require.InDelta(t, 0.2, gptCost.ActualCost, 1e-9)
	require.InDelta(t, 0.2/6.75, accountQuotaBasis(gptCost), 1e-9)
}

func TestOpenAIImageWalletDiagnosisDoesNotPolluteSharedSnapshotCache(t *testing.T) {
	groupID := int64(45)
	directAcc := Account{
		ID:          251,
		Name:        "rainflow",
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Credentials: map[string]any{
			"api_key":       "sk-direct",
			"model_mapping": map[string]any{"gpt-image-2": "gpt-image-2"},
		},
	}
	walletGPT := Account{
		ID:          249,
		Name:        "gpt-26",
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Credentials: map[string]any{
			"api_key":       "sk-249",
			"model_mapping": map[string]any{"gpt-image-2.6-sunburst": "gpt-image-2.6-sunburst"},
		},
	}

	repo := walletPoolTestAccountRepo{
		schedulerTestOpenAIAccountRepo: schedulerTestOpenAIAccountRepo{accounts: []Account{directAcc}},
		byID:                           map[int64]*Account{249: &walletGPT},
	}
	svc := &OpenAIGatewayService{accountRepo: repo, cfg: testConfig()}
	svc.modelAvailabilityDiagCache.ttl = time.Minute

	walletCtx := WithOpenAIImageWalletAccounts(context.Background(), groupID, []int64{249})

	// 1. Wallet-scoped diagnosis succeeds and must not poison the shared cache.
	walletDiag := svc.DiagnoseModelAvailabilityForPlatform(walletCtx, &groupID, "gpt-image-2.6-sunburst", PlatformOpenAI)
	require.True(t, walletDiag.HasAccountsInPool)
	require.True(t, walletDiag.HasModelSupport)

	// 2. Non-wallet caller for the exact same group/model must still see no support.
	baseDiag := svc.DiagnoseModelAvailabilityForPlatform(context.Background(), &groupID, "gpt-image-2.6-sunburst", PlatformOpenAI)
	require.True(t, baseDiag.HasAccountsInPool)
	require.False(t, baseDiag.HasModelSupport, "wallet-scoped diagnosis must not pollute shared snapshot cache")

	// 3. Even after the non-wallet caller populated the shared cache, a wallet caller
	// bypasses the shared cache and resolves live transient cooldowns accurately.
	now := time.Now()
	svc.recordOpenAIAccountModelTransientFailure(&walletGPT, "gpt-image-2.6-sunburst", now)
	svc.recordOpenAIAccountModelTransientFailure(&walletGPT, "gpt-image-2.6-sunburst", now)
	walletCooldownDiag := svc.DiagnoseModelAvailabilityForPlatform(walletCtx, &groupID, "gpt-image-2.6-sunburst", PlatformOpenAI)
	require.True(t, walletCooldownDiag.HasModelSupport)
	require.Greater(t, walletCooldownDiag.RetryAfterSeconds, 0, "wallet diagnosis must resolve live transient cooldowns")
}

type failingWalletLookupAccountRepo struct {
	*mockAccountRepoForPlatform
	getByIDsErr error
}

func (r failingWalletLookupAccountRepo) GetByIDs(_ context.Context, _ []int64) ([]*Account, error) {
	return nil, r.getByIDsErr
}

func TestOpenAIImageWalletLookupErrorFailsConservativelyInDiagnostics(t *testing.T) {
	groupID := int64(45)
	channelSvc := newTestChannelService(makeStandardRepo(Channel{
		ID:                 1,
		Status:             StatusActive,
		GroupIDs:           []int64{groupID},
		RestrictModels:     true,
		BillingModelSource: BillingModelSourceUpstream,
		ModelPricing: []ChannelModelPricing{
			{Platform: PlatformOpenAI, Models: []string{"allowed-image-model"}},
		},
	}, map[int64]string{groupID: PlatformOpenAI}))

	repo := failingWalletLookupAccountRepo{
		mockAccountRepoForPlatform: &mockAccountRepoForPlatform{
			accounts: []Account{
				{
					ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
					AccountGroups: []AccountGroup{{GroupID: groupID}},
					Credentials:   map[string]any{"model_mapping": map[string]any{"gpt-image-2.6-sunburst": "blocked-image-model"}},
				},
			},
			accountsByID: map[int64]*Account{},
		},
		getByIDsErr: errors.New("db temporarily unavailable"),
	}
	svc := &OpenAIGatewayService{
		accountRepo:    repo,
		channelService: channelSvc,
		cfg:            testConfig(),
	}
	walletCtx := WithOpenAIImageWalletAccounts(context.Background(), groupID, []int64{249})

	require.True(t, svc.hasPersistentUnrestrictedOpenAIModelCapableAccount(
		walletCtx, &groupID, PlatformOpenAI, "gpt-image-2.6-sunburst", false,
		OpenAIEndpointCapabilityChatCompletions, "", OpenAIUpstreamTransportAny,
	), "wallet lookup DB error must return true conservatively so callers never flip into a false 404")

	diag := svc.DiagnoseModelAvailabilityForPlatform(walletCtx, &groupID, "gpt-image-2.6-sunburst", PlatformOpenAI)
	require.True(t, diag.HasAccountsInPool)
	require.True(t, diag.HasModelSupport, "wallet lookup DB error in availability diagnosis must fall back conservatively to 503")
}
