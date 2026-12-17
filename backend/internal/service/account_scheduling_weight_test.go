package service

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

func weightedTestAccount(id int64, weight any) *Account {
	return &Account{ID: id, Priority: 1, Concurrency: 10, Status: StatusActive, Schedulable: true,
		Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Extra: map[string]any{AccountExtraSchedulingWeight: weight}}
}

func TestEffectiveSchedulingWeight(t *testing.T) {
	require.Equal(t, 100, (*Account)(nil).EffectiveSchedulingWeight())
	require.Equal(t, 100, (&Account{}).EffectiveSchedulingWeight())
	for _, raw := range []any{nil, 0, "0", "", " ", float64(0)} {
		acc := weightedTestAccount(1, raw)
		require.Equal(t, 100, acc.EffectiveSchedulingWeight())
		require.NoError(t, NormalizeSchedulingWeight(acc.Extra, false))
		require.NotContains(t, acc.Extra, AccountExtraSchedulingWeight)
	}
	for _, raw := range []any{-1, -0.1, 0.5, 1.1, 10001, "10001", "abc", "2.5", true, []any{1}} {
		acc := weightedTestAccount(1, raw)
		require.Equal(t, 100, acc.EffectiveSchedulingWeight())
		require.True(t, infraerrors.IsBadRequest(NormalizeSchedulingWeight(acc.Extra, true)))
	}
	for _, tc := range []struct {
		raw  any
		want int
	}{{1, 1}, {10000, 10000}, {int64(4), 4}, {300.0, 300}, {" 301 ", 301}, {json.Number("123"), 123}} {
		acc := weightedTestAccount(1, tc.raw)
		require.Equal(t, tc.want, acc.EffectiveSchedulingWeight())
		require.NoError(t, NormalizeSchedulingWeight(acc.Extra, false))
		require.Equal(t, tc.want, acc.Extra[AccountExtraSchedulingWeight])
	}
}

func TestSchedulingWeightPermutation(t *testing.T) {
	a, b := weightedTestAccount(1, 300), weightedTestAccount(2, nil)
	for _, load := range []int{0, 20} {
		rng := rand.New(rand.NewPCG(17, 52)) // #nosec G404 -- deterministic scheduler test
		hits := 0
		for range 10000 {
			items := []accountWithLoad{{account: b, loadInfo: &AccountLoadInfo{}}, {account: a, loadInfo: &AccountLoadInfo{LoadRate: load}}}
			orderAccountLoadsBySchedulingWeight(items, schedulingWeightPolicy{}, rng.ExpFloat64)
			if items[0].account == a {
				hits++
			}
			require.NotSame(t, items[0].account, items[1].account)
		}
		t.Logf("load %d/0: %d/10000", load, hits)
		require.InDelta(t, 7500, hits, 150)
	}
	// The 100/100 tail must still be sampled, not left in input order.
	c := weightedTestAccount(3, 100)
	d := weightedTestAccount(4, 10000)
	d.Priority = 2
	items := []*Account{a, b, c, d}
	clocks := []float64{1, 3, 2}
	orderAccountsBySchedulingWeight(items, schedulingWeightPolicy{}, func() float64 { v := clocks[0]; clocks = clocks[1:]; return v })
	require.Equal(t, []*Account{a, c, b, d}, items)
}

func TestSchedulingWeightPolicyBoundaries(t *testing.T) {
	a, b, c := weightedTestAccount(1, 100), weightedTestAccount(2, nil), weightedTestAccount(3, 10000)
	never := func() float64 { t.Fatal("unexpected draw"); return 0 }
	items := []*Account{a, b, c}
	policy := schedulingWeightPolicy{rateOrder: openAILegacyUpstreamRateOrder{enabled: true, rates: map[int64]float64{1: 1, 2: 1, 3: 2}}}
	require.False(t, orderAccountsBySchedulingWeight(items, policy, never))
	require.Equal(t, []*Account{a, b, c}, items)
	c.Extra["openai_compact_supported"] = false
	require.False(t, orderAccountsBySchedulingWeight(items, schedulingWeightPolicy{compact: true}, never))
	require.Equal(t, []*Account{a, b, c}, items)
	a.Type, b.Type = AccountTypeOAuth, AccountTypeOAuth
	orderAccountsBySchedulingWeight(items, schedulingWeightPolicy{preferOAuth: true}, never)
	require.Equal(t, []*Account{a, b, c}, items)
}

