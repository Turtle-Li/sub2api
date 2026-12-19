package service

import (
	"context"
	"errors"
	"testing"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

type fakeCLITeamStore struct {
	profile  *ActiveCLITeamProfile
	live     CLITeamLiveSpendSnapshot
	personal map[int64]float64
}

func (f *fakeCLITeamStore) FindActiveCLITeam(context.Context, int64) (*ActiveCLITeamProfile, error) {
	return f.profile, nil
}

func (f *fakeCLITeamStore) ReadCLITeamLiveSpend(context.Context, *ActiveCLITeamProfile) (CLITeamLiveSpendSnapshot, error) {
	return f.live, nil
}

func (f *fakeCLITeamStore) CanFundCLI(_ context.Context, uid int64, amount float64, _ bool) (bool, error) {
	return f.personal[uid] >= amount, nil
}

type zeroWalletInflightReader struct {
	val decimal.Decimal
	err error
}

func (z *zeroWalletInflightReader) ReadInflightBalance(context.Context, int64) (decimal.Decimal, error) {
	return z.val, z.err
}

type zeroBudgetInflightReader struct{}

func (zeroBudgetInflightReader) ReadTeamBudgetInflight(_ context.Context, _ int64, dims []TeamBudgetDimension) ([]decimal.Decimal, error) {
	return make([]decimal.Decimal, len(dims)), nil
}

func TestResolveCLIBillingDecision_TeamPriorityAndFallback(t *testing.T) {
	InvalidateAllCLITeamBillingCache()
	restoreReaders := SetCLITeamInflightReadersForTest(zeroBudgetInflightReader{}, &zeroWalletInflightReader{})
	t.Cleanup(func() {
		InvalidateAllCLITeamBillingCache()
		restoreReaders()
	})

	// 1. User in active team with enough team funds -> charges team principal.
	store := &fakeCLITeamStore{
		profile:  &ActiveCLITeamProfile{TeamID: 10, TeamName: "Design", PrincipalUserID: 999, PersonalFallback: false},
		live:     CLITeamLiveSpendSnapshot{TeamBalance: 50},
		personal: map[int64]float64{7: 100},
	}
	dec, err := ResolveCLIBillingDecision(context.Background(), store, 7, 12.5, false)
	require.NoError(t, err)
	require.NotNil(t, dec.TeamID)
	require.Equal(t, int64(10), *dec.TeamID)
	require.Equal(t, int64(999), dec.BillingUserID)
	require.False(t, dec.FellBackToPersonal)

	// 2. Team balance insufficient and fallback disabled (default) -> 402 TEAM_BALANCE_INSUFFICIENT (no silent personal charge).
	store.live.TeamBalance = 5
	_, err = ResolveCLIBillingDecision(context.Background(), store, 7, 12.5, false)
	require.ErrorIs(t, err, ErrCLITeamBalanceInsufficient)

	// 3. Team budget cap exceeded and fallback disabled -> 402 TEAM_BUDGET_EXCEEDED.
	InvalidateCLITeamBillingCache(7)
	store.profile.MemberDailyCap = 20
	store.live.TeamBalance = 500
	store.live.MemberDailySpend = 15
	_, err = ResolveCLIBillingDecision(context.Background(), store, 7, 10, false)
	require.ErrorIs(t, err, ErrCLITeamBudgetExceeded)

	// 4. Member explicitly enables cli_personal_fallback -> falls back to personal wallet seamlessly.
	InvalidateCLITeamBillingCache(7)
	store.profile.PersonalFallback = true
	dec, err = ResolveCLIBillingDecision(context.Background(), store, 7, 10, false)
	require.NoError(t, err)
	require.Nil(t, dec.TeamID)
	require.Equal(t, int64(7), dec.BillingUserID)
	require.True(t, dec.FellBackToPersonal)

	// 5. Fallback enabled, but personal wallet is also insufficient -> ErrInsufficientBalance.
	store.personal[7] = 2
	_, err = ResolveCLIBillingDecision(context.Background(), store, 7, 10, false)
	require.ErrorIs(t, err, ErrInsufficientBalance)

	// 6. Team/member model allowlist rejects disallowed model when fallback disabled.
	InvalidateCLITeamBillingCache(7)
	store.profile.PersonalFallback = false
	store.profile.MemberDailyCap = 0
	store.profile.TeamAllowedModels = []string{"seedance-2.5", "suno-v5"}
	store.live.TeamBalance = 500
	_, err = ResolveCLIBillingDecisionWithModel(context.Background(), store, 7, 5, false, "kling-4.0")
	require.ErrorIs(t, err, ErrCLITeamModelForbidden)

	dec, err = ResolveCLIBillingDecisionWithModel(context.Background(), store, 7, 5, false, "seedance-2.5")
	require.NoError(t, err)
	require.NotNil(t, dec.TeamID)

	// 7. Seat subscription team with overage_policy='block' cannot fund wallet-based CLI calls.
	InvalidateCLITeamBillingCache(7)
	store.profile.BillingMode = TeamBillingSeat
	store.profile.OveragePolicy = TeamOverageBlock
	_, err = ResolveCLIBillingDecisionWithModel(context.Background(), store, 7, 5, false, "seedance-2.5")
	require.ErrorIs(t, err, ErrCLITeamBalanceInsufficient)
}

type stubTeamBudgetInflightReader struct {
	vals []decimal.Decimal
	err  error
}

func (s *stubTeamBudgetInflightReader) ReadTeamBudgetInflight(_ context.Context, _ int64, _ []TeamBudgetDimension) ([]decimal.Decimal, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.vals, nil
}

func TestResolveCLIBillingDecision_IncludesRedisBalanceAPIInflightBudgets(t *testing.T) {
	InvalidateAllCLITeamBillingCache()
	reader := &stubTeamBudgetInflightReader{
		vals: []decimal.Decimal{
			decimal.NewFromInt(12),
			decimal.NewFromInt(12),
			decimal.Zero,
			decimal.Zero,
		},
	}
	walletReader := &zeroWalletInflightReader{}
	restore := SetCLITeamInflightReadersForTest(reader, walletReader)
	t.Cleanup(func() {
		InvalidateAllCLITeamBillingCache()
		restore()
	})

	store := &fakeCLITeamStore{
		profile: &ActiveCLITeamProfile{
			TeamID:           10,
			TeamName:         "Design",
			PrincipalUserID:  999,
			BillingTimezone:  "Asia/Shanghai",
			TeamDailyCap:     20,
			PersonalFallback: false,
		},
		live: CLITeamLiveSpendSnapshot{
			TeamBalance:    500,
			TeamDailySpend: 5, // PG settled + CLI holds = 5
		},
	}

	// Redis balance-mode API-key inflight = 12 -> 5 + 12 + 5(new) = 22 > 20 cap!
	_, err := ResolveCLIBillingDecisionWithModel(context.Background(), store, 7, 5, false, "tts-1")
	require.ErrorIs(t, err, ErrCLITeamBudgetExceeded)

	// Redis error MUST fail closed (never silently treat inflight as 0).
	reader.err = errors.New("redis timeout")
	_, err = ResolveCLIBillingDecisionWithModel(context.Background(), store, 7, 1, false, "tts-1")
	require.ErrorIs(t, err, ErrTeamBillingUnavailable)

	// Mismatched dimension count from Redis reader MUST fail closed (P2-R02).
	reader.err = nil
	reader.vals = []decimal.Decimal{decimal.Zero}
	_, err = ResolveCLIBillingDecisionWithModel(context.Background(), store, 7, 1, false, "tts-1")
	require.ErrorIs(t, err, ErrTeamBillingUnavailable)
}

func TestResolveCLIBillingDecision_DeductsRedisWalletInflightAndFailsClosedWhenReaderNil(t *testing.T) {
	InvalidateAllCLITeamBillingCache()
	walletReader := &zeroWalletInflightReader{val: decimal.NewFromInt(80)}
	restore := SetCLITeamInflightReadersForTest(zeroBudgetInflightReader{}, walletReader)
	t.Cleanup(func() {
		InvalidateAllCLITeamBillingCache()
		restore()
	})

	// Team has balance 100 and NO daily/monthly budget caps configured.
	// Balance-mode API keys hold 80 in Redis wallet inflight -> CLI requesting 30 must be rejected (P1-R02).
	store := &fakeCLITeamStore{
		profile: &ActiveCLITeamProfile{
			TeamID:           10,
			TeamName:         "Design",
			PrincipalUserID:  999,
			PersonalFallback: false,
		},
		live: CLITeamLiveSpendSnapshot{
			TeamBalance: 100,
		},
	}
	_, err := ResolveCLIBillingDecisionWithModel(context.Background(), store, 7, 30, false, "tts-1")
	require.ErrorIs(t, err, ErrCLITeamBalanceInsufficient)

	// Request within remaining 20 succeeds.
	dec, err := ResolveCLIBillingDecisionWithModel(context.Background(), store, 7, 15, false, "tts-1")
	require.NoError(t, err)
	require.NotNil(t, dec.TeamID)

	// Missing wallet/budget reader MUST fail closed with ErrTeamBillingUnavailable (P2-R02).
	restoreNil := SetCLITeamInflightReadersForTest(nil, nil)
	defer restoreNil()
	_, err = ResolveCLIBillingDecisionWithModel(context.Background(), store, 7, 15, false, "tts-1")
	require.ErrorIs(t, err, ErrTeamBillingUnavailable)
}

type blockingCLITeamStore struct {
	fakeCLITeamStore
	onFind func()
	calls  int
}

func (b *blockingCLITeamStore) FindActiveCLITeam(ctx context.Context, uid int64) (*ActiveCLITeamProfile, error) {
	b.calls++
	if b.onFind != nil {
		b.onFind()
	}
	return b.fakeCLITeamStore.FindActiveCLITeam(ctx, uid)
}

func TestLoadActiveCLITeamCached_EpochPreventsStaleRepopulation(t *testing.T) {
	InvalidateAllCLITeamBillingCache()
	t.Cleanup(InvalidateAllCLITeamBillingCache)

	store := &blockingCLITeamStore{
		fakeCLITeamStore: fakeCLITeamStore{
			profile: &ActiveCLITeamProfile{TeamID: 10, PrincipalUserID: 999},
		},
	}
	// Simulate an invalidation happening while FindActiveCLITeam is in-flight.
	store.onFind = func() {
		if store.calls == 1 {
			InvalidateCLITeamBillingCache(7)
			store.profile = nil // member was removed in DB
		}
	}

	_, err := loadActiveCLITeamCached(context.Background(), store, 7)
	require.NoError(t, err)
	// Because epoch changed mid-flight, stale result must NOT have been cached; second read hits DB again.
	p2, err := loadActiveCLITeamCached(context.Background(), store, 7)
	require.NoError(t, err)
	require.Nil(t, p2)
	require.Equal(t, 2, store.calls)
}

func TestEvaluateCLIBilling_FriendlyMessagesAndRoleAwareHints(t *testing.T) {
	InvalidateAllCLITeamBillingCache()
	restore := SetCLITeamInflightReadersForTest(zeroBudgetInflightReader{}, &zeroWalletInflightReader{})
	t.Cleanup(func() {
		InvalidateAllCLITeamBillingCache()
		restore()
	})

	store := &fakeCLITeamStore{
		profile: &ActiveCLITeamProfile{
			UserID:          7,
			TeamID:          10,
			TeamName:        "内容组",
			PrincipalUserID: 999,
			MemberRole:      "member",
			MemberDailyCap:  30,
		},
		live:     CLITeamLiveSpendSnapshot{TeamBalance: 100, MemberDailySpend: 28},
		personal: map[int64]float64{7: 0},
	}

	// Member daily budget exceeded -> member-friendly message while preserving ErrCLITeamBudgetExceeded.
	eval := EvaluateCLIBilling(context.Background(), store, 7, 5, false, "minimax-h3")
	require.False(t, eval.Sufficient)
	require.Equal(t, 402, eval.HTTPStatus)
	require.Equal(t, "TEAM_BUDGET_EXCEEDED", eval.ReasonCode)
	require.Equal(t, "member_daily_budget_exceeded", eval.DetailReason)
	require.ErrorIs(t, eval.Err, ErrCLITeamBudgetExceeded)
	require.Contains(t, eval.UserMessage, "每日个人预算")
	require.Contains(t, eval.UserMessage, "请联系团队管理员")

	// Fallback enabled when personal permanent balance is 0 -> explains both team reason and personal permanent balance.
	InvalidateCLITeamBillingCache(7)
	store.profile.PersonalFallback = true
	evalFB := EvaluateCLIBilling(context.Background(), store, 7, 5, false, "minimax-h3")
	require.False(t, evalFB.Sufficient)
	require.Equal(t, 402, evalFB.HTTPStatus)
	require.Equal(t, "INSUFFICIENT_BALANCE", evalFB.ReasonCode)
	require.Equal(t, "personal_fallback_insufficient", evalFB.DetailReason)
	require.ErrorIs(t, evalFB.Err, ErrInsufficientBalance)
	require.Contains(t, evalFB.UserMessage, "您的团队每日个人预算已达上限")
	require.Contains(t, evalFB.UserMessage, "个人可用永久余额同样不足")

	// Manager sees self-service team workspace guidance instead of "contact admin".
	InvalidateCLITeamBillingCache(7)
	store.profile.PersonalFallback = false
	store.profile.MemberRole = "admin"
	store.profile.MemberDailyCap = 0
	store.live.TeamBalance = 1
	evalAdmin := EvaluateCLIBilling(context.Background(), store, 7, 5, false, "minimax-h3")
	require.False(t, evalAdmin.Sufficient)
	require.ErrorIs(t, evalAdmin.Err, ErrCLITeamBalanceInsufficient)
	require.Contains(t, evalAdmin.UserMessage, "请前往「团队工作区」为团队充值")
}

func TestPeekCLITeamWalletStatus_CoarseOnlyAndInflightAware(t *testing.T) {
	walletReader := &zeroWalletInflightReader{val: decimal.NewFromInt(10)}
	restore := SetCLITeamInflightReadersForTest(zeroBudgetInflightReader{}, walletReader)
	t.Cleanup(restore)

	profile := &ActiveCLITeamProfile{
		UserID:          7,
		TeamID:          10,
		TeamName:        "内容组",
		PrincipalUserID: 999,
		MemberDailyCap:  50,
	}
	store := &fakeCLITeamStore{
		profile: profile,
		live:    CLITeamLiveSpendSnapshot{TeamBalance: 100, MemberDailySpend: 50},
	}

	st := PeekCLITeamWalletStatus(context.Background(), store, profile)
	require.True(t, st.TeamWalletEligible)
	require.Equal(t, CLITeamWalletStatusAvailable, st.TeamWalletStatus)
	require.NotNil(t, st.MemberBudget)
	require.True(t, st.MemberBudget.Exhausted)
	require.Equal(t, 0., *st.MemberBudget.DailyRemaining)

	// Redis inflight consumes the entire balance -> status becomes "empty".
	walletReader.val = decimal.NewFromInt(100)
	stEmpty := PeekCLITeamWalletStatus(context.Background(), store, profile)
	require.Equal(t, CLITeamWalletStatusEmpty, stEmpty.TeamWalletStatus)

	// Missing Redis reader degrades gracefully to "unknown" rather than crashing /me.
	restoreNil := SetCLITeamInflightReadersForTest(nil, nil)
	defer restoreNil()
	stUnknown := PeekCLITeamWalletStatus(context.Background(), store, profile)
	require.Equal(t, CLITeamWalletStatusUnknown, stUnknown.TeamWalletStatus)
}
