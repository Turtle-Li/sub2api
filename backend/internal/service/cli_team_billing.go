package service

import (
	"context"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/shopspring/decimal"
)

var (
	ErrCLITeamBalanceInsufficient = infraerrors.New(402, "TEAM_BALANCE_INSUFFICIENT", "团队可用余额不足（如需在团队余额不足时使用个人余额，请在团队工作区开启自动回退开关）")
	ErrCLITeamBudgetExceeded      = infraerrors.New(402, "TEAM_BUDGET_EXCEEDED", "已超出团队或成员预算上限（如需改用个人余额，请在团队工作区开启自动回退开关）")
	ErrCLITeamModelForbidden      = infraerrors.New(403, "TEAM_MODEL_FORBIDDEN", "当前模型不在团队或成员允许的模型白名单内")
)

// ActiveCLITeamProfile holds the cacheable membership & policy metadata for a user's
// single active team. Balances are NEVER cached here; admission checks live DB funds.
type ActiveCLITeamProfile struct {
	UserID                    int64
	TeamID                    int64
	TeamName                  string
	PrincipalUserID           int64
	BillingTimezone           string
	BillingMode               string
	OveragePolicy             string
	PersonalFallback          bool
	MemberDailyCap            float64
	MemberMonthlyCap          float64
	TeamDailyCap              float64
	TeamMonthlyCap            float64
	TeamAllowedModels         []string
	MemberAllowedModels       []string
	TeamEffectiveConcurrency  int
	TeamRPMLimit              int
	MemberConcurrencyLimit    int
	MemberPersonalConcurrency int
	MemberRPMLimit            int
}

// AllowsWalletCLI reports whether the team's billing mode permits wallet-funded CLI calls.
func (p *ActiveCLITeamProfile) AllowsWalletCLI() bool {
	if p == nil {
		return false
	}
	mode := strings.TrimSpace(p.BillingMode)
	if mode == "" || mode == TeamBillingBalance {
		return true
	}
	return mode == TeamBillingSeat && strings.TrimSpace(p.OveragePolicy) == TeamOverageWallet
}

// AllowsModel enforces the intersection of team-level and member-level model allowlists.
// Empty allowlist means unrestricted at that level.
func (p *ActiveCLITeamProfile) AllowsModel(model string) bool {
	if p == nil {
		return true
	}
	target := strings.TrimSpace(model)
	if target == "" {
		return true
	}
	return cliModelAllowedByList(p.TeamAllowedModels, target) && cliModelAllowedByList(p.MemberAllowedModels, target)
}

func cliModelAllowedByList(allowed []string, model string) bool {
	if len(allowed) == 0 {
		return true
	}
	for _, entry := range allowed {
		e := strings.TrimSpace(entry)
		if e == "" {
			continue
		}
		if e == "*" || strings.EqualFold(e, model) {
			return true
		}
	}
	return false
}

// CLITeamLiveSpendSnapshot holds live (uncached) available balance and cap spend for admission.
type CLITeamLiveSpendSnapshot struct {
	TeamBalance      float64
	MemberDailySpend float64
	MemberMonthSpend float64
	TeamDailySpend   float64
	TeamMonthSpend   float64
}

// CLITeamBillingDecision is the immutable per-request billing target chosen before dispatch.
type CLITeamBillingDecision struct {
	ActorUserID               int64
	BillingUserID             int64
	TeamID                    *int64
	TeamName                  string
	FellBackToPersonal        bool
	HoldRef                   string
	HoldAmount                float64
	TeamEffectiveConcurrency  int
	TeamRPMLimit              int
	MemberConcurrencyLimit    int
	MemberPersonalConcurrency int
	MemberRPMLimit            int
}

// CLITeamHoldStore is an optional extension implemented by cliOAuthRepository
// for synchronous CLI operations (TTS) to reserve and release team wallet & budget holds
// before/after upstream execution.
type CLITeamHoldStore interface {
	ReserveCLITeamHold(ctx context.Context, teamID, principalUID, actorUID int64, holdRef string, holdAmount float64, model string) error
	ReleaseCLITeamHold(ctx context.Context, teamID, principalUID, actorUID int64, holdRef string, holdAmount float64) error
}

// CLITeamRedisInflightBudgets holds live Redis balance-mode API-key inflight budget sums.
type CLITeamRedisInflightBudgets struct {
	TeamDaily     decimal.Decimal
	TeamMonthly   decimal.Decimal
	MemberDaily   decimal.Decimal
	MemberMonthly decimal.Decimal
}

