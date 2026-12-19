//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestFixedMonthlyReset_ShortMonthAndLeapYearClamping(t *testing.T) {
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	require.NoError(t, err)

	// Day 31 in non-leap year 2026: Jan 31 -> Feb 28 -> Mar 31 -> Apr 30
	jan31 := time.Date(2026, time.January, 31, 0, 0, 0, 0, shanghai)
	require.Equal(t,
		time.Date(2026, time.February, 28, 0, 0, 0, 0, shanghai),
		nextFixedMonthlyReset(31, 0, shanghai, jan31),
	)
	feb28 := time.Date(2026, time.February, 28, 0, 0, 0, 0, shanghai)
	require.Equal(t,
		time.Date(2026, time.March, 31, 0, 0, 0, 0, shanghai),
		nextFixedMonthlyReset(31, 0, shanghai, feb28),
	)
	mar31 := time.Date(2026, time.March, 31, 0, 0, 0, 0, shanghai)
	require.Equal(t,
		time.Date(2026, time.April, 30, 0, 0, 0, 0, shanghai),
		nextFixedMonthlyReset(31, 0, shanghai, mar31),
	)

	// Leap year 2028: Jan 31 -> Feb 29 -> Mar 31
	jan31Leap := time.Date(2028, time.January, 31, 0, 0, 0, 0, shanghai)
	require.Equal(t,
		time.Date(2028, time.February, 29, 0, 0, 0, 0, shanghai),
		nextFixedMonthlyReset(31, 0, shanghai, jan31Leap),
	)

	// lastFixedMonthlyReset on Mar 15 (non-leap) with day=31 -> Feb 28
	mar15 := time.Date(2026, time.March, 15, 12, 0, 0, 0, shanghai)
	require.Equal(t,
		time.Date(2026, time.February, 28, 0, 0, 0, 0, shanghai),
		lastFixedMonthlyReset(31, 0, shanghai, mar15),
	)

	// Day 1, 00:00 Asia/Shanghai
	dec19 := time.Date(2026, time.December, 19, 23, 0, 0, 0, shanghai)
	require.Equal(t,
		time.Date(2027, time.January, 1, 0, 0, 0, 0, shanghai),
		nextFixedMonthlyReset(1, 0, shanghai, dec19),
	)
	require.Equal(t,
		time.Date(2026, time.December, 1, 0, 0, 0, 0, shanghai),
		lastFixedMonthlyReset(1, 0, shanghai, dec19),
	)
}

func TestValidateQuotaResetConfig_MonthlyAndCurrency(t *testing.T) {
	require.NoError(t, ValidateQuotaResetConfig(map[string]any{
		"quota_currency":           "CNY",
		"quota_monthly_reset_mode": "fixed",
		"quota_monthly_reset_day":  1,
		"quota_monthly_reset_hour": 0,
		"quota_reset_timezone":     "Asia/Shanghai",
	}))
	require.NoError(t, ValidateQuotaResetConfig(map[string]any{
		"quota_currency":           "usd",
		"quota_monthly_reset_mode": "rolling",
		"quota_monthly_reset_day":  31,
		"quota_monthly_reset_hour": 23,
	}))
	require.Error(t, ValidateQuotaResetConfig(map[string]any{"quota_currency": "EUR"}))
	require.Error(t, ValidateQuotaResetConfig(map[string]any{"quota_currency": 123}))
	require.Error(t, ValidateQuotaResetConfig(map[string]any{"quota_monthly_reset_mode": "monthly"}))
	require.Error(t, ValidateQuotaResetConfig(map[string]any{"quota_monthly_reset_day": 0}))
	require.Error(t, ValidateQuotaResetConfig(map[string]any{"quota_monthly_reset_day": 32}))
	require.Error(t, ValidateQuotaResetConfig(map[string]any{"quota_monthly_reset_hour": -1}))
	require.Error(t, ValidateQuotaResetConfig(map[string]any{"quota_monthly_reset_hour": 24}))
}