func TestAdminSchedulingWeight(t *testing.T) {
	ctx := context.Background()
	repo := &upstreamBillingProbeAccountRepo{}
	svc := &adminServiceImpl{accountRepo: repo}
	create := func(weight any) (*Account, error) {
		return svc.CreateAccount(ctx, &CreateAccountInput{Name: "weighted", Platform: PlatformOpenAI, Type: AccountTypeAPIKey, SkipDefaultGroupBind: true, Credentials: map[string]any{"api_key": "test"}, Extra: map[string]any{AccountExtraSchedulingWeight: weight}})
	}
	acc, err := create("300")
	require.NoError(t, err)
	require.Equal(t, 300, acc.Extra[AccountExtraSchedulingWeight])
	cleared, err := create(0)
	require.NoError(t, err)
	require.NotContains(t, cleared.Extra, AccountExtraSchedulingWeight)
	update := func(extra map[string]any) (*Account, error) {
		return svc.UpdateAccount(ctx, acc.ID, &UpdateAccountInput{Extra: extra})
	}
	bulk := func(extra map[string]any) error {
		_, err := svc.BulkUpdateAccounts(ctx, &BulkUpdateAccountsInput{AccountIDs: []int64{acc.ID, cleared.ID}, Extra: extra})
		return err
	}
	for _, raw := range []any{-1, 0.5, "bad", 10001} {
		_, err = create(raw)
		require.True(t, infraerrors.IsBadRequest(err))
		_, err = update(map[string]any{AccountExtraSchedulingWeight: raw})
		require.True(t, infraerrors.IsBadRequest(err))
		require.True(t, infraerrors.IsBadRequest(bulk(map[string]any{AccountExtraSchedulingWeight: raw})))
	}
	require.Empty(t, repo.bulkUpdates)
	saved, err := update(map[string]any{"custom": true})
	require.NoError(t, err)
	require.Equal(t, 300, saved.EffectiveSchedulingWeight())
	repo.accounts[acc.ID].Extra[ModelTraceExtraKey] = "trace"
	repo.accounts[acc.ID].Extra[PaidFallbackExtraKey] = false
	repo.accounts[acc.ID].Extra["codex_custom"] = "keep"
	for _, raw := range []any{nil, "", 0} {
		saved, err = update(map[string]any{AccountExtraSchedulingWeight: raw})
		require.NoError(t, err)
		require.NotContains(t, saved.Extra, AccountExtraSchedulingWeight)
		require.Equal(t, true, saved.Extra["custom"])
		require.Equal(t, "keep", saved.Extra["codex_custom"])
		require.Equal(t, "trace", saved.Extra[ModelTraceExtraKey])
		require.Equal(t, false, saved.Extra[PaidFallbackExtraKey])
		saved, err = update(map[string]any{AccountExtraSchedulingWeight: 300.0})
		require.NoError(t, err)
		require.Equal(t, 300, saved.Extra[AccountExtraSchedulingWeight])
		require.NoError(t, bulk(map[string]any{AccountExtraSchedulingWeight: raw, "other": true}))
		require.Equal(t, map[string]any{AccountExtraSchedulingWeight: nil, "other": true}, repo.bulkUpdates[len(repo.bulkUpdates)-1].Extra)
	}
	require.NoError(t, bulk(map[string]any{AccountExtraSchedulingWeight: "400"}))
	require.Equal(t, 400, repo.bulkUpdates[len(repo.bulkUpdates)-1].Extra[AccountExtraSchedulingWeight])
	require.NoError(t, bulk(map[string]any{"other": true}))
	require.NotContains(t, repo.bulkUpdates[len(repo.bulkUpdates)-1].Extra, AccountExtraSchedulingWeight)
}