type teamBudgetInflightReader interface {
	ReadTeamBudgetInflight(ctx context.Context, teamID int64, dims []TeamBudgetDimension) ([]decimal.Decimal, error)
}

type teamWalletInflightReader interface {
	ReadInflightBalance(ctx context.Context, userID int64) (decimal.Decimal, error)
}

var (
	cliTeamInflightMu           sync.RWMutex
	cliTeamInflightReader       teamBudgetInflightReader
	cliTeamWalletInflightReader teamWalletInflightReader
)

// RegisterCLITeamInflightBudgetReader wires the BillingCacheService's Redis team budget
// and wallet inflight readers so CLI and balance-mode API keys share one strict availability view.
func RegisterCLITeamInflightBudgetReader(svc *BillingCacheService) {
	cliTeamInflightMu.Lock()
	defer cliTeamInflightMu.Unlock()
	if svc == nil || svc.cache == nil {
		cliTeamInflightReader = nil
		cliTeamWalletInflightReader = nil
		return
	}
	if r, ok := svc.cache.(teamBudgetInflightReader); ok {
		cliTeamInflightReader = r
	} else {
		cliTeamInflightReader = nil
	}
	if w, ok := svc.cache.(teamWalletInflightReader); ok {
		cliTeamWalletInflightReader = w
	} else {
		cliTeamWalletInflightReader = nil
	}
}

// SetCLITeamInflightReadersForTest installs stub inflight readers for unit tests without Redis.
func SetCLITeamInflightReadersForTest(budgetReader teamBudgetInflightReader, walletReader teamWalletInflightReader) func() {
	cliTeamInflightMu.Lock()
	prevB := cliTeamInflightReader
	prevW := cliTeamWalletInflightReader
	cliTeamInflightReader = budgetReader
	cliTeamWalletInflightReader = walletReader
	cliTeamInflightMu.Unlock()
	return func() {
		cliTeamInflightMu.Lock()
		cliTeamInflightReader = prevB
		cliTeamWalletInflightReader = prevW
		cliTeamInflightMu.Unlock()
	}
}

// ReadCLITeamRedisWalletInflight returns active Redis wallet inflight reservations for a
// team principal. Fails closed with ErrTeamBillingUnavailable if the Redis reader is missing
// or errors so CLI and balance-mode API keys can never double-allocate the same cash balance.
func ReadCLITeamRedisWalletInflight(ctx context.Context, principalUID int64) (decimal.Decimal, error) {
	if principalUID <= 0 {
		return decimal.Zero, nil
	}
	cliTeamInflightMu.RLock()
	reader := cliTeamWalletInflightReader
	cliTeamInflightMu.RUnlock()
	if reader == nil {
		return decimal.Zero, ErrTeamBillingUnavailable
	}
	rctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	v, err := reader.ReadInflightBalance(rctx, principalUID)
	if err != nil {
		return decimal.Zero, ErrTeamBillingUnavailable.WithCause(err)
	}
	if v.IsNegative() {
		return decimal.Zero, nil
	}
	return v.Round(UsageBillingMonetaryScale), nil
}

// ReadCLITeamRedisBudgetInflightForDims queries live Redis balance-mode API-key inflight budget
// reservations for an arbitrary ordered slice of budget dimensions. Fails closed if the reader
// is unavailable, errors, or returns fewer entries than requested.
func ReadCLITeamRedisBudgetInflightForDims(ctx context.Context, teamID int64, dims []TeamBudgetDimension) ([]decimal.Decimal, error) {
	if len(dims) == 0 {
		return nil, nil
	}
	if teamID <= 0 {
		return nil, ErrTeamBillingUnavailable
	}
	cliTeamInflightMu.RLock()
	reader := cliTeamInflightReader
	cliTeamInflightMu.RUnlock()
	if reader == nil {
		return nil, ErrTeamBillingUnavailable
	}
	rctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	vals, err := reader.ReadTeamBudgetInflight(rctx, teamID, dims)
	if err != nil {
		return nil, ErrTeamBillingUnavailable.WithCause(err)
	}
	if len(vals) != len(dims) {
		return nil, ErrTeamBillingUnavailable
	}
	return vals, nil
}