func TestAccount_MonthlyQuotaLifecycleAndExceeded(t *testing.T) {
	extra := map[string]any{
		"quota_currency":           "cny",
		"quota_monthly_limit":      700.0,
		"quota_monthly_used":       699.0,
		"quota_monthly_start":      time.Now().Add(-60 * 24 * time.Hour).UTC().Format(time.RFC3339),
		"quota_monthly_reset_mode": "fixed",
		"quota_monthly_reset_day":  1,
		"quota_monthly_reset_hour": 0,
		"quota_reset_timezone":     "Asia/Shanghai",
	}
	ComputeQuotaResetAt(extra)
	require.Equal(t, AccountQuotaCurrencyCNY, extra["quota_currency"])
	require.NotEmpty(t, extra["quota_monthly_reset_at"])

	NormalizeFixedQuotaWindows(extra)
	require.Equal(t, 0.0, extra["quota_monthly_used"])

	acc := &Account{
		Type: AccountTypeAPIKey,
		Extra: map[string]any{
			"quota_currency":      "CNY",
			"quota_monthly_limit": 700.0,
			"quota_monthly_used":  700.0,
			"quota_monthly_start": time.Now().Add(-2 * time.Hour).UTC().Format(time.RFC3339),
		},
	}
	require.True(t, acc.HasAnyQuotaLimit())
	require.Equal(t, AccountQuotaCurrencyCNY, acc.GetQuotaCurrency())
	require.Equal(t, "¥", acc.GetQuotaCurrencySymbol())
	require.True(t, acc.IsQuotaExceeded())

	// Rolling 30d expired -> no longer exceeded
	acc.Extra["quota_monthly_start"] = time.Now().Add(-31 * 24 * time.Hour).UTC().Format(time.RFC3339)
	require.True(t, acc.IsMonthlyQuotaPeriodExpired())
	require.False(t, acc.IsQuotaExceeded())
}

func TestBuildUsageBillingCommand_QuotaCurrencyCNYAndFingerprintStability(t *testing.T) {
	policy := PricingCurrencySettings{SettlementCurrency: "CNY", USDToCNYRate: 7.0}

	// Case 1: Gemini CNY settled request ($0.10 USD -> ¥0.70 CNY)
	geminiCost := &CostBreakdown{TotalCost: 0.10, ActualCost: 0.10}
	settleCostWithPolicy(geminiCost, policy)
	require.InDelta(t, 0.70, geminiCost.TotalCost, 1e-9)

	usdAccount := &Account{
		ID: 259, Platform: PlatformGemini, Type: AccountTypeAPIKey,
		Extra: map[string]any{"quota_monthly_limit": 100.0},
	}
	cnyAccount := &Account{
		ID: 259, Platform: PlatformGemini, Type: AccountTypeAPIKey,
		Extra: map[string]any{"quota_currency": "CNY", "quota_monthly_limit": 700.0},
	}
	key := &APIKey{ID: 7, Group: &Group{Platform: PlatformGemini, SubscriptionType: SubscriptionTypeStandard}}

	cmdUSD := buildUsageBillingCommand("req-gemini-1", nil, &postUsageBillingParams{
		Cost: geminiCost, User: &User{ID: 1}, APIKey: key, Account: usdAccount, AccountRateMultiplier: 1,
	})
	cmdCNY := buildUsageBillingCommand("req-gemini-1", nil, &postUsageBillingParams{
		Cost: geminiCost, User: &User{ID: 1}, APIKey: key, Account: cnyAccount, AccountRateMultiplier: 1,
	})

	require.InDelta(t, 0.10, cmdUSD.AccountQuotaCost, 1e-9)
	require.InDelta(t, 0.70, cmdCNY.AccountQuotaCost, 1e-9)
	require.True(t, cmdCNY.AccountQuotaHasMonthlyLimit)
	require.Equal(t, cmdUSD.RequestFingerprint, cmdCNY.RequestFingerprint, "switching quota_currency must not cause fingerprint conflicts")

	// Case 2: OpenAI standard direct-rate group where finalizeUsageCurrency resets settlementRate to 1
	openaiCost := &CostBreakdown{TotalCost: 0.20, ActualCost: 0.20}
	settleCostWithPolicy(openaiCost, policy)
	openaiKey := &APIKey{ID: 8, Group: &Group{Platform: PlatformOpenAI, SubscriptionType: SubscriptionTypeStandard}}
	finalizeUsageCurrency(openaiCost, openaiKey, false)
	require.Equal(t, 1.0, openaiCost.settlementRate)
	require.InDelta(t, 0.20, accountQuotaBasis(openaiCost), 1e-9)

	cmdOpenAICNY := buildUsageBillingCommand("req-openai-1", nil, &postUsageBillingParams{
		Cost: openaiCost, User: &User{ID: 1}, APIKey: openaiKey, Account: cnyAccount, AccountRateMultiplier: 1,
	})
	require.InDelta(t, 1.40, cmdOpenAICNY.AccountQuotaCost, 1e-9)

	// Case 3: Subscription group where subscriptionCost resets settlementCurrency to USD
	subCost := &CostBreakdown{TotalCost: 0.20, ActualCost: 0.20}
	settleCostWithPolicy(subCost, policy)
	finalizeUsageCurrency(subCost, openaiKey, true)
	cmdSubCNY := buildUsageBillingCommand("req-sub-1", nil, &postUsageBillingParams{
		Cost: subCost, User: &User{ID: 1}, APIKey: openaiKey, Account: cnyAccount, AccountRateMultiplier: 1,
		IsSubscriptionBill: true, Subscription: &UserSubscription{ID: 99},
	})
	require.InDelta(t, 1.40, cmdSubCNY.AccountQuotaCost, 1e-9)
}

