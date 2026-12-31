//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openaivideo"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// sequentialAcquireConcurrencyCache fails the first AcquireAccountSlot call and
// succeeds on the second call deterministically, independent of random candidate order.
type sequentialAcquireConcurrencyCache struct {
	schedulerTestConcurrencyCache
	mu       sync.Mutex
	attempts []int64
	releases []int64
}

func (c *sequentialAcquireConcurrencyCache) AcquireAccountSlot(_ context.Context, accountID int64, _ int, _ string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.attempts = append(c.attempts, accountID)
	return len(c.attempts) >= 2, nil
}

func (c *sequentialAcquireConcurrencyCache) ReleaseAccountSlot(_ context.Context, accountID int64, _ string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.releases = append(c.releases, accountID)
	return nil
}

func TestV0230Merge_WeightedRetryDoesNotRebindRejectedWSCandidate(t *testing.T) {
	ctx := context.Background()
	acc1 := weightedTestAccount(1, 300)
	acc2 := weightedTestAccount(2, 100)
	// Neither API key account supports OpenAI Responses WebSocket transport when WS is disabled for apikey.
	acc1.Type = AccountTypeAPIKey
	acc2.Type = AccountTypeAPIKey
	acc1.Platform = PlatformOpenAI
	acc2.Platform = PlatformOpenAI

	cfg := &config.Config{RunMode: config.RunModeStandard}
	cfg.Gateway.Scheduling.LoadBatchEnabled = false
	cfg.Gateway.OpenAIWS.Enabled = true
	cfg.Gateway.OpenAIWS.APIKeyEnabled = false

	cc := &sequentialAcquireConcurrencyCache{}
	gwCache := &schedulerTestGatewayCache{}
	svc := &OpenAIGatewayService{
		cfg:                cfg,
		accountRepo:        schedulerTestOpenAIAccountRepo{accounts: []Account{*acc1, *acc2}},
		cache:              gwCache,
		concurrencyService: NewConcurrencyService(cc),
	}

	const sessionHash = "http-sticky-session"
	require.NoError(t, svc.setStickySessionAccountID(ctx, nil, sessionHash, 999, time.Hour))

	// Post-#9868: legacy selection filters transport-incompatible candidates before
	// slot acquisition so incompatible accounts never consume slots or overwrite HTTP sticky.
	selection, err := svc.selectAccountWithLoadAwareness(
		ctx, nil, PlatformOpenAI, sessionHash, "gpt-5.4", nil, false, "", "", true, OpenAIUpstreamTransportResponsesWebsocketV2,
	)
	require.Error(t, err)
	require.Nil(t, selection)
	require.Contains(t, err.Error(), "transport_incompatible=2")

	cc.mu.Lock()
	rejectedAttempts := append([]int64(nil), cc.attempts...)
	cc.mu.Unlock()
	require.Empty(t, rejectedAttempts, "transport-incompatible candidates must be filtered before slot acquisition")

	// Defense in depth: bindLegacyStickyCandidate also refuses to rebind an incompatible candidate.
	svc.bindLegacyStickyCandidate(ctx, nil, sessionHash, acc1, OpenAIUpstreamTransportResponsesWebsocketV2, "", "")
	gotSticky, err := svc.getStickySessionAccountID(ctx, nil, sessionHash)
	require.NoError(t, err)
	require.Equal(t, int64(999), gotSticky)

	// With WS enabled on apikey accounts, weighted retry still exercises both candidates and acquires/releases cleanly.
	wsCfg := newSchedulerTestOpenAIWSV2Config()
	wsCfg.Gateway.Scheduling.LoadBatchEnabled = false
	wsAcc1 := weightedTestAccount(1, 300)
	wsAcc2 := weightedTestAccount(2, 100)
	for _, acc := range []*Account{wsAcc1, wsAcc2} {
		acc.Type = AccountTypeAPIKey
		acc.Platform = PlatformOpenAI
		if acc.Extra == nil {
			acc.Extra = map[string]any{}
		}
		acc.Extra["openai_apikey_responses_websockets_v2_enabled"] = true
	}
	wsSvc := &OpenAIGatewayService{
		cfg:                wsCfg,
		accountRepo:        schedulerTestOpenAIAccountRepo{accounts: []Account{*wsAcc1, *wsAcc2}},
		cache:              gwCache,
		concurrencyService: NewConcurrencyService(cc),
	}
	selection, err = wsSvc.selectAccountWithLoadAwareness(
		ctx, nil, PlatformOpenAI, sessionHash, "gpt-5.4", nil, false, "", "", true, OpenAIUpstreamTransportResponsesWebsocketV2,
	)
	require.NoError(t, err)
	require.NotNil(t, selection)
	require.True(t, selection.Acquired)
	selection.ReleaseFunc()

	cc.mu.Lock()
	attempts := append([]int64(nil), cc.attempts...)
	releases := append([]int64(nil), cc.releases...)
	cc.mu.Unlock()

	require.Len(t, attempts, 2, "must exercise both primary candidate and weighted retry candidate")
	require.NotEqual(t, attempts[0], attempts[1], "weighted retry must try a different account")
	require.Equal(t, attempts[1], selection.Account.ID)
	require.Equal(t, []int64{selection.Account.ID}, releases, "acquired retry slot must release cleanly")

	gotSticky, err = svc.getStickySessionAccountID(ctx, nil, sessionHash)
	require.NoError(t, err)
	require.Equal(t, selection.Account.ID, gotSticky)
}

func TestV0230Merge_LegacySchedulerDoesNotRebindStickyOnImageCapabilityMismatch(t *testing.T) {
	previous, _ := openAIAdvancedSchedulerSettingCache.Load().(*cachedOpenAIAdvancedSchedulerSetting)
	t.Cleanup(func() { openAIAdvancedSchedulerSettingCache.Store(previous) })
	openAIAdvancedSchedulerSettingCache.Store(&cachedOpenAIAdvancedSchedulerSetting{
		enabled:   false,
		expiresAt: math.MaxInt64,
	})

	ctx := context.Background()
	gid := int64(612)
	oauthAcc := Account{
		ID:          11,
		Name:        "oauth-only",
		Platform:    PlatformOpenAI,
		Type:        AccountTypeOAuth,
		Status:      StatusActive,
		Schedulable: true,
		Priority:    1,
		Concurrency: 2,
		Credentials: map[string]any{"chatgpt_account_id": "acct_11"},
	}
	apiKeyAcc := Account{
		ID:          22,
		Name:        "apikey-images",
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Priority:    10,
		Concurrency: 2,
		Credentials: map[string]any{"api_key": "sk-test-22"},
	}

	t.Run("oauth rejected by outer image capability preserves existing sticky", func(t *testing.T) {
		cfg := &config.Config{RunMode: config.RunModeStandard}
		cfg.Gateway.Scheduling.LoadBatchEnabled = false
		gwCache := &schedulerTestGatewayCache{}
		svc := &OpenAIGatewayService{
			cfg:                cfg,
			accountRepo:        schedulerTestOpenAIAccountRepo{accounts: []Account{oauthAcc}},
			cache:              gwCache,
			concurrencyService: NewConcurrencyService(schedulerTestConcurrencyCache{acquireResults: map[int64]bool{11: true}}),
		}
		const sessionHash = "img-cap-sticky-only-oauth"
		require.False(t, svc.isOpenAIAdvancedSchedulerEnabled(ctx), "test must run on the legacy scheduler path")
		require.NoError(t, svc.setStickySessionAccountID(ctx, &gid, sessionHash, 777, time.Hour))

		selection, _, err := svc.selectAccountWithScheduler(
			ctx, &gid, "", sessionHash, "gpt-image-1", nil,
			OpenAIUpstreamTransportHTTPSSE, "", OpenAIImagesCapabilityAPIKey,
			false, PlatformOpenAI, false, false,
		)
		require.Error(t, err)
		require.Nil(t, selection)

		gotSticky, stickyErr := svc.getStickySessionAccountID(ctx, &gid, sessionHash)
		require.NoError(t, stickyErr)
		require.Equal(t, int64(777), gotSticky, "rejected OAuth candidate must not overwrite existing sticky")
	})

	t.Run("oauth rejected then valid apikey selected binds apikey to sticky", func(t *testing.T) {
		cfg := &config.Config{RunMode: config.RunModeStandard}
		cfg.Gateway.Scheduling.LoadBatchEnabled = false
		gwCache := &schedulerTestGatewayCache{}
		svc := &OpenAIGatewayService{
			cfg:                cfg,
			accountRepo:        schedulerTestOpenAIAccountRepo{accounts: []Account{oauthAcc, apiKeyAcc}},
			cache:              gwCache,
			concurrencyService: NewConcurrencyService(schedulerTestConcurrencyCache{acquireResults: map[int64]bool{11: true, 22: true}}),
		}
		const sessionHash = "img-cap-sticky-fallback-apikey"
		require.NoError(t, svc.setStickySessionAccountID(ctx, &gid, sessionHash, 777, time.Hour))

		selection, _, err := svc.selectAccountWithScheduler(
			ctx, &gid, "", sessionHash, "gpt-image-1", nil,
			OpenAIUpstreamTransportHTTPSSE, "", OpenAIImagesCapabilityAPIKey,
			false, PlatformOpenAI, false, false,
		)
		require.NoError(t, err)
		require.NotNil(t, selection)
		require.Equal(t, int64(22), selection.Account.ID)
		if selection.ReleaseFunc != nil {
			selection.ReleaseFunc()
		}

		gotSticky, stickyErr := svc.getStickySessionAccountID(ctx, &gid, sessionHash)
		require.NoError(t, stickyErr)
		require.Equal(t, int64(22), gotSticky)
	})
}