// ReadCLITeamRedisInflightBudgets queries live balance-mode API-key inflight reservations
// from Redis for the 4 team/member × daily/monthly budget dimensions.
// Fails closed if Redis reader is absent, errors, or returns mismatched dimension count.
func ReadCLITeamRedisInflightBudgets(ctx context.Context, teamID, memberUserID int64, dailyKey, monthlyKey string) (CLITeamRedisInflightBudgets, error) {
	var out CLITeamRedisInflightBudgets
	if teamID <= 0 || dailyKey == "" || monthlyKey == "" {
		return out, nil
	}
	dims := []TeamBudgetDimension{
		{Scope: "team", ID: teamID, Period: "daily", Key: dailyKey},
		{Scope: "team", ID: teamID, Period: "monthly", Key: monthlyKey},
	}
	if memberUserID > 0 {
		dims = append(dims,
			TeamBudgetDimension{Scope: "member", ID: memberUserID, Period: "daily", Key: dailyKey},
			TeamBudgetDimension{Scope: "member", ID: memberUserID, Period: "monthly", Key: monthlyKey},
		)
	}
	vals, err := ReadCLITeamRedisBudgetInflightForDims(ctx, teamID, dims)
	if err != nil {
		return out, err
	}
	out.TeamDaily = vals[0]
	out.TeamMonthly = vals[1]
	if len(vals) >= 4 {
		out.MemberDaily = vals[2]
		out.MemberMonthly = vals[3]
	}
	return out, nil
}

func (d CLITeamBillingDecision) IsTeam() bool {
	return d.TeamID != nil && *d.TeamID > 0 && d.EffectiveBillingUserID() != d.ActorUserID
}

func (d CLITeamBillingDecision) EffectiveBillingUserID() int64 {
	if d.BillingUserID > 0 {
		return d.BillingUserID
	}
	return d.ActorUserID
}

// CLITeamBillingStore provides DB lookups for single-team CLI billing priority.
type CLITeamBillingStore interface {
	FindActiveCLITeam(ctx context.Context, userID int64) (*ActiveCLITeamProfile, error)
	ReadCLITeamLiveSpend(ctx context.Context, profile *ActiveCLITeamProfile) (CLITeamLiveSpendSnapshot, error)
	CanFundCLI(ctx context.Context, userID int64, amount float64, allowBonus bool) (bool, error)
}

type cliBillingDecisionCtxKey struct{}

// WithCLIBillingDecision attaches the resolved billing target (team principal or personal user)
// to the request context so downstream media reservations/settlements bill the chosen wallet.
func WithCLIBillingDecision(ctx context.Context, d CLITeamBillingDecision) context.Context {
	return context.WithValue(ctx, cliBillingDecisionCtxKey{}, d)
}

func CLIBillingDecisionFromContext(ctx context.Context) (CLITeamBillingDecision, bool) {
	if ctx == nil {
		return CLITeamBillingDecision{}, false
	}
	d, ok := ctx.Value(cliBillingDecisionCtxKey{}).(CLITeamBillingDecision)
	return d, ok
}

// EffectiveCLIBillingUserID returns the team principal user ID when a team billing decision
// is present on ctx, otherwise falls back to fallbackUserID.
func EffectiveCLIBillingUserID(ctx context.Context, fallbackUserID int64) (billingUserID int64, teamID *int64) {
	if d, ok := CLIBillingDecisionFromContext(ctx); ok && d.EffectiveBillingUserID() > 0 {
		return d.EffectiveBillingUserID(), d.TeamID
	}
	return fallbackUserID, nil
}

const cliTeamProfileCacheTTL = 10 * time.Second

type cachedCLITeamProfile struct {
	profile   *ActiveCLITeamProfile
	expiresAt time.Time
}

var (
	cliTeamCacheMu    sync.RWMutex
	cliTeamCache      = make(map[int64]cachedCLITeamProfile)
	cliTeamCacheEpoch atomic.Uint64
)

// InvalidateCLITeamBillingCache evicts cached team membership/preference metadata for a user.
// Must be called AFTER the mutating DB transaction commits.
// Bumping cliTeamCacheEpoch prevents an in-flight pre-commit DB read from repopulating stale data.
func InvalidateCLITeamBillingCache(userID int64) {
	if userID <= 0 {
		return
	}
	cliTeamCacheMu.Lock()
	cliTeamCacheEpoch.Add(1)
	delete(cliTeamCache, userID)
	cliTeamCacheMu.Unlock()
}