type fakeAccountQuotaReader struct {
	accounts map[int64]*Account
}

func (f *fakeAccountQuotaReader) GetByID(_ context.Context, id int64) (*Account, error) {
	if acc, ok := f.accounts[id]; ok {
		return acc, nil
	}
	return nil, ErrAccountNotFound
}

func TestBatchImageSettlementService_AccountQuotaCapture(t *testing.T) {
	accountID := int64(259)
	apiKeyID := int64(11)
	studioGroupID := int64(45)
	cnyBilling := NewBillingService(nil, nil)
	cnyBilling.currencyPolicy.Store(PricingCurrencySettings{SettlementCurrency: "CNY", USDToCNYRate: 7.0})
	resolver := &ModelPricingResolver{billingService: cnyBilling}
	pricing := &BatchImageModelPricingResolver{Resolver: resolver}

	// Custom pricing wrapper returning $0.134 USD catalog price while exposing site FX 7.0
	type testCase struct {
		name            string
		account         *Account
		job             *BatchImageJob
		wantQuotaCost   float64
		wantHasMonthly  bool
		wantAccountType string
	}

	cnyAccount := &Account{
		ID: accountID, Platform: PlatformGemini, Type: AccountTypeAPIKey,
		Extra: map[string]any{"quota_currency": "CNY", "quota_monthly_limit": 700.0},
	}
	usdAccount := &Account{
		ID: accountID, Platform: PlatformGemini, Type: AccountTypeAPIKey,
		Extra: map[string]any{"quota_monthly_limit": 100.0},
	}
	noLimitAccount := &Account{
		ID: accountID, Platform: PlatformGemini, Type: AccountTypeAPIKey,
	}

	// Fallback path (no catalog entry in resolver, uses job snapshot) + catalog path
	svcWithFakeCatalog := &BatchImageSettlementService{
		AccountRepo: &fakeAccountQuotaReader{accounts: map[int64]*Account{accountID: cnyAccount}},
		Pricing:     &fakeBatchImagePricingResolver{unitPrice: 0.134}, // $0.134 USD catalog price (fallback FX 6.75)
	}
	// Verify Gemini upstream 50% batch discount applies even for Image Studio jobs
	studioJob := &BatchImageJob{
		BatchID:                 "batch_studio_1",
		UserID:                  1,
		APIKeyID:                new(int64),
		StudioGroupID:           &studioGroupID,
		AccountID:               &accountID,
		Provider:                BatchImageProviderGeminiAPI,
		Model:                   "gemini-3.1-flash-image-preview",
		ImageSize:               "2K",
		SuccessCount:            8,
		BaseUnitPrice:           0.50, // studio retail CNY price (must NOT be used when catalog price exists)
		BatchDiscountMultiplier: 1.0,
		AccountRateMultiplier:   1.0,
		BillableUnitPrice:       0.50,
		PricingSnapshotVersion:  1,
		Currency:                "CNY",
	}
	_, captureStudio, err := svcWithFakeCatalog.prepareAccountQuotaCapture(context.Background(), studioJob, 0.50)
	require.NoError(t, err)
	require.NotNil(t, captureStudio)
	require.InDelta(t, 0.134*0.5*8*6.75, captureStudio.Cost, 1e-8)
	require.True(t, captureStudio.HasMonthlyLimit)
	require.Equal(t, AccountTypeAPIKey, captureStudio.AccountType)

	// Verify fallback snapshot path with real BatchImageModelPricingResolver FX=7.0
	cases := []testCase{
		{
			name:    "cny_account_snapshot_cny",
			account: cnyAccount,
			job: &BatchImageJob{
				BatchID:                 "batch_api_1",
				UserID:                  1,
				APIKeyID:                &apiKeyID,
				AccountID:               &accountID,
				Provider:                BatchImageProviderGeminiAPI,
				Model:                   "unknown-custom-image-model",
				SuccessCount:            8,
				BaseUnitPrice:           0.134 * 7.0, // CNY snapshot
				BatchDiscountMultiplier: 0.5,
				AccountRateMultiplier:   1.0,
				PricingSnapshotVersion:  1,
				Currency:                "CNY",
			},
			wantQuotaCost:   0.134 * 7.0 * 0.5 * 8,
			wantHasMonthly:  true,
			wantAccountType: AccountTypeAPIKey,
		},
		{
			name:    "usd_account_snapshot_cny_converts_back_to_usd",
			account: usdAccount,
			job: &BatchImageJob{
				BatchID:                 "batch_api_2",
				UserID:                  1,
				APIKeyID:                &apiKeyID,
				AccountID:               &accountID,
				Provider:                BatchImageProviderGeminiAPI,
				Model:                   "unknown-custom-image-model",
				SuccessCount:            8,
				BaseUnitPrice:           0.134 * 7.0,
				BatchDiscountMultiplier: 0.5,
				AccountRateMultiplier:   1.0,
				PricingSnapshotVersion:  1,
				Currency:                "CNY",
			},
			wantQuotaCost:   0.134 * 0.5 * 8,
			wantHasMonthly:  true,
			wantAccountType: AccountTypeAPIKey,
		},
		{
			name:    "no_limit_account_skips_quota",
			account: noLimitAccount,
			job: &BatchImageJob{
				BatchID:                 "batch_api_3",
				UserID:                  1,
				APIKeyID:                &apiKeyID,
				AccountID:               &accountID,
				Provider:                BatchImageProviderGeminiAPI,
				Model:                   "unknown-custom-image-model",
				SuccessCount:            8,
				BaseUnitPrice:           0.134 * 7.0,
				BatchDiscountMultiplier: 0.5,
				AccountRateMultiplier:   1.0,
				PricingSnapshotVersion:  1,
				Currency:                "CNY",
			},
			wantQuotaCost: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := &BatchImageSettlementService{
				AccountRepo: &fakeAccountQuotaReader{accounts: map[int64]*Account{accountID: tc.account}},
				Pricing:     pricing,
			}
			_, capture, err := svc.prepareAccountQuotaCapture(context.Background(), tc.job, tc.job.BaseUnitPrice)
			require.NoError(t, err)
			if tc.wantQuotaCost == 0 {
				require.Nil(t, capture)
				return
			}
			require.NotNil(t, capture)
			require.InDelta(t, tc.wantQuotaCost, capture.Cost, 1e-8)
			require.Equal(t, tc.wantHasMonthly, capture.HasMonthlyLimit)
			require.Equal(t, tc.wantAccountType, capture.AccountType)
		})
	}

	// Verify BatchImageBalanceHoldCommand fingerprint ignores AccountQuotaCost
	cmdWithoutQuota := &BatchImageBalanceHoldCommand{
		RequestID: "batch_image_capture:b1", UserID: 1, APIKeyID: 11, BatchID: "b1", HoldAmount: 5, ActualAmount: 2,
	}
	cmdWithQuota := &BatchImageBalanceHoldCommand{
		RequestID: "batch_image_capture:b1", UserID: 1, APIKeyID: 11, BatchID: "b1", HoldAmount: 5, ActualAmount: 2,
		AccountID: 259, AccountType: AccountTypeAPIKey, AccountQuotaCost: 3.752, AccountQuotaHasMonthlyLimit: true,
	}
	cmdWithoutQuota.Normalize()
	cmdWithQuota.Normalize()
	require.Equal(t, cmdWithoutQuota.RequestFingerprint, cmdWithQuota.RequestFingerprint)
}