func TestV0230Merge_MultiTurnInflightCNYUnitConsistency(t *testing.T) {
	cfg := &config.Config{
		Billing: config.BillingConfig{
			InflightReservation: config.InflightReservationConfig{
				Enabled:          true,
				DefaultMaxTokens: 1000,
			},
		},
	}
	billingSvc := NewBillingService(cfg, nil)
	billingSvc.currencyPolicy.Store(PricingCurrencySettings{
		SettlementCurrency: "CNY",
		USDToCNYRate:       7.2,
	})
	deps := inflightEstimateDeps{
		cfg:     cfg,
		billing: billingSvc,
	}
	gid := int64(88)
	// Non-OpenAI group converts USD pricing to CNY via SettlementFXRate (7.2).
	apiKey := &APIKey{
		ID:      1,
		UserID:  2,
		GroupID: &gid,
		Group: &Group{
			ID:             gid,
			Platform:       PlatformAnthropic,
			RateMultiplier: 1.0,
		},
		User: &User{ID: 2},
	}

	singleReq := InflightEstimateRequest{
		Model:           "claude-sonnet-4-5",
		BodyBytes:       4000,
		MaxTokens:       1000,
		Kind:            InflightEstimateToken,
		Turns:           1,
		ReasoningEffort: "high",
	}
	multiReq := singleReq
	multiReq.Turns = 2
	multiReq.ExtraTurnBodyBytes = 4000

	singleEst, ok := deps.estimate(context.Background(), apiKey, singleReq)
	require.True(t, ok)
	multiEst, ok := deps.estimate(context.Background(), apiKey, multiReq)
	require.True(t, ok)

	// Verify base single-turn estimate is converted to CNY once (~7.2x raw USD), not left in USD or double-converted (~51.84x).
	pricing, err := billingSvc.GetModelPricing("claude-sonnet-4-5")
	require.NoError(t, err)
	rawUSD := 1000*pricing.InputPricePerToken + 1000*pricing.OutputPricePerToken
	expectedSingleCNY := rawUSD * 7.2
	require.InDelta(t, expectedSingleCNY, singleEst, expectedSingleCNY*0.05)
	require.Greater(t, multiEst, singleEst*2.0)
	require.Less(t, multiEst, singleEst*5.0, "multi-turn estimate must not apply CNY FX twice")
}

func TestV0230Merge_MultiTurnUsagePreservesCurrencyAndStatsUSDNormalization(t *testing.T) {
	cfg := &config.Config{}
	billingSvc := NewBillingService(cfg, nil)
	billingSvc.currencyPolicy.Store(PricingCurrencySettings{
		SettlementCurrency: "CNY",
		USDToCNYRate:       7.0,
	})
	gid := int64(99)
	apiKey := &APIKey{
		ID:      10,
		UserID:  20,
		GroupID: &gid,
		Group: &Group{
			ID:             gid,
			Platform:       PlatformAnthropic,
			RateMultiplier: 1.0,
		},
		User: &User{ID: 20},
	}
	svc := &OpenAIGatewayService{
		cfg:            cfg,
		billingService: billingSvc,
	}
	result := &OpenAIForwardResult{
		Model:         "claude-sonnet-4-5",
		UpstreamModel: "claude-sonnet-4-5",
		TurnUsages: []OpenAIUsage{
			{InputTokens: 1000, OutputTokens: 500},
			{InputTokens: 2000, OutputTokens: 500},
		},
	}
	combined, err := svc.calculateOpenAIRecordUsageTokenCostForResult(
		context.Background(),
		result,
		apiKey,
		"claude-sonnet-4-5",
		1.0,
		time.Now(),
		UsageTokens{InputTokens: 3000, OutputTokens: 1000},
		"",
		"",
		nil,
		false,
	)
	require.NoError(t, err)
	require.NotNil(t, combined)
	require.Equal(t, "CNY", combined.settlementCurrency)
	require.InDelta(t, 7.0, combined.settlementRate, 1e-9)

	// Account stats cost with turns must normalize CNY custom rule prices back to USD via pricingCardInUSD.
	inPriceCNY := 7.0e-6   // 7 CNY / 1M tokens == 1 USD / 1M tokens at FX=7.0
	outPriceCNY := 14.0e-6 // 14 CNY / 1M tokens == 2 USD / 1M tokens at FX=7.0
	chRepo := &videoBridgeTestChannelRepo{
		channels: []Channel{{
			ID:       1,
			Status:   StatusActive,
			GroupIDs: []int64{gid},
			AccountStatsPricingRules: []AccountStatsPricingRule{{
				AccountIDs: []int64{77},
				Pricing: []ChannelModelPricing{{
					Models:      []string{"claude-sonnet-4-5"},
					BillingMode: BillingModeToken,
					Currency:    "CNY",
					InputPrice:  &inPriceCNY,
					OutputPrice: &outPriceCNY,
				}},
			}},
		}},
		platforms: map[int64]string{gid: PlatformAnthropic},
	}
	chSvc := NewChannelService(chRepo, nil, nil, nil, nil, nil)
	usageLog := &UsageLog{}
	applyAccountStatsCostWithTurns(
		context.Background(),
		usageLog,
		chSvc,
		billingSvc,
		77,
		gid,
		"claude-sonnet-4-5",
		"claude-sonnet-4-5",
		UsageTokens{InputTokens: 3000, OutputTokens: 1000},
		result.TurnUsages,
		accountQuotaBasis(combined),
		time.Now(),
		false,
		1.0,
	)
	require.NotNil(t, usageLog.AccountStatsCost)
	// Turn 1: 1000*1e-6 + 500*2e-6 = 0.002 USD; Turn 2: 2000*1e-6 + 500*2e-6 = 0.003 USD => 0.005 USD.
	require.InDelta(t, 0.005, *usageLog.AccountStatsCost, 1e-9)
}

func TestV0230Merge_ResolveBalanceTransitionUsesTeamWalletDebited(t *testing.T) {
	newBal := 9.5
	params := &postUsageBillingParams{
		Cost: &CostBreakdown{ActualCost: 5.0},
		User: &User{ID: 1, Balance: 10.0},
	}
	result := &UsageBillingApplyResult{
		NewBalance: &newBal,
		TeamSettlement: &TeamUsageSettlement{
			WalletDebited: 0.5,
		},
	}
	oldBal, gotNew := resolveBalanceTransition(params, result)
	require.InDelta(t, 10.0, oldBal, 1e-9)
	require.InDelta(t, 9.5, gotNew, 1e-9)
}

func TestV0230Merge_StandbyFiltersVideoReadOptIn(t *testing.T) {
	optIn := true
	gid := int64(501)
	acc := Account{
		ID:          101,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeOAuth,
		Status:      StatusActive,
		Schedulable: true,
		GroupIDs:    []int64{gid},
		Credentials: map[string]any{"chatgpt_account_id": "acct_101"},
		Extra:       map[string]any{CodexVideoReadBridgeExtraKey: optIn},
	}
	apiKey := &APIKey{
		ID:      1,
		GroupID: &gid,
		Group:   &Group{ID: gid, Platform: PlatformOpenAI},
	}

	t.Run("standby blocks account opt-in, global flag, and channel override", func(t *testing.T) {
		chRepo := &videoBridgeTestChannelRepo{
			channels: []Channel{{
				ID:       1,
				Status:   StatusActive,
				GroupIDs: []int64{gid},
				FeaturesConfig: map[string]any{
					CodexVideoReadBridgeExtraKey: map[string]any{PlatformOpenAI: true},
				},
			}},
			platforms: map[int64]string{gid: PlatformOpenAI},
		}
		cfg := &config.Config{
			Gateway: config.GatewayConfig{
				CodexVideoReadBridgeEnabled: true,
				OpenAIStandby: config.OpenAIStandbyConfig{
					Enabled:    true,
					AccountIDs: []int64{999},
				},
			},
		}
		svc := &OpenAIGatewayService{
			cfg:            cfg,
			accountRepo:    &videoBridgeTestAccountRepo{accounts: []Account{acc}},
			channelService: NewChannelService(chRepo, nil, nil, nil, nil, nil),
		}
		require.False(t, svc.IsCodexVideoReadBridgeEnabled(context.Background(), nil, apiKey))
		require.False(t, svc.IsCodexVideoReadBridgeEnabled(context.Background(), &acc, apiKey))
		require.False(t, svc.IsCodexVideoReadBridgeEnabledForAPIKey(context.Background(), apiKey))
		require.True(t, svc.OpenAIVideoReadLacksCompatibleCredential(context.Background(), apiKey))
	})

	t.Run("paid_fallback oauth opt-in is excluded from admission and diagnostics", func(t *testing.T) {
		paidOAuth := acc
		paidOAuth.ID = 202
		paidOAuth.Extra = map[string]any{
			CodexVideoReadBridgeExtraKey: true,
			PaidFallbackExtraKey:         true,
		}
		cfg := &config.Config{
			Gateway: config.GatewayConfig{
				CodexVideoReadBridgeEnabled: false,
			},
		}
		svc := &OpenAIGatewayService{
			cfg:         cfg,
			accountRepo: &videoBridgeTestAccountRepo{accounts: []Account{paidOAuth}},
		}
		require.False(t, svc.IsCodexVideoReadBridgeEnabled(context.Background(), &paidOAuth, apiKey))
		require.False(t, svc.IsCodexVideoReadBridgeEnabledForAPIKey(context.Background(), apiKey))
		require.True(t, svc.OpenAIVideoReadLacksCompatibleCredential(context.Background(), apiKey))
		sparkModel, unsupported := svc.OpenAIVideoReadSparkModelUnsupported(context.Background(), apiKey, "gpt-5.3-codex-spark")
		require.False(t, unsupported)
		require.Empty(t, sparkModel)
	})
}