func TestSchedulingWeightSelection(t *testing.T) {
	for _, platform := range []string{PlatformOpenAI, PlatformAnthropic} {
		modes := []string{"sticky", "full", "retry", "load error", "equal load", "equal LRU", "priority"}
		if platform == PlatformOpenAI {
			modes = append(modes, "no batch")
		} else {
			modes = append(modes, "soonest reset")
		}
		for _, mode := range modes {
			t.Run(platform+"/"+mode, func(t *testing.T) {
				ctx := context.WithValue(context.Background(), ctxkey.ForcePlatform, platform)
				a, b, c := weightedTestAccount(1, 300), weightedTestAccount(2, nil), weightedTestAccount(3, 10000)
				a.Platform, b.Platform, c.Platform = platform, platform, platform
				c.Priority = 2
				var tried []int64
				cc := schedulerTestConcurrencyCache{acquiredIDs: &tried, loadMap: map[int64]*AccountLoadInfo{1: {AccountID: 1, LoadRate: 20}}}
				session := ""
				want := int64(2)
				switch mode {
				case "sticky":
					session = "weighted-session"
				case "full":
					cc.loadMap[1].LoadRate = 100
				case "soonest reset":
					soon, later := time.Now().Add(time.Hour), time.Now().Add(2*time.Hour)
					a.SessionWindowEnd, b.SessionWindowEnd = &later, &soon
				case "retry", "load error", "no batch":
					cc.acquireResults = map[int64]bool{1: false, 2: false}
					if mode == "load error" {
						cc.loadBatchErr = errors.New("test failure")
					}
					want = 3
				case "equal load":
					a.Extra = nil
				case "equal LRU":
					b.Extra = map[string]any{AccountExtraSchedulingWeight: 300}
					cc.loadMap[1].LoadRate = 0
					now := time.Now()
					a.LastUsedAt = &now
				case "priority":
					b.Priority = 2
					want = 1
				}
				cfg := &config.Config{RunMode: config.RunModeStandard}
				cfg.Gateway.Scheduling.LoadBatchEnabled = mode != "no batch"
				cfg.Gateway.Scheduling.PreferSoonestReset = mode == "soonest reset"
				repo := schedulerTestOpenAIAccountRepo{accounts: []Account{*a, *b, *c}}
				var selection *AccountSelectionResult
				var err error
				if platform == PlatformOpenAI {
					svc := &OpenAIGatewayService{cfg: cfg, accountRepo: repo, cache: &schedulerTestGatewayCache{}, concurrencyService: NewConcurrencyService(cc)}
					if session != "" {
						require.NoError(t, svc.setStickySessionAccountID(ctx, nil, session, b.ID, time.Hour))
					}
					selection, err = svc.SelectAccountWithLoadAwareness(ctx, nil, session, "", nil)
				} else {
					svc := &GatewayService{cfg: cfg, accountRepo: repo, cache: &stickyGatewayCacheHotpathStub{stickyID: b.ID}, concurrencyService: NewConcurrencyService(cc)}
					selection, err = svc.SelectAccountWithLoadAwareness(ctx, nil, session, "", nil, "", 0)
				}
				require.NoError(t, err)
				require.True(t, selection.Acquired)
				selection.ReleaseFunc()
				require.Equal(t, want, selection.Account.ID)
				if want == 3 {
					require.Len(t, tried, 3)
					require.ElementsMatch(t, []int64{1, 2}, tried[:2])
				} else {
					require.Equal(t, []int64{want}, tried)
				}
			})
		}
	}
}