func TestBalanceNotifyService_MonthlyDimAndCurrencySymbol(t *testing.T) {
	acc := &Account{
		ID: 259, Name: "Gemini Ultra", Platform: PlatformGemini, Type: AccountTypeAPIKey,
		Extra: map[string]any{
			"quota_currency":                      "CNY",
			"quota_monthly_limit":                 700.0,
			"quota_monthly_used":                  620.0,
			"quota_notify_monthly_enabled":        true,
			"quota_notify_monthly_threshold":      100.0,
			"quota_notify_monthly_threshold_type": thresholdTypeFixed,
		},
	}
	dims := buildQuotaDims(acc)
	require.Len(t, dims, 4)
	require.Equal(t, quotaDimMonthly, dims[2].name)
	require.True(t, dims[2].enabled)
	require.Equal(t, 700.0, dims[2].limit)
	require.Equal(t, 600.0, dims[2].resolvedThreshold())

	stateDims := buildQuotaDimsFromState(acc, &AccountQuotaState{MonthlyUsed: 630, MonthlyLimit: 700})
	require.Equal(t, quotaDimMonthly, stateDims[2].name)
	require.Equal(t, 630.0, stateDims[2].currentUsed)

	svc := &BalanceNotifyService{}
	cnyHTML := svc.buildQuotaAlertEmailBody(259, "Gemini Ultra", PlatformGemini, quotaDimLabels[quotaDimMonthly], "¥", 630, 700, 70, "¥100.00", "Sub2API")
	require.Contains(t, cnyHTML, "¥630.00")
	require.Contains(t, cnyHTML, "¥700.00")
	require.Contains(t, cnyHTML, "¥70.00")
	require.Contains(t, cnyHTML, "月限额 / Monthly")

	usdHTML := svc.buildQuotaAlertEmailBody(259, "Gemini Ultra", PlatformGemini, quotaDimLabels[quotaDimMonthly], "$", 90, 100, 10, "$10.00", "Sub2API")
	require.Contains(t, usdHTML, "$90.00")
	require.Contains(t, usdHTML, "$100.00")
}