func TestV0230Merge_PerRequestInflightReservationIncludesReasoningEffortAndCurrency(t *testing.T) {
	ctx := context.Background()
	gid := int64(701)

	runCase := func(
		t *testing.T,
		settlementCurrency string,
		usdToCNY float64,
		group *Group,
		pricingCurrency string,
		perRequestPrice float64,
		effortMultipliers map[string]float64,
		reqEffort string,
		finalEffort string,
		turns int,
		expectedReserve float64,
	) {
		t.Helper()
		cfg := &config.Config{
			Billing: config.BillingConfig{
				InflightReservation: config.InflightReservationConfig{
					Enabled: true,
				},
			},
		}
		billingSvc := NewBillingService(cfg, nil)
		billingSvc.currencyPolicy.Store(PricingCurrencySettings{
			SettlementCurrency: settlementCurrency,
			USDToCNYRate:       usdToCNY,
		})
		chRepo := &videoBridgeTestChannelRepo{
			channels: []Channel{{
				ID:       1,
				Status:   StatusActive,
				GroupIDs: []int64{group.ID},
				ModelPricing: []ChannelModelPricing{{
					Platform:                   group.Platform,
					Models:                     []string{"gpt-5.4"},
					BillingMode:                BillingModePerRequest,
					Currency:                   pricingCurrency,
					PerRequestPrice:            &perRequestPrice,
					ReasoningEffortMultipliers: effortMultipliers,
				}},
			}},
			platforms: map[int64]string{group.ID: group.Platform},
		}
		chSvc := NewChannelService(chRepo, nil, nil, nil, nil, nil)
		resolver := NewModelPricingResolver(chSvc, billingSvc)
		deps := inflightEstimateDeps{
			cfg:      cfg,
			billing:  billingSvc,
			resolver: resolver,
		}
		apiKey := &APIKey{
			ID:      1,
			UserID:  2,
			GroupID: &group.ID,
			Group:   group,
			User:    &User{ID: 2},
		}

		est, ok := deps.estimate(ctx, apiKey, InflightEstimateRequest{
			Model:           "gpt-5.4",
			Kind:            InflightEstimateToken,
			Turns:           turns,
			ReasoningEffort: reqEffort,
		})
		require.True(t, ok)
		require.InDelta(t, expectedReserve, est, 1e-9)

		// Compare against final unified billing cost for the actual forwarded effort.
		actualBD, err := billingSvc.CalculateCostUnified(CostInput{
			Ctx:             ctx,
			Model:           "gpt-5.4",
			GroupID:         &group.ID,
			Group:           group,
			RequestCount:    1,
			RateMultiplier:  group.RateMultiplier,
			ReasoningEffort: finalEffort,
			Resolver:        resolver,
		})
		require.NoError(t, err)
		actualWallet := walletCostFromBreakdown(apiKey, actualBD)
		require.GreaterOrEqual(t, est+1e-9, actualWallet, "conservative reservation must cover final per-request debit")
	}

	t.Run("USD per_request with high effort multiplier across multi-turn charges once", func(t *testing.T) {
		group := &Group{ID: gid, Platform: PlatformOpenAI, SubscriptionType: SubscriptionTypeStandard, RateMultiplier: 1.0}
		runCase(t, "USD", 7.0, group, "USD", 1.0, map[string]float64{"high": 3.0}, "high", "high", 3, 3.0)
	})

	t.Run("CNY settlement with authoredInCNY pricing applies effort multiplier without double FX", func(t *testing.T) {
		group := &Group{ID: gid, Platform: PlatformGemini, SubscriptionType: SubscriptionTypeStandard, RateMultiplier: 1.0}
		runCase(t, "CNY", 7.0, group, "CNY", 10.0, map[string]float64{"high": 2.5}, "high", "high", 2, 25.0)
	})

	t.Run("CNY settlement standard OpenAI group USD per_request preserves direct reference rate", func(t *testing.T) {
		group := &Group{ID: gid, Platform: PlatformOpenAI, SubscriptionType: SubscriptionTypeStandard, RateMultiplier: 2.0}
		runCase(t, "CNY", 7.0, group, "USD", 1.0, map[string]float64{"high": 3.0}, "high", "high", 2, 6.0)
	})

	t.Run("CNY settlement standard OpenAI group authoredInCNY preserves CNY authored price", func(t *testing.T) {
		group := &Group{ID: gid, Platform: PlatformOpenAI, SubscriptionType: SubscriptionTypeStandard, RateMultiplier: 1.0}
		runCase(t, "CNY", 7.0, group, "CNY", 10.0, map[string]float64{"high": 3.0}, "high", "high", 2, 30.0)
	})

	t.Run("max effort conservatively covers xhigh multiplier", func(t *testing.T) {
		group := &Group{ID: gid, Platform: PlatformOpenAI, SubscriptionType: SubscriptionTypeStandard, RateMultiplier: 1.0}
		runCase(t, "USD", 7.0, group, "USD", 1.0, map[string]float64{"max": 2.0, "xhigh": 4.0}, "max", "xhigh", 2, 4.0)
	})

	t.Run("raw body minimal effort conservatively covers both minimal and none for per_request and token reservations", func(t *testing.T) {
		rawBody := []byte(`{"model":"gpt-5.4","reasoning":{"effort":"minimal"},"input":[{"role":"user","content":"describe video"}]}`)
		extracted, explicit := VideoReadInflightReasoningEffort(rawBody, "gpt-5.4")
		require.Equal(t, "minimal", extracted)
		require.True(t, explicit)

		group := &Group{ID: gid, Platform: PlatformOpenAI, SubscriptionType: SubscriptionTypeStandard, RateMultiplier: 1.0}
		// Nested reasoning.effort=minimal rewrites to none on Codex video_read -> must cover none=3.0.
		runCase(t, "USD", 7.0, group, "USD", 1.0, map[string]float64{"minimal": 1.0, "none": 3.0}, extracted, "none", 3, 3.0)
		// Top-level/suffix minimal where minimal itself has the higher multiplier -> must not lose minimal=3.0.
		topLevelBody := []byte(`{"model":"gpt-5.4","reasoning_effort":"minimal","input":[{"role":"user","content":"describe video"}]}`)
		topExtracted, topExplicit := VideoReadInflightReasoningEffort(topLevelBody, "gpt-5.4")
		require.Equal(t, "minimal", topExtracted)
		require.True(t, topExplicit)
		runCase(t, "USD", 7.0, group, "USD", 1.0, map[string]float64{"minimal": 3.0, "none": 1.0}, topExtracted, "minimal", 3, 3.0)

		// Also verify token-mode inflight reservation applies the normalized none multiplier (3x).
		cfg := &config.Config{
			Billing: config.BillingConfig{
				InflightReservation: config.InflightReservationConfig{Enabled: true, DefaultMaxTokens: 1000},
			},
		}
		billingSvc := NewBillingService(cfg, nil)
		inPrice := 1e-6
		outPrice := 2e-6
		chRepo := &videoBridgeTestChannelRepo{
			channels: []Channel{{
				ID:       2,
				Status:   StatusActive,
				GroupIDs: []int64{group.ID},
				ModelPricing: []ChannelModelPricing{{
					Platform:                   group.Platform,
					Models:                     []string{"gpt-5.4"},
					BillingMode:                BillingModeToken,
					Currency:                   "USD",
					InputPrice:                 &inPrice,
					OutputPrice:                &outPrice,
					ReasoningEffortMultipliers: map[string]float64{"minimal": 1.0, "none": 3.0},
				}},
			}},
			platforms: map[int64]string{group.ID: group.Platform},
		}
		resolver := NewModelPricingResolver(NewChannelService(chRepo, nil, nil, nil, nil, nil), billingSvc)
		deps := inflightEstimateDeps{cfg: cfg, billing: billingSvc, resolver: resolver}
		apiKey := &APIKey{ID: 1, UserID: 2, GroupID: &group.ID, Group: group, User: &User{ID: 2}}

		estToken, ok := deps.estimate(ctx, apiKey, InflightEstimateRequest{
			Model:           "gpt-5.4",
			BodyBytes:       4000,
			MaxTokens:       1000,
			Kind:            InflightEstimateToken,
			Turns:           1,
			ReasoningEffort: extracted,
		})
		require.True(t, ok)
		actualTokenBD, err := billingSvc.CalculateCostUnified(CostInput{
			Ctx:             ctx,
			Model:           "gpt-5.4",
			GroupID:         &group.ID,
			Group:           group,
			Tokens:          UsageTokens{InputTokens: 1000, OutputTokens: 1000},
			RateMultiplier:  1.0,
			ReasoningEffort: "none",
			Resolver:        resolver,
		})
		require.NoError(t, err)
		require.InDelta(t, actualTokenBD.ActualCost, estToken, 1e-9)
	})

	t.Run("raw body legacy reasoning.mode=pro normalizes to max and conservatively covers xhigh", func(t *testing.T) {
		rawBody := []byte(`{"model":"gpt-5.4","reasoning":{"mode":"pro"},"input":[{"role":"user","content":"describe video"}]}`)
		extracted, explicit := VideoReadInflightReasoningEffort(rawBody, "gpt-5.4")
		require.Equal(t, "max", extracted)
		require.True(t, explicit)

		group := &Group{ID: gid, Platform: PlatformOpenAI, SubscriptionType: SubscriptionTypeStandard, RateMultiplier: 1.0}
		runCase(t, "USD", 7.0, group, "USD", 1.0, map[string]float64{"max": 2.0, "xhigh": 4.0}, extracted, "xhigh", 2, 4.0)

		// Verify token-mode reservation also conservatively covers xhigh (4x) from raw mode=pro body.
		cfg := &config.Config{
			Billing: config.BillingConfig{
				InflightReservation: config.InflightReservationConfig{Enabled: true, DefaultMaxTokens: 1000},
			},
		}
		billingSvc := NewBillingService(cfg, nil)
		inPrice := 1e-6
		outPrice := 2e-6
		chRepo := &videoBridgeTestChannelRepo{
			channels: []Channel{{
				ID:       3,
				Status:   StatusActive,
				GroupIDs: []int64{group.ID},
				ModelPricing: []ChannelModelPricing{{
					Platform:                   group.Platform,
					Models:                     []string{"gpt-5.4"},
					BillingMode:                BillingModeToken,
					Currency:                   "USD",
					InputPrice:                 &inPrice,
					OutputPrice:                &outPrice,
					ReasoningEffortMultipliers: map[string]float64{"max": 2.0, "xhigh": 4.0},
				}},
			}},
			platforms: map[int64]string{group.ID: group.Platform},
		}
		resolver := NewModelPricingResolver(NewChannelService(chRepo, nil, nil, nil, nil, nil), billingSvc)
		deps := inflightEstimateDeps{cfg: cfg, billing: billingSvc, resolver: resolver}
		apiKey := &APIKey{ID: 1, UserID: 2, GroupID: &group.ID, Group: group, User: &User{ID: 2}}

		estToken, ok := deps.estimate(ctx, apiKey, InflightEstimateRequest{
			Model:           "gpt-5.4",
			BodyBytes:       4000,
			MaxTokens:       1000,
			Kind:            InflightEstimateToken,
			Turns:           1,
			ReasoningEffort: extracted,
		})
		require.True(t, ok)
		actualTokenBD, err := billingSvc.CalculateCostUnified(CostInput{
			Ctx:             ctx,
			Model:           "gpt-5.4",
			GroupID:         &group.ID,
			Group:           group,
			Tokens:          UsageTokens{InputTokens: 1000, OutputTokens: 1000},
			RateMultiplier:  1.0,
			ReasoningEffort: "xhigh",
			Resolver:        resolver,
		})
		require.NoError(t, err)
		require.InDelta(t, actualTokenBD.ActualCost, estToken, 1e-9)
	})
}