// InvalidateAllCLITeamBillingCache clears all cached profiles (e.g. when a team policy/status changes).
// Must be called AFTER the mutating DB transaction commits.
func InvalidateAllCLITeamBillingCache() {
	cliTeamCacheMu.Lock()
	cliTeamCacheEpoch.Add(1)
	cliTeamCache = make(map[int64]cachedCLITeamProfile)
	cliTeamCacheMu.Unlock()
}

func loadActiveCLITeamCached(ctx context.Context, store CLITeamBillingStore, userID int64) (*ActiveCLITeamProfile, error) {
	if store == nil || userID <= 0 {
		return nil, nil
	}
	now := time.Now()
	cliTeamCacheMu.RLock()
	if item, ok := cliTeamCache[userID]; ok && now.Before(item.expiresAt) {
		cliTeamCacheMu.RUnlock()
		return item.profile, nil
	}
	epochBefore := cliTeamCacheEpoch.Load()
	cliTeamCacheMu.RUnlock()

	profile, err := store.FindActiveCLITeam(ctx, userID)
	if err != nil {
		return nil, err
	}
	cliTeamCacheMu.Lock()
	if cliTeamCacheEpoch.Load() == epochBefore {
		if len(cliTeamCache) > 4096 {
			cliTeamCache = make(map[int64]cachedCLITeamProfile)
		}
		cliTeamCache[userID] = cachedCLITeamProfile{
			profile:   profile,
			expiresAt: time.Now().Add(cliTeamProfileCacheTTL),
		}
	}
	cliTeamCacheMu.Unlock()
	return profile, nil
}

func cliTeamBudgetPeriodKeysService(tzName string, now time.Time) (dailyKey, monthlyKey string) {
	loc, err := time.LoadLocation(strings.TrimSpace(tzName))
	if err != nil || loc == nil {
		loc = time.UTC
	}
	local := now.In(loc)
	return local.Format("2006-01-02"), local.Format("2006-01")
}

// PeekActiveCLITeamProfile exposes the user's active CLI team profile (for /cli/v1/me and UI status).
func PeekActiveCLITeamProfile(ctx context.Context, store CLITeamBillingStore, userID int64) (*ActiveCLITeamProfile, error) {
	return loadActiveCLITeamCached(ctx, store, userID)
}

// ResolveCLIBillingDecision implements team-first CLI billing priority without model restriction.
func ResolveCLIBillingDecision(
	ctx context.Context,
	store CLITeamBillingStore,
	actorUserID int64,
	amount float64,
	allowBonusPersonal bool,
) (CLITeamBillingDecision, error) {
	return ResolveCLIBillingDecisionWithModel(ctx, store, actorUserID, amount, allowBonusPersonal, "")
}