func TestV0230Merge_MultiTurnServiceTierAuditsStayIndependent(t *testing.T) {
	oauthAcc := &Account{
		ID:       88,
		Platform: PlatformOpenAI,
		Type:     AccountTypeOAuth,
	}

	t.Run("turn 1 OAuth retention policy is not overwritten by normal turn 2", func(t *testing.T) {
		res := &OpenAIForwardResult{
			TurnUsages: []OpenAIUsage{
				{
					HasTurnServiceTier:   true,
					RequestedServiceTier: "priority",
					ObservedServiceTier:  "default",
				},
				{
					HasTurnServiceTier:   true,
					RequestedServiceTier: "priority",
					ObservedServiceTier:  "priority",
				},
			},
		}
		audits, displayTier, hasExplicit := resolveOpenAITurnUsageServiceTiers(oauthAcc, res)
		require.True(t, hasExplicit)
		require.Equal(t, "priority", displayTier)
		require.Len(t, audits, 2)
		require.Equal(t, 1, audits[0].TurnIndex)
		require.NotEmpty(t, audits[0].Resolution.PolicyReason, "turn 1 retention policy must remain visible")
		require.Equal(t, "priority", audits[0].Resolution.Billing)
		require.Equal(t, 2, audits[1].TurnIndex)
		require.Empty(t, audits[1].Resolution.PolicyReason)
		require.False(t, audits[1].Resolution.Downgraded)
	})

	t.Run("turn 1 real downgrade and turn 2 retention do not mix fields across turns", func(t *testing.T) {
		res := &OpenAIForwardResult{
			TurnUsages: []OpenAIUsage{
				{
					HasTurnServiceTier:   true,
					RequestedServiceTier: "priority",
					ObservedServiceTier:  "flex",
				},
				{
					HasTurnServiceTier:   true,
					RequestedServiceTier: "priority",
					ObservedServiceTier:  "default",
				},
			},
		}
		audits, displayTier, hasExplicit := resolveOpenAITurnUsageServiceTiers(oauthAcc, res)
		require.True(t, hasExplicit)
		require.Equal(t, "priority", displayTier)
		require.Len(t, audits, 2)

		// Turn 1: genuine downgrade to flex, no retention policy reason.
		require.Equal(t, 1, audits[0].TurnIndex)
		require.Equal(t, "priority", audits[0].Resolution.Requested)
		require.Equal(t, "flex", audits[0].Resolution.Observed)
		require.Equal(t, "flex", audits[0].Resolution.Billing)
		require.True(t, audits[0].Resolution.Downgraded)
		require.Empty(t, audits[0].Resolution.PolicyReason)

		// Turn 2: OAuth priority->default retention, not marked as flex downgrade.
		require.Equal(t, 2, audits[1].TurnIndex)
		require.Equal(t, "priority", audits[1].Resolution.Requested)
		require.Equal(t, "default", audits[1].Resolution.Observed)
		require.Equal(t, "priority", audits[1].Resolution.Billing)
		require.False(t, audits[1].Resolution.Downgraded)
		require.NotEmpty(t, audits[1].Resolution.PolicyReason)
	})
}

type rectifierDefaultSettingRepo struct {
	SettingRepository
}

func (rectifierDefaultSettingRepo) GetValue(_ context.Context, _ string) (string, error) {
	return "", ErrSettingNotFound
}

func (rectifierDefaultSettingRepo) GetMultiple(_ context.Context, _ []string) (map[string]string, error) {
	return map[string]string{}, nil
}

// countingRectifierUpstream counts every transport call unconditionally at entry
// without re-implementing production disconnect guards, and derives real
// attempt contexts via pkghttputil.NewUpstreamAttemptContext so tests verify both
// service-layer retry suppression and in-flight drain survival authentically.
type countingRectifierUpstream struct {
	calls        atomic.Int32
	defaultDrain time.Duration
	onAttempt    func(attempt int32, attemptCtx context.Context, req *http.Request) (*http.Response, error)
}

func (u *countingRectifierUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	n := u.calls.Add(1)
	drain := u.defaultDrain
	if drain <= 0 {
		drain = 30 * time.Second
	}
	attemptCtx, cancel := pkghttputil.NewUpstreamAttemptContext(req.Context(), drain)
	resp, err := u.onAttempt(n, attemptCtx, req)
	if err != nil {
		cancel()
		return nil, err
	}
	if resp != nil && resp.Body != nil {
		resp.Body = &cancelOnCloseReadCloser{ReadCloser: resp.Body, cancel: cancel}
	} else {
		cancel()
	}
	return resp, nil
}

func (u *countingRectifierUpstream) DoWithTLS(req *http.Request, proxyURL string, accountID int64, accountConcurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxyURL, accountID, accountConcurrency)
}

func TestV0230Merge_AnthropicNonStreamDisconnectSkipsInlineSignatureRetry(t *testing.T) {
	gin.SetMode(gin.TestMode)

	makeSignature400 := func() *http.Response {
		return &http.Response{
			StatusCode: http.StatusBadRequest,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"type":"error","error":{"type":"invalid_request_error","message":"Invalid signature in thinking block"}}`)),
		}
	}
	makeToolSignature400 := func() *http.Response {
		return &http.Response{
			StatusCode: http.StatusBadRequest,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"type":"error","error":{"type":"invalid_request_error","message":"Invalid signature in thinking block near tool_use"}}`)),
		}
	}
	makeBudget400 := func() *http.Response {
		return &http.Response{
			StatusCode: http.StatusBadRequest,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"type":"error","error":{"type":"invalid_request_error","message":"thinking.budget_tokens: Input should be greater than or equal to 1024"}}`)),
		}
	}
	makeOK200 := func() *http.Response {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}, "request-id": []string{"req-ok"}},
			Body:       io.NopCloser(strings.NewReader(`{"id":"msg_ok","type":"message","model":"claude-sonnet-4-5","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":42,"output_tokens":11}}`)),
		}
	}
	sigBody := []byte(`{"model":"claude-sonnet-4-5","stream":false,"max_tokens":1024,"thinking":{"type":"enabled","budget_tokens":512},"messages":[{"role":"assistant","content":[{"type":"thinking","thinking":"step","signature":"bad_sig"},{"type":"tool_use","id":"tu_1","name":"ls","input":{}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu_1","content":"ok"}]}]}`)
	budgetBody := []byte(`{"model":"claude-sonnet-4-5","stream":false,"max_tokens":512,"thinking":{"type":"enabled","budget_tokens":256},"messages":[{"role":"user","content":"solve this"}]}`)

	newTestSvc := func(up HTTPUpstream) (*GatewayService, *Account) {
		cfg := &config.Config{}
		settingSvc := NewSettingService(rectifierDefaultSettingRepo{}, cfg)
		svc := &GatewayService{
			cfg:              cfg,
			httpUpstream:     up,
			settingService:   settingSvc,
			rateLimitService: &RateLimitService{},
		}
		acc := &Account{
			ID:          301,
			Name:        "claude-oauth",
			Platform:    PlatformAnthropic,
			Type:        AccountTypeOAuth,
			Status:      StatusActive,
			Schedulable: true,
			Credentials: map[string]any{"access_token": "tok-test"},
		}
		return svc, acc
	}
	newParsed := func(t *testing.T, body []byte) *ParsedRequest {
		t.Helper()
		parsed, err := ParseGatewayRequest(NewRequestBodyRef(body), PlatformAnthropic)
		require.NoError(t, err)
		return parsed
	}
	waitBarrier := func(t *testing.T, ch <-chan struct{}, label string) {
		t.Helper()
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for %s", label)
		}
	}

	t.Run("connected client still performs inline signature retry", func(t *testing.T) {
		up := &countingRectifierUpstream{
			onAttempt: func(n int32, _ context.Context, _ *http.Request) (*http.Response, error) {
				if n == 1 {
					return makeSignature400(), nil
				}
				return makeOK200(), nil
			},
		}
		svc, acc := newTestSvc(up)
		drainCtx, drain := WithNonStreamDisconnectDrain(context.Background(), 5*time.Second)
		defer drain.Stop()

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil).WithContext(drainCtx)

		res, err := svc.Forward(drainCtx, c, acc, newParsed(t, sigBody))
		require.NoError(t, err)
		require.NotNil(t, res)
		require.Equal(t, int32(2), up.calls.Load(), "connected client should run the inline signature retry")
	})

	t.Run("disconnected non-stream client aborts inline thinking signature retry after first 400", func(t *testing.T) {
		received := make(chan struct{})
		release := make(chan struct{})
		up := &countingRectifierUpstream{
			onAttempt: func(n int32, attemptCtx context.Context, _ *http.Request) (*http.Response, error) {
				if n == 1 {
					close(received)
					select {
					case <-release:
						return makeSignature400(), nil
					case <-attemptCtx.Done():
						return nil, attemptCtx.Err()
					case <-time.After(5 * time.Second):
						return nil, context.DeadlineExceeded
					}
				}
				return makeOK200(), nil
			},
		}
		svc, acc := newTestSvc(up)
		clientCtx, cancelClient := context.WithCancel(context.Background())
		defer cancelClient()
		drainCtx, drain := WithNonStreamDisconnectDrain(clientCtx, 5*time.Second)
		defer drain.Stop()

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil).WithContext(drainCtx)
		parsed := newParsed(t, sigBody)

		done := make(chan error, 1)
		go func() {
			_, err := svc.Forward(drainCtx, c, acc, parsed)
			done <- err
		}()

		waitBarrier(t, received, "first thinking request")
		cancelClient()
		close(release)

		select {
		case err := <-done:
			require.Error(t, err)
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for Forward after client disconnect")
		}
		require.Equal(t, int32(1), up.calls.Load(), "service layer must not issue a second billable retry attempt after client disconnected")
	})

	t.Run("disconnected non-stream client aborts stage-2 tool signature retry", func(t *testing.T) {
		secondReceived := make(chan struct{})
		secondRelease := make(chan struct{})
		up := &countingRectifierUpstream{
			onAttempt: func(n int32, attemptCtx context.Context, _ *http.Request) (*http.Response, error) {
				switch n {
				case 1:
					return makeSignature400(), nil
				case 2:
					close(secondReceived)
					select {
					case <-secondRelease:
						return makeToolSignature400(), nil
					case <-attemptCtx.Done():
						return nil, attemptCtx.Err()
					case <-time.After(5 * time.Second):
						return nil, context.DeadlineExceeded
					}
				default:
					return makeOK200(), nil
				}
			},
		}
		svc, acc := newTestSvc(up)
		clientCtx, cancelClient := context.WithCancel(context.Background())
		defer cancelClient()
		drainCtx, drain := WithNonStreamDisconnectDrain(clientCtx, 5*time.Second)
		defer drain.Stop()

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil).WithContext(drainCtx)
		parsed := newParsed(t, sigBody)

		done := make(chan error, 1)
		go func() {
			_, err := svc.Forward(drainCtx, c, acc, parsed)
			done <- err
		}()

		waitBarrier(t, secondReceived, "stage-1 thinking retry")
		cancelClient()
		close(secondRelease)

		select {
		case err := <-done:
			require.Error(t, err)
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for stage-2 abort")
		}
		require.Equal(t, int32(2), up.calls.Load(), "must not issue stage-2 tool downgrade retry after client disconnected")
	})

	t.Run("disconnected non-stream client aborts inline budget retry", func(t *testing.T) {
		// Control: connected client retries budget_tokens 400 once (calls == 2).
		ctrlUp := &countingRectifierUpstream{
			onAttempt: func(n int32, _ context.Context, _ *http.Request) (*http.Response, error) {
				if n == 1 {
					return makeBudget400(), nil
				}
				return makeOK200(), nil
			},
		}
		ctrlSvc, ctrlAcc := newTestSvc(ctrlUp)
		ctrlCtx, ctrlDrain := WithNonStreamDisconnectDrain(context.Background(), 5*time.Second)
		defer ctrlDrain.Stop()
		recCtrl := httptest.NewRecorder()
		cCtrl, _ := gin.CreateTestContext(recCtrl)
		cCtrl.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil).WithContext(ctrlCtx)
		ctrlRes, err := ctrlSvc.Forward(ctrlCtx, cCtrl, ctrlAcc, newParsed(t, budgetBody))
		require.NoError(t, err)
		require.NotNil(t, ctrlRes)
		require.Equal(t, int32(2), ctrlUp.calls.Load())

		// Disconnected client must skip budget retry (calls == 1).
		received := make(chan struct{})
		release := make(chan struct{})
		up := &countingRectifierUpstream{
			onAttempt: func(n int32, attemptCtx context.Context, _ *http.Request) (*http.Response, error) {
				if n == 1 {
					close(received)
					select {
					case <-release:
						return makeBudget400(), nil
					case <-attemptCtx.Done():
						return nil, attemptCtx.Err()
					case <-time.After(5 * time.Second):
						return nil, context.DeadlineExceeded
					}
				}
				return makeOK200(), nil
			},
		}
		svc, acc := newTestSvc(up)
		clientCtx, cancelClient := context.WithCancel(context.Background())
		defer cancelClient()
		drainCtx, drain := WithNonStreamDisconnectDrain(clientCtx, 5*time.Second)
		defer drain.Stop()

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil).WithContext(drainCtx)
		parsed := newParsed(t, budgetBody)

		done := make(chan error, 1)
		go func() {
			_, err := svc.Forward(drainCtx, c, acc, parsed)
			done <- err
		}()

		waitBarrier(t, received, "first budget request")
		cancelClient()
		close(release)

		select {
		case err := <-done:
			require.Error(t, err)
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for budget retry abort")
		}
		require.Equal(t, int32(1), up.calls.Load(), "must not issue budget retry after client disconnected")
	})

	t.Run("disconnected non-stream client still drains and bills when first in-flight attempt returns 200", func(t *testing.T) {
		received := make(chan struct{})
		release := make(chan struct{})
		up := &countingRectifierUpstream{
			onAttempt: func(_ int32, attemptCtx context.Context, _ *http.Request) (*http.Response, error) {
				close(received)
				select {
				case <-release:
					return makeOK200(), nil
				case <-attemptCtx.Done():
					return nil, attemptCtx.Err()
				case <-time.After(5 * time.Second):
					return nil, context.DeadlineExceeded
				}
			},
		}
		svc, acc := newTestSvc(up)
		clientCtx, cancelClient := context.WithCancel(context.Background())
		defer cancelClient()
		drainCtx, drain := WithNonStreamDisconnectDrain(clientCtx, 5*time.Second)
		defer drain.Stop()

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil).WithContext(drainCtx)
		parsed := newParsed(t, sigBody)

		type fwdRes struct {
			res *ForwardResult
			err error
		}
		done := make(chan fwdRes, 1)
		go func() {
			res, err := svc.Forward(drainCtx, c, acc, parsed)
			done <- fwdRes{res: res, err: err}
		}()

		waitBarrier(t, received, "in-flight 200 request")
		cancelClient()
		// Verify real attempt context remains alive during drain window before releasing upstream.
		select {
		case out := <-done:
			t.Fatalf("Forward returned prematurely on disconnect: res=%v err=%v", out.res, out.err)
		case <-time.After(50 * time.Millisecond):
		}
		close(release)

		select {
		case out := <-done:
			require.NoError(t, out.err)
			require.NotNil(t, out.res)
			require.Equal(t, 42, out.res.Usage.InputTokens)
			require.Equal(t, 11, out.res.Usage.OutputTokens)
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for in-flight 200 drain")
		}
		require.Equal(t, int32(1), up.calls.Load())
	})
}