// ResolveCLIBillingDecisionWithModel implements team-first CLI billing priority with live
// wallet availability, authoritative budget cap enforcement, billing mode/overage policy, and model allowlist checks:
//  1. If the user is not an active member of an active team -> personal wallet.
//  2. If the user is in an active team -> check model allowlist, billing mode, live available balance & caps:
//     - Permitted, sufficient & within caps -> charge team principal wallet.
//     - Model forbidden -> fail closed 403 TEAM_MODEL_FORBIDDEN unless personal fallback enabled.
//     - Insufficient or cap exceeded or wallet overage disabled:
//     * cli_personal_fallback == false (default) -> fail closed with 402 TEAM_BALANCE_INSUFFICIENT / TEAM_BUDGET_EXCEEDED.
//     * cli_personal_fallback == true -> fall back to personal wallet check.
func ResolveCLIBillingDecisionWithModel(
	ctx context.Context,
	store CLITeamBillingStore,
	actorUserID int64,
	amount float64,
	allowBonusPersonal bool,
	model string,
) (CLITeamBillingDecision, error) {
	personal := CLITeamBillingDecision{
		ActorUserID:   actorUserID,
		BillingUserID: actorUserID,
	}
	if store == nil || actorUserID <= 0 {
		return personal, nil
	}
	if amount < 0 || math.IsNaN(amount) || math.IsInf(amount, 0) {
		return personal, ErrInsufficientBalance
	}

	profile, err := loadActiveCLITeamCached(ctx, store, actorUserID)
	if err != nil {
		return personal, err
	}
	if profile == nil || profile.TeamID <= 0 || profile.PrincipalUserID <= 0 {
		if amount > 0 {
			ok, err := store.CanFundCLI(ctx, actorUserID, amount, allowBonusPersonal)
			if err != nil {
				return personal, err
			}
			if !ok {
				return personal, ErrInsufficientBalance
			}
		}
		return personal, nil
	}

	// Enforce team/member model allowlist strictly (a restricted model is never silently billed to team).
	if !profile.AllowsModel(model) {
		if !profile.PersonalFallback {
			return personal, ErrCLITeamModelForbidden
		}
		return fallbackToPersonalCLIWallet(ctx, store, personal, actorUserID, amount, allowBonusPersonal)
	}

	// Seat-subscription teams without wallet overage cannot fund wallet-based CLI calls.
	if !profile.AllowsWalletCLI() {
		if !profile.PersonalFallback {
			return personal, ErrCLITeamBalanceInsufficient
		}
		return fallbackToPersonalCLIWallet(ctx, store, personal, actorUserID, amount, allowBonusPersonal)
	}

	live, err := store.ReadCLITeamLiveSpend(ctx, profile)
	if err != nil {
		return personal, err
	}

	if amount > 0 {
		walletInflight, walletErr := ReadCLITeamRedisWalletInflight(ctx, profile.PrincipalUserID)
		if walletErr != nil {
			return personal, walletErr
		}
		live.TeamBalance -= walletInflight.InexactFloat64()
		if live.TeamBalance < 0 {
			live.TeamBalance = 0
		}
	}

	if profile.MemberDailyCap > 0 || profile.MemberMonthlyCap > 0 || profile.TeamDailyCap > 0 || profile.TeamMonthlyCap > 0 {
		dailyKey, monthlyKey := cliTeamBudgetPeriodKeysService(profile.BillingTimezone, time.Now())
		inflight, inflightErr := ReadCLITeamRedisInflightBudgets(ctx, profile.TeamID, actorUserID, dailyKey, monthlyKey)
		if inflightErr != nil {
			return personal, inflightErr
		}
		live.TeamDailySpend += inflight.TeamDaily.InexactFloat64()
		live.TeamMonthSpend += inflight.TeamMonthly.InexactFloat64()
		live.MemberDailySpend += inflight.MemberDaily.InexactFloat64()
		live.MemberMonthSpend += inflight.MemberMonthly.InexactFloat64()
	}

	const eps = 1e-8
	budgetExceeded := (profile.MemberDailyCap > 0 && live.MemberDailySpend+amount > profile.MemberDailyCap+eps) ||
		(profile.MemberMonthlyCap > 0 && live.MemberMonthSpend+amount > profile.MemberMonthlyCap+eps) ||
		(profile.TeamDailyCap > 0 && live.TeamDailySpend+amount > profile.TeamDailyCap+eps) ||
		(profile.TeamMonthlyCap > 0 && live.TeamMonthSpend+amount > profile.TeamMonthlyCap+eps)
	balanceInsufficient := amount > 0 && live.TeamBalance+eps < amount

	if !budgetExceeded && !balanceInsufficient {
		tid := profile.TeamID
		return CLITeamBillingDecision{
			ActorUserID:               actorUserID,
			BillingUserID:             profile.PrincipalUserID,
			TeamID:                    &tid,
			TeamName:                  profile.TeamName,
			TeamEffectiveConcurrency:  profile.TeamEffectiveConcurrency,
			TeamRPMLimit:              profile.TeamRPMLimit,
			MemberConcurrencyLimit:    profile.MemberConcurrencyLimit,
			MemberPersonalConcurrency: profile.MemberPersonalConcurrency,
			MemberRPMLimit:            profile.MemberRPMLimit,
		}, nil
	}

	// Team cannot cover this request. Never silently charge personal wallet unless explicitly enabled.
	if !profile.PersonalFallback {
		if budgetExceeded {
			return personal, ErrCLITeamBudgetExceeded
		}
		return personal, ErrCLITeamBalanceInsufficient
	}

	return fallbackToPersonalCLIWallet(ctx, store, personal, actorUserID, amount, allowBonusPersonal)
}

func fallbackToPersonalCLIWallet(
	ctx context.Context,
	store CLITeamBillingStore,
	personal CLITeamBillingDecision,
	actorUserID int64,
	amount float64,
	allowBonusPersonal bool,
) (CLITeamBillingDecision, error) {
	if amount > 0 {
		ok, err := store.CanFundCLI(ctx, actorUserID, amount, allowBonusPersonal)
		if err != nil {
			return personal, err
		}
		if !ok {
			return personal, ErrInsufficientBalance
		}
	}
	personal.FellBackToPersonal = true
	return personal, nil
}