func TestV0230Merge_AnthropicCompatiblePathsHonorClientStreamDisconnectPolicy(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const anthropicSSE = "event: message_start\n" +
		`data: {"type":"message_start","message":{"id":"msg_compat","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[],"usage":{"input_tokens":55,"output_tokens":0}}}` + "\n\n" +
		"event: content_block_start\n" +
		`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}` + "\n\n" +
		"event: content_block_delta\n" +
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}` + "\n\n" +
		"event: content_block_stop\n" +
		`data: {"type":"content_block_stop","index":0}` + "\n\n" +
		"event: message_delta\n" +
		`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":19}}` + "\n\n" +
		"event: message_stop\n" +
		`data: {"type":"message_stop"}` + "\n\n"

	makeSSEResp := func() *http.Response {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}, "request-id": []string{"req-compat"}},
			Body:       io.NopCloser(strings.NewReader(anthropicSSE)),
		}
	}

	type compatOutcome struct {
		inTokens  int
		outTokens int
		err       error
	}

	type compatPath struct {
		name      string
		nonStream []byte
		streaming []byte
		invoke    func(ctx context.Context, up HTTPUpstream, body []byte) compatOutcome
	}

	paths := []compatPath{
		{
			name:      "GatewayService.ForwardAsChatCompletions",
			nonStream: []byte(`{"model":"claude-sonnet-4-5","stream":false,"messages":[{"role":"user","content":"hello"}]}`),
			streaming: []byte(`{"model":"claude-sonnet-4-5","stream":true,"messages":[{"role":"user","content":"hello"}]}`),
			invoke: func(ctx context.Context, up HTTPUpstream, body []byte) compatOutcome {
				cfg := &config.Config{}
				svc := &GatewayService{
					cfg:              cfg,
					httpUpstream:     up,
					settingService:   NewSettingService(rectifierDefaultSettingRepo{}, cfg),
					rateLimitService: &RateLimitService{},
				}
				acc := &Account{
					ID: 401, Name: "claude-apikey", Platform: PlatformAnthropic, Type: AccountTypeAPIKey,
					Status: StatusActive, Schedulable: true,
					Credentials: map[string]any{"api_key": "sk-ant-test", "base_url": "https://api.anthropic.com"},
				}
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil).WithContext(ctx)
				parsed, _ := ParseGatewayRequest(NewRequestBodyRef(body), PlatformAnthropic)
				res, err := svc.ForwardAsChatCompletions(ctx, c, acc, body, parsed)
				if err != nil || res == nil {
					return compatOutcome{err: err}
				}
				return compatOutcome{inTokens: res.Usage.InputTokens, outTokens: res.Usage.OutputTokens}
			},
		},
		{
			name:      "GatewayService.ForwardAsResponses",
			nonStream: []byte(`{"model":"claude-sonnet-4-5","stream":false,"input":"hello"}`),
			streaming: []byte(`{"model":"claude-sonnet-4-5","stream":true,"input":"hello"}`),
			invoke: func(ctx context.Context, up HTTPUpstream, body []byte) compatOutcome {
				cfg := &config.Config{}
				svc := &GatewayService{
					cfg:              cfg,
					httpUpstream:     up,
					settingService:   NewSettingService(rectifierDefaultSettingRepo{}, cfg),
					rateLimitService: &RateLimitService{},
				}
				acc := &Account{
					ID: 402, Name: "claude-apikey-resp", Platform: PlatformAnthropic, Type: AccountTypeAPIKey,
					Status: StatusActive, Schedulable: true,
					Credentials: map[string]any{"api_key": "sk-ant-test", "base_url": "https://api.anthropic.com"},
				}
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil).WithContext(ctx)
				parsed, _ := ParseGatewayRequest(NewRequestBodyRef(body), PlatformAnthropic)
				res, err := svc.ForwardAsResponses(ctx, c, acc, body, parsed)
				if err != nil || res == nil {
					return compatOutcome{err: err}
				}
				return compatOutcome{inTokens: res.Usage.InputTokens, outTokens: res.Usage.OutputTokens}
			},
		},
		{
			name:      "OpenAIGatewayService.forwardChatCompletionsViaNativeAnthropic",
			nonStream: []byte(`{"model":"claude-sonnet-4-5","stream":false,"messages":[{"role":"user","content":"hello"}]}`),
			streaming: []byte(`{"model":"claude-sonnet-4-5","stream":true,"messages":[{"role":"user","content":"hello"}]}`),
			invoke: func(ctx context.Context, up HTTPUpstream, body []byte) compatOutcome {
				cfg := &config.Config{}
				svc := &OpenAIGatewayService{
					cfg:              cfg,
					httpUpstream:     up,
					rateLimitService: &RateLimitService{},
				}
				acc := &Account{
					ID: 403, Name: "native-anthropic-cc", Platform: PlatformDeepseek, Type: AccountTypeAPIKey,
					Status: StatusActive, Schedulable: true,
					Credentials: map[string]any{"api_key": "sk-native-test", "base_url": "https://api.anthropic.com", "api_protocol": APIProtocolAnthropic},
				}
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil).WithContext(ctx)
				res, err := svc.forwardChatCompletionsViaNativeAnthropic(ctx, c, acc, body, "claude-sonnet-4-5")
				if err != nil || res == nil {
					return compatOutcome{err: err}
				}
				return compatOutcome{inTokens: res.Usage.InputTokens, outTokens: res.Usage.OutputTokens}
			},
		},
		{
			name:      "OpenAIGatewayService.forwardResponsesViaNativeAnthropic",
			nonStream: []byte(`{"model":"claude-sonnet-4-5","stream":false,"input":"hello"}`),
			streaming: []byte(`{"model":"claude-sonnet-4-5","stream":true,"input":"hello"}`),
			invoke: func(ctx context.Context, up HTTPUpstream, body []byte) compatOutcome {
				cfg := &config.Config{}
				svc := &OpenAIGatewayService{
					cfg:              cfg,
					httpUpstream:     up,
					rateLimitService: &RateLimitService{},
				}
				acc := &Account{
					ID: 404, Name: "native-anthropic-resp", Platform: PlatformDeepseek, Type: AccountTypeAPIKey,
					Status: StatusActive, Schedulable: true,
					Credentials: map[string]any{"api_key": "sk-native-test", "base_url": "https://api.anthropic.com", "api_protocol": APIProtocolAnthropic},
				}
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil).WithContext(ctx)
				res, err := svc.forwardResponsesViaNativeAnthropic(ctx, c, acc, body, "claude-sonnet-4-5")
				if err != nil || res == nil {
					return compatOutcome{err: err}
				}
				return compatOutcome{inTokens: res.Usage.InputTokens, outTokens: res.Usage.OutputTokens}
			},
		},
	}

	for _, p := range paths {
		t.Run(p.name, func(t *testing.T) {
			t.Run("non-stream cancelled before send makes zero upstream calls", func(t *testing.T) {
				up := &countingRectifierUpstream{
					onAttempt: func(_ int32, _ context.Context, _ *http.Request) (*http.Response, error) {
						return makeSSEResp(), nil
					},
				}
				clientCtx, cancel := context.WithCancel(context.Background())
				drainCtx, drain := WithNonStreamDisconnectDrain(clientCtx, 5*time.Second)
				defer drain.Stop()
				cancel()

				out := p.invoke(drainCtx, up, p.nonStream)
				require.ErrorIs(t, out.err, context.Canceled)
				require.Equal(t, int32(0), up.calls.Load(), "must not send upstream request when non-stream client already disconnected")
			})

			t.Run("non-stream cancelled after send keeps draining with non-stream marker and bills usage", func(t *testing.T) {
				received := make(chan struct{})
				release := make(chan struct{})
				var sawNonStreamMarker atomic.Bool
				up := &countingRectifierUpstream{
					onAttempt: func(_ int32, attemptCtx context.Context, req *http.Request) (*http.Response, error) {
						if detached, _ := req.Context().Value(nonStreamDetachedAttemptKey{}).(bool); detached {
							sawNonStreamMarker.Store(true)
						}
						close(received)
						select {
						case <-release:
							return makeSSEResp(), nil
						case <-attemptCtx.Done():
							return nil, attemptCtx.Err()
						case <-time.After(5 * time.Second):
							return nil, context.DeadlineExceeded
						}
					},
				}
				clientCtx, cancel := context.WithCancel(context.Background())
				defer cancel()
				drainCtx, drain := WithNonStreamDisconnectDrain(clientCtx, 5*time.Second)
				defer drain.Stop()

				done := make(chan compatOutcome, 1)
				go func() {
					done <- p.invoke(drainCtx, up, p.nonStream)
				}()

				select {
				case <-received:
				case <-time.After(5 * time.Second):
					t.Fatal("timed out waiting for upstream receive")
				}
				cancel()
				close(release)

				select {
				case out := <-done:
					require.NoError(t, out.err)
					require.Equal(t, 55, out.inTokens)
					require.Equal(t, 19, out.outTokens)
				case <-time.After(5 * time.Second):
					t.Fatal("timed out waiting for compatible non-stream drain")
				}
				require.True(t, sawNonStreamMarker.Load(), "non-stream compatible path must detach with non-stream drain marker")
				require.Equal(t, int32(1), up.calls.Load())
			})

			t.Run("streaming client preserves default stream detach behavior without non-stream marker", func(t *testing.T) {
				received := make(chan struct{})
				release := make(chan struct{})
				var sawNonStreamMarker atomic.Bool
				up := &countingRectifierUpstream{
					defaultDrain: 5 * time.Second,
					onAttempt: func(_ int32, attemptCtx context.Context, req *http.Request) (*http.Response, error) {
						if detached, _ := req.Context().Value(nonStreamDetachedAttemptKey{}).(bool); detached {
							sawNonStreamMarker.Store(true)
						}
						close(received)
						select {
						case <-release:
							return makeSSEResp(), nil
						case <-attemptCtx.Done():
							return nil, attemptCtx.Err()
						case <-time.After(5 * time.Second):
							return nil, context.DeadlineExceeded
						}
					},
				}
				clientCtx, cancel := context.WithCancel(context.Background())
				defer cancel()
				// Even with a short non-stream drain timeout on ctx, streaming clients must use default stream drain (5s).
				drainCtx, drain := WithNonStreamDisconnectDrain(clientCtx, 40*time.Millisecond)
				defer drain.Stop()

				done := make(chan compatOutcome, 1)
				go func() {
					done <- p.invoke(drainCtx, up, p.streaming)
				}()

				select {
				case <-received:
				case <-time.After(5 * time.Second):
					t.Fatal("timed out waiting for streaming upstream receive")
				}
				cancel()
				time.Sleep(80 * time.Millisecond)
				close(release)

				select {
				case out := <-done:
					require.NoError(t, out.err)
					require.Equal(t, 55, out.inTokens)
					require.Equal(t, 19, out.outTokens)
				case <-time.After(5 * time.Second):
					t.Fatal("timed out waiting for streaming response")
				}
				require.False(t, sawNonStreamMarker.Load(), "streaming client must not be tagged as non-stream drain")
				require.Equal(t, int32(1), up.calls.Load())
			})
		})
	}
}

func TestV0230Merge_VideoReadMappedModelEffortMatchesActualForwardSettlement(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// Run the real codex_video_read_bridge Forward flow with account model_mapping
	// "custom-video-pro" -> "gpt-5.4-high" (identical to the upstream regression fixture)
	// and reconcile inflight reservations against the actual result.ReasoningEffort & TurnUsages.
	videoBytes := testVideoMP4Bytes()
	const stagedFileID = "file-mapped-effort-test"
	const remoteFileID = "file_remote_mapped_effort"
	var codexTurn int
	upstream := &scriptedVideoUpstream{}
	upstream.handler = func(req *http.Request, body []byte, _ int) (*http.Response, error) {
		switch {
		case req.Method == http.MethodPost && req.URL.String() == "https://chatgpt.com/backend-api/files":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(
					`{"status":"success","file_id":"` + remoteFileID + `","upload_url":"https://upload.blob.core.windows.net/videos/clip.mp4?sig=token"}`,
				)),
			}, nil
		case req.Method == http.MethodPut && req.URL.Host == "upload.blob.core.windows.net":
			return &http.Response{
				StatusCode: http.StatusCreated,
				Header:     http.Header{},
				Body:       io.NopCloser(strings.NewReader("")),
			}, nil
		case req.Method == http.MethodPost && req.URL.String() == "https://chatgpt.com/backend-api/files/"+remoteFileID+"/uploaded":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"status":"success","download_url":"https://files.oaiusercontent.com/clip.mp4"}`)),
			}, nil
		case req.Method == http.MethodPost && req.URL.String() == chatgptCodexURL:
			codexTurn++
			if codexTurn == 1 {
				sse := "event: response.completed\n" +
					`data: {"type":"response.completed","response":{"id":"resp_turn_1","object":"response","status":"completed","model":"gpt-5.4","output":[{"id":"rs_1","type":"reasoning","encrypted_content":"enc_turn_1","summary":[{"type":"summary_text","text":"inspecting clip"}]},{"id":"fc_1","type":"function_call","call_id":"call_vr_1","name":"video_read","arguments":"{\"start\":0,\"end\":2,\"fps\":1}"}],"usage":{"input_tokens":110,"output_tokens":30,"total_tokens":140}}}` + "\n\n"
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"text/event-stream; charset=utf-8"}, "X-Request-Id": []string{"req-turn-1"}},
					Body:       io.NopCloser(strings.NewReader(sse)),
				}, nil
			}
			sse := "event: response.completed\n" +
				`data: {"type":"response.completed","response":{"id":"resp_turn_2","object":"response","status":"completed","model":"gpt-5.4","output":[{"id":"rs_2","type":"reasoning","summary":[{"type":"summary_text","text":"analyzing extracted frames"}]},{"id":"msg_1","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"Two frames verified."}]}],"usage":{"input_tokens":240,"output_tokens":45,"total_tokens":285}}}` + "\n\n"
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream; charset=utf-8"}, "X-Request-Id": []string{"req-turn-2"}},
				Body:       io.NopCloser(strings.NewReader(sse)),
			}, nil
		case req.URL.String() == "https://chatgpt.com/backend-api/ps/mcp":
			if req.Method == http.MethodDelete {
				return &http.Response{StatusCode: http.StatusNoContent, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
			}
			switch gjson.GetBytes(body, "method").String() {
			case "initialize":
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}, "Mcp-Session-Id": []string{"mcp-sess-mapped"}},
					Body:       io.NopCloser(strings.NewReader(`{"jsonrpc":"2.0","id":0,"result":{"protocolVersion":"2025-06-18"}}`)),
				}, nil
			case "notifications/initialized":
				return &http.Response{StatusCode: http.StatusAccepted, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
			case "tools/call":
				raw, _ := json.Marshal(map[string]any{
					"jsonrpc": "2.0",
					"id":      1,
					"result": map[string]any{
						"isError": false,
						"content": []map[string]any{
							{"type": "text", "text": "Frame at 0.00s:"},
							{"type": "image", "mimeType": "image/png", "data": testVideoFrameBase64},
						},
					},
				})
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(bytes.NewReader(raw)),
				}, nil
			}
		}
		t.Fatalf("unexpected upstream call: %s %s", req.Method, req.URL.String())
		return nil, nil
	}
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			CodexVideoReadBridgeEnabled: true,
		},
		Billing: config.BillingConfig{
			InflightReservation: config.InflightReservationConfig{
				Enabled:          true,
				DefaultMaxTokens: 1000,
			},
		},
	}
	gid := int64(790)
	account := &Account{
		ID:          77,
		Name:        "codex-oauth-mapped",
		Platform:    PlatformOpenAI,
		Type:        AccountTypeOAuth,
		Status:      StatusActive,
		Schedulable: true,
		Concurrency: 2,
		GroupIDs:    []int64{gid},
		Credentials: map[string]any{
			"access_token":       "oauth-secret-token",
			"chatgpt_account_id": "acct_codex_77",
			"model_mapping": map[string]any{
				"custom-video-pro": "gpt-5.4-high",
			},
		},
	}

	forwardSvc := &OpenAIGatewayService{
		cfg:          cfg,
		httpUpstream: upstream,
	}
	reqBody := []byte(`{
		"model": "custom-video-pro",
		"instructions": "Describe the frames accurately.",
		"tools": [{"type": "video_read", "execution": "server"}],
		"input": [{
			"type": "message",
			"role": "user",
			"content": [
				{"type": "input_text", "text": "Inspect this clip."},
				{"type": "input_video_reference", "execution": "server", "file_id": "` + stagedFileID + `"}
			]
		}]
	}`)

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(reqBody))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(openaivideo.WithFile(req.Context(), stagedFileID, videoBytes))
	c.Request = req

	fwdResult, err := forwardSvc.Forward(req.Context(), c, account, reqBody)
	require.NoError(t, err)
	require.NotNil(t, fwdResult)
	require.NotNil(t, fwdResult.ReasoningEffort)
	require.Equal(t, "high", *fwdResult.ReasoningEffort, "real video_read Forward must derive high from mapped gpt-5.4-high")
	require.GreaterOrEqual(t, len(fwdResult.TurnUsages), 2)

	extractedEffort, extractedExplicit := VideoReadInflightReasoningEffort(reqBody, "custom-video-pro")
	require.Empty(t, extractedEffort, "raw client body has no explicit reasoning effort")
	require.False(t, extractedExplicit)

	group := &Group{
		ID:               gid,
		Platform:         PlatformOpenAI,
		SubscriptionType: SubscriptionTypeStandard,
		RateMultiplier:   1.0,
	}
	apiKey := &APIKey{
		ID:      1,
		UserID:  2,
		GroupID: &gid,
		Group:   group,
		User:    &User{ID: 2},
	}

	t.Run("per_request reservation covers real mapped high effort both with and without snapshot", func(t *testing.T) {
		perReqPrice := 1.0
		for _, tc := range []struct {
			name            string
			pricedModel     string
			withMappedModel bool
		}{
			{name: "channel prices custom-video-pro without account snapshot", pricedModel: "custom-video-pro", withMappedModel: false},
			{name: "channel prices upstream gpt-5.4 discovered via account mapping", pricedModel: "gpt-5.4", withMappedModel: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				billingSvc := NewBillingService(cfg, nil)
				chRepo := &videoBridgeTestChannelRepo{
					channels: []Channel{{
						ID:       1,
						Status:   StatusActive,
						GroupIDs: []int64{gid},
						ModelPricing: []ChannelModelPricing{{
							Platform:                   PlatformOpenAI,
							Models:                     []string{tc.pricedModel},
							BillingMode:                BillingModePerRequest,
							Currency:                   "USD",
							PerRequestPrice:            &perReqPrice,
							ReasoningEffortMultipliers: map[string]float64{"high": 3.0},
						}},
					}},
					platforms: map[int64]string{gid: PlatformOpenAI},
				}
				resolver := NewModelPricingResolver(NewChannelService(chRepo, nil, nil, nil, nil, nil), billingSvc)
				deps := inflightEstimateDeps{
					cfg:      cfg,
					billing:  billingSvc,
					resolver: resolver,
				}
				if tc.withMappedModel {
					deps.accountMappedModels = func(_ context.Context, _ *APIKey, model string) []string {
						return accountMappedModelsFrom([]Account{*account}, model)
					}
				}

				est, ok := deps.estimate(context.Background(), apiKey, InflightEstimateRequest{
					Model:                   "custom-video-pro",
					BodyBytes:               len(reqBody),
					MaxTokens:               0,
					Kind:                    InflightEstimateToken,
					Turns:                   openaivideo.MaxInferenceTurns,
					ExtraTurnBodyBytes:      openaivideo.DefaultMaxTurnFrameBytes,
					ReasoningEffort:         extractedEffort,
					ReasoningEffortExplicit: extractedExplicit,
				})
				require.True(t, ok)

				actualBD, err := billingSvc.CalculateCostUnified(CostInput{
					Ctx:             context.Background(),
					Model:           tc.pricedModel,
					GroupID:         &gid,
					Group:           group,
					RequestCount:    1,
					RateMultiplier:  1.0,
					ReasoningEffort: *fwdResult.ReasoningEffort,
					Resolver:        resolver,
				})
				require.NoError(t, err)
				actualWallet := walletCostFromBreakdown(apiKey, actualBD)
				require.InDelta(t, 3.0, actualWallet, 1e-9)
				require.GreaterOrEqual(t, est+1e-9, actualWallet, "per_request video reservation must cover actual Forward mapped high effort")
			})
		}
	})

	t.Run("multi-turn token reservation covers real mapped high effort settlement", func(t *testing.T) {
		inPrice := 2e-6
		outPrice := 8e-6
		billingSvc := NewBillingService(cfg, nil)
		chRepo := &videoBridgeTestChannelRepo{
			channels: []Channel{{
				ID:       2,
				Status:   StatusActive,
				GroupIDs: []int64{gid},
				ModelPricing: []ChannelModelPricing{{
					Platform:                   PlatformOpenAI,
					Models:                     []string{"gpt-5.4"},
					BillingMode:                BillingModeToken,
					Currency:                   "USD",
					InputPrice:                 &inPrice,
					OutputPrice:                &outPrice,
					ReasoningEffortMultipliers: map[string]float64{"high": 3.0},
				}},
			}},
			platforms: map[int64]string{gid: PlatformOpenAI},
		}
		chSvc := NewChannelService(chRepo, nil, nil, nil, nil, nil)
		resolver := NewModelPricingResolver(chSvc, billingSvc)
		deps := inflightEstimateDeps{
			cfg:      cfg,
			billing:  billingSvc,
			resolver: resolver,
			accountMappedModels: func(_ context.Context, _ *APIKey, model string) []string {
				return accountMappedModelsFrom([]Account{*account}, model)
			},
		}

		est, ok := deps.estimate(context.Background(), apiKey, InflightEstimateRequest{
			Model:              "custom-video-pro",
			BodyBytes:          len(reqBody),
			MaxTokens:          0,
			Kind:               InflightEstimateToken,
			Turns:              openaivideo.MaxInferenceTurns,
			ExtraTurnBodyBytes: openaivideo.DefaultMaxTurnFrameBytes,
			ReasoningEffort:    extractedEffort,
		})
		require.True(t, ok)

		usageSvc := &OpenAIGatewayService{
			cfg:            cfg,
			billingService: billingSvc,
			resolver:       resolver,
		}
		actualBD, err := usageSvc.calculateOpenAIRecordUsageTokenCostForResult(
			context.Background(),
			fwdResult,
			apiKey,
			"gpt-5.4",
			1.0,
			time.Now(),
			fwdResult.Usage.billingUsageTokens(),
			"",
			*fwdResult.ReasoningEffort,
			nil,
			false,
		)
		require.NoError(t, err)
		actualWallet := walletCostFromBreakdown(apiKey, actualBD)
		require.Greater(t, actualWallet, 0.0)
		require.GreaterOrEqual(t, est+1e-9, actualWallet, "multi-turn token video reservation must cover real Forward mapped high-effort settlement")
	})

	t.Run("reverse client model suffix custom-video-low mapped to gpt-5.4-high without snapshot still reserves high", func(t *testing.T) {
		codexTurn = 0
		lowToHighAccount := &Account{
			ID:          78,
			Name:        "codex-oauth-low-to-high",
			Platform:    PlatformOpenAI,
			Type:        AccountTypeOAuth,
			Status:      StatusActive,
			Schedulable: true,
			Concurrency: 2,
			GroupIDs:    []int64{gid},
			Credentials: map[string]any{
				"access_token":       "oauth-secret-token",
				"chatgpt_account_id": "acct_codex_78",
				"model_mapping": map[string]any{
					"custom-video-low": "gpt-5.4-high",
				},
			},
		}
		lowBody := []byte(`{
			"model": "custom-video-low",
			"instructions": "Describe the frames accurately.",
			"tools": [{"type": "video_read", "execution": "server"}],
			"input": [{
				"type": "message",
				"role": "user",
				"content": [
					{"type": "input_text", "text": "Inspect this clip."},
					{"type": "input_video_reference", "execution": "server", "file_id": "` + stagedFileID + `"}
				]
			}]
		}`)
		recLow := httptest.NewRecorder()
		cLow, _ := gin.CreateTestContext(recLow)
		reqLow := httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(lowBody))
		reqLow.Header.Set("Content-Type", "application/json")
		reqLow = reqLow.WithContext(openaivideo.WithFile(reqLow.Context(), stagedFileID, videoBytes))
		cLow.Request = reqLow

		lowFwdRes, lowErr := forwardSvc.Forward(reqLow.Context(), cLow, lowToHighAccount, lowBody)
		require.NoError(t, lowErr)
		require.NotNil(t, lowFwdRes)
		require.NotNil(t, lowFwdRes.ReasoningEffort)
		require.Equal(t, "high", *lowFwdRes.ReasoningEffort, "mapped gpt-5.4-high suffix must supersede client custom-video-low suffix")

		eff, exp := VideoReadInflightReasoningEffort(lowBody, "custom-video-low")
		require.Equal(t, "low", eff)
		require.False(t, exp, "client model suffix effort must not be treated as explicit body effort")

		perReqPrice := 1.0
		billingSvc := NewBillingService(cfg, nil)
		chRepo := &videoBridgeTestChannelRepo{
			channels: []Channel{{
				ID:       3,
				Status:   StatusActive,
				GroupIDs: []int64{gid},
				ModelPricing: []ChannelModelPricing{{
					Platform:                   PlatformOpenAI,
					Models:                     []string{"custom-video-low"},
					BillingMode:                BillingModePerRequest,
					Currency:                   "USD",
					PerRequestPrice:            &perReqPrice,
					ReasoningEffortMultipliers: map[string]float64{"low": 1.0, "high": 3.0},
				}},
			}},
			platforms: map[int64]string{gid: PlatformOpenAI},
		}
		resolver := NewModelPricingResolver(NewChannelService(chRepo, nil, nil, nil, nil, nil), billingSvc)
		// Deliberately no accountMappedModels snapshot: reservation must still conservatively cover high=3.0.
		deps := inflightEstimateDeps{
			cfg:      cfg,
			billing:  billingSvc,
			resolver: resolver,
		}
		est, ok := deps.estimate(context.Background(), apiKey, InflightEstimateRequest{
			Model:                   "custom-video-low",
			BodyBytes:               len(lowBody),
			MaxTokens:               0,
			Kind:                    InflightEstimateToken,
			Turns:                   openaivideo.MaxInferenceTurns,
			ExtraTurnBodyBytes:      openaivideo.DefaultMaxTurnFrameBytes,
			ReasoningEffort:         eff,
			ReasoningEffortExplicit: exp,
		})
		require.True(t, ok)

		actualBD, calcErr := billingSvc.CalculateCostUnified(CostInput{
			Ctx:             context.Background(),
			Model:           "custom-video-low",
			GroupID:         &gid,
			Group:           group,
			RequestCount:    1,
			RateMultiplier:  1.0,
			ReasoningEffort: *lowFwdRes.ReasoningEffort,
			Resolver:        resolver,
		})
		require.NoError(t, calcErr)
		actualWallet := walletCostFromBreakdown(apiKey, actualBD)
		require.InDelta(t, 3.0, actualWallet, 1e-9)
		require.GreaterOrEqual(t, est+1e-9, actualWallet, "reverse suffix mapping custom-video-low -> gpt-5.4-high must reserve 3.0 without snapshot")
	})
}
