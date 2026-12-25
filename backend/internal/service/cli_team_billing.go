package service

import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/shopspring/decimal"
)

const (
	CLITeamWalletStatusAvailable   = "available"
	CLITeamWalletStatusEmpty       = "empty"
	CLITeamWalletStatusNotEligible = "not_eligible"
	CLITeamWalletStatusUnknown     = "unknown"
)

var (
	ErrCLITeamBalanceInsufficient = infraerrors.New(402, "TEAM_BALANCE_INSUFFICIENT", "团队可用余额不足，请联系团队管理员充值（如需改用个人余额，可在团队工作区开启个人余额自动回退）")
	ErrCLITeamBudgetExceeded      = infraerrors.New(402, "TEAM_BUDGET_EXCEEDED", "已超出团队或成员预算上限，请联系团队管理员调整预算（如需改用个人余额，可在团队工作区开启个人余额自动回退）")
	ErrCLITeamModelForbidden      = infraerrors.New(403, "TEAM_MODEL_FORBIDDEN", "当前模型不在团队或成员允许的模型白名单内，请联系团队管理员调整模型权限")
)

// ActiveCLITeamProfile holds the cacheable membership & policy metadata for a user's
// single active team. Balances are NEVER cached here; admission checks live DB funds.
type ActiveCLITeamProfile struct {
	UserID                    int64
	TeamID                    int64
	TeamName                  string
	PrincipalUserID           int64
	MemberRole                string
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

// NormalizedMemberRole returns the canonical role name for the active team member.
func (p *ActiveCLITeamProfile) NormalizedMemberRole() string {
	if p == nil {
		return ""
	}
	role := strings.ToLower(strings.TrimSpace(p.MemberRole))
	if role == "" {
		return "member"
	}
	return role
}

// IsTeamManager reports whether the member can recharge or adjust budgets in the team workspace.
func (p *ActiveCLITeamProfile) IsTeamManager() bool {
	role := p.NormalizedMemberRole()
	return role == "owner" || role == "admin"
}

// CLITeamMemberBudgetView exposes ONLY the caller's own configured daily/monthly budget caps
// and remaining allowance, never the team's aggregate caps or wallet balance.
type CLITeamMemberBudgetView struct {
	DailyCap         *float64 `json:"daily_cap"`
	DailyRemaining   *float64 `json:"daily_remaining"`
	MonthlyCap       *float64 `json:"monthly_cap"`
	MonthlyRemaining *float64 `json:"monthly_remaining"`
	Exhausted        bool     `json:"exhausted"`
}

// CLITeamWalletStatus exposes coarse team wallet availability without leaking numeric team balances.
type CLITeamWalletStatus struct {
	TeamWalletEligible bool                     `json:"team_wallet_eligible"`
	TeamWalletStatus   string                   `json:"team_wallet_status"`
	MemberBudget       *CLITeamMemberBudgetView `json:"member_budget,omitempty"`
}

// CLIBillingEvaluation captures both the billing target and a user-friendly explanation
// shared by zero-charge quotes and payable submissions.
type CLIBillingEvaluation struct {
	Decision           CLITeamBillingDecision
	Sufficient         bool
	HTTPStatus         int
	ReasonCode         string
	DetailReason       string
	UserMessage        string
	FallbackReason     string
	FallbackReasonText string
	Err                error
	TeamID             *int64
	TeamName           string
	TeamRole           string
	PersonalFallback   bool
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
	if len(allowed) == 0 || digitalHumanListContains(allowed, model) {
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

func roundCLICurrencyAmount(v float64) float64 {
	if v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*1e6) / 1e6
}

func cliCurrencyAmountPtr(v float64) *float64 {
	r := roundCLICurrencyAmount(v)
	return &r
}

// PeekCLITeamWalletStatus resolves a privacy-preserving availability status for /cli/v1/me.
// It NEVER returns the team principal's numeric balance or team-wide budget caps/spend.
// Only coarse availability ("available" | "empty" | "not_eligible" | "unknown") and the
// caller's own member budget caps/remaining are returned.
func PeekCLITeamWalletStatus(ctx context.Context, store CLITeamBillingStore, profile *ActiveCLITeamProfile) CLITeamWalletStatus {
	if profile == nil || profile.TeamID <= 0 || profile.PrincipalUserID <= 0 {
		return CLITeamWalletStatus{
			TeamWalletEligible: false,
			TeamWalletStatus:   CLITeamWalletStatusNotEligible,
		}
	}
	if !profile.AllowsWalletCLI() {
		return CLITeamWalletStatus{
			TeamWalletEligible: false,
			TeamWalletStatus:   CLITeamWalletStatusNotEligible,
		}
	}
	out := CLITeamWalletStatus{
		TeamWalletEligible: true,
		TeamWalletStatus:   CLITeamWalletStatusUnknown,
	}
	if store == nil {
		return out
	}

	live, err := store.ReadCLITeamLiveSpend(ctx, profile)
	if err != nil {
		return out
	}

	const eps = 1e-8
	if walletInflight, walletErr := ReadCLITeamRedisWalletInflight(ctx, profile.PrincipalUserID); walletErr == nil {
		avail := live.TeamBalance - walletInflight.InexactFloat64()
		if avail > eps {
			out.TeamWalletStatus = CLITeamWalletStatusAvailable
		} else {
			out.TeamWalletStatus = CLITeamWalletStatusEmpty
		}
	}

	if profile.MemberDailyCap > 0 || profile.MemberMonthlyCap > 0 {
		view := &CLITeamMemberBudgetView{}
		if profile.MemberDailyCap > 0 {
			view.DailyCap = cliCurrencyAmountPtr(profile.MemberDailyCap)
		}
		if profile.MemberMonthlyCap > 0 {
			view.MonthlyCap = cliCurrencyAmountPtr(profile.MemberMonthlyCap)
		}
		dailyKey, monthlyKey := cliTeamBudgetPeriodKeysService(profile.BillingTimezone, time.Now())
		dims := []TeamBudgetDimension{
			{Scope: "member", ID: profile.UserID, Period: "daily", Key: dailyKey},
			{Scope: "member", ID: profile.UserID, Period: "monthly", Key: monthlyKey},
		}
		if vals, inflightErr := ReadCLITeamRedisBudgetInflightForDims(ctx, profile.TeamID, dims); inflightErr == nil && len(vals) == 2 {
			memberDaily := live.MemberDailySpend + vals[0].InexactFloat64()
			memberMonth := live.MemberMonthSpend + vals[1].InexactFloat64()
			if profile.MemberDailyCap > 0 {
				rem := math.Max(0, profile.MemberDailyCap-memberDaily)
				view.DailyRemaining = cliCurrencyAmountPtr(rem)
				if rem <= eps {
					view.Exhausted = true
				}
			}
			if profile.MemberMonthlyCap > 0 {
				rem := math.Max(0, profile.MemberMonthlyCap-memberMonth)
				view.MonthlyRemaining = cliCurrencyAmountPtr(rem)
				if rem <= eps {
					view.Exhausted = true
				}
			}
		}
		out.MemberBudget = view
	}

	return out
}

func formatTeamLabel(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "所属团队"
	}
	return "团队「" + trimmed + "」"
}

func teamAdminActionHint(profile *ActiveCLITeamProfile, action string) string {
	if profile != nil && profile.IsTeamManager() {
		return fmt.Sprintf("请前往「团队工作区」%s，或开启个人余额自动回退。", action)
	}
	return fmt.Sprintf("请联系团队管理员%s；如需改用个人余额，可在「团队工作区」开启个人余额自动回退。", action)
}

func formatPersonalInsufficientMessage(allowBonusPersonal bool) string {
	if allowBonusPersonal {
		return "当前个人可用余额（含赠金）不足，请先充值后再试。"
	}
	return "当前个人可用永久余额不足（本功能仅支持永久余额，不支持赠金），请先充值后再试。"
}

func formatFallbackPersonalInsufficientMessage(profile *ActiveCLITeamProfile, teamReasonText string, allowBonusPersonal bool) string {
	teamLabel := formatTeamLabel(profile.TeamName)
	var personalDetail string
	if allowBonusPersonal {
		personalDetail = "个人可用余额（含赠金）同样不足"
	} else {
		personalDetail = "个人可用永久余额同样不足（本功能仅支持永久余额，不支持赠金）"
	}
	if profile != nil && profile.IsTeamManager() {
		return fmt.Sprintf("%s当前无法支付本次费用（%s），自动回退到个人钱包后，%s。请前往「团队工作区」处理团队额度，或为个人账户充值。", teamLabel, teamReasonText, personalDetail)
	}
	return fmt.Sprintf("%s当前无法支付本次费用（%s），自动回退到您的个人钱包后，%s。请联系团队管理员处理团队额度，或为个人账户充值。", teamLabel, teamReasonText, personalDetail)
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
	eval := EvaluateCLIBilling(ctx, store, actorUserID, amount, allowBonusPersonal, model)
	if eval.Err != nil {
		return eval.Decision, eval.Err
	}
	return eval.Decision, nil
}

// EvaluateCLIBilling runs the authoritative team-first CLI billing evaluation and returns
// both the billing decision and a role-aware, user-friendly explanation for quotes and errors.
func EvaluateCLIBilling(
	ctx context.Context,
	store CLITeamBillingStore,
	actorUserID int64,
	amount float64,
	allowBonusPersonal bool,
	model string,
) CLIBillingEvaluation {
	personal := CLITeamBillingDecision{
		ActorUserID:   actorUserID,
		BillingUserID: actorUserID,
	}
	if store == nil || actorUserID <= 0 {
		return CLIBillingEvaluation{Decision: personal, Sufficient: true}
	}
	if amount < 0 || math.IsNaN(amount) || math.IsInf(amount, 0) {
		msg := formatPersonalInsufficientMessage(allowBonusPersonal)
		return CLIBillingEvaluation{
			Decision:     personal,
			Sufficient:   false,
			HTTPStatus:   402,
			ReasonCode:   "INSUFFICIENT_BALANCE",
			DetailReason: "invalid_amount",
			UserMessage:  msg,
			Err:          infraerrors.BadRequest("INSUFFICIENT_BALANCE", msg),
		}
	}

	profile, err := loadActiveCLITeamCached(ctx, store, actorUserID)
	if err != nil {
		return CLIBillingEvaluation{
			Decision:     personal,
			Sufficient:   false,
			HTTPStatus:   503,
			ReasonCode:   "CLI_FUNDING_UNAVAILABLE",
			DetailReason: "team_profile_unavailable",
			UserMessage:  "暂时无法确认团队计费状态，请稍后重试。",
			Err:          err,
		}
	}
	if profile == nil || profile.TeamID <= 0 || profile.PrincipalUserID <= 0 {
		if amount > 0 {
			ok, err := store.CanFundCLI(ctx, actorUserID, amount, allowBonusPersonal)
			if err != nil {
				return CLIBillingEvaluation{
					Decision:     personal,
					Sufficient:   false,
					HTTPStatus:   503,
					ReasonCode:   "CLI_FUNDING_UNAVAILABLE",
					DetailReason: "personal_balance_unavailable",
					UserMessage:  "暂时无法确认账户可用余额，请稍后重试。",
					Err:          err,
				}
			}
			if !ok {
				msg := formatPersonalInsufficientMessage(allowBonusPersonal)
				return CLIBillingEvaluation{
					Decision:     personal,
					Sufficient:   false,
					HTTPStatus:   402,
					ReasonCode:   "INSUFFICIENT_BALANCE",
					DetailReason: "personal_insufficient",
					UserMessage:  msg,
					Err:          infraerrors.BadRequest("INSUFFICIENT_BALANCE", msg),
				}
			}
		}
		return CLIBillingEvaluation{
			Decision:    personal,
			Sufficient:  true,
			UserMessage: "本次预计使用个人钱包支付，当前余额充足。",
		}
	}

	tid := profile.TeamID
	baseEval := CLIBillingEvaluation{
		Decision:         personal,
		TeamID:           &tid,
		TeamName:         profile.TeamName,
		TeamRole:         profile.NormalizedMemberRole(),
		PersonalFallback: profile.PersonalFallback,
	}
	teamLabel := formatTeamLabel(profile.TeamName)

	// Enforce team/member model allowlist strictly (a restricted model is never silently billed to team).
	if !profile.AllowsModel(model) {
		reasonText := "当前模型不在团队允许的模型范围内"
		if !profile.PersonalFallback {
			modelHint := ""
			if m := strings.TrimSpace(model); m != "" {
				modelHint = fmt.Sprintf("（%s）", m)
			}
			msg := fmt.Sprintf("当前模型%s不在%s允许使用的模型白名单内。%s", modelHint, teamLabel, teamAdminActionHint(profile, "放开该模型权限"))
			baseEval.HTTPStatus = 403
			baseEval.ReasonCode = "TEAM_MODEL_FORBIDDEN"
			baseEval.DetailReason = "team_model_forbidden"
			baseEval.UserMessage = msg
			baseEval.Err = infraerrors.New(403, "TEAM_MODEL_FORBIDDEN", msg)
			return baseEval
		}
		return evaluateFallbackToPersonalCLIWallet(ctx, store, baseEval, profile, actorUserID, amount, allowBonusPersonal, "team_model_forbidden", reasonText)
	}

	// Seat-subscription teams without wallet overage cannot fund wallet-based CLI calls.
	if !profile.AllowsWalletCLI() {
		reasonText := "团队当前为席位订阅模式且未开启钱包超额扣费"
		if !profile.PersonalFallback {
			msg := fmt.Sprintf("%s当前为席位订阅模式且未开启团队钱包超额扣费，暂不支持由团队公账支付创作工具费用。%s", teamLabel, teamAdminActionHint(profile, "开启超额钱包扣费"))
			baseEval.HTTPStatus = 402
			baseEval.ReasonCode = "TEAM_BALANCE_INSUFFICIENT"
			baseEval.DetailReason = "team_wallet_not_eligible"
			baseEval.UserMessage = msg
			baseEval.Err = infraerrors.New(402, "TEAM_BALANCE_INSUFFICIENT", msg)
			return baseEval
		}
		return evaluateFallbackToPersonalCLIWallet(ctx, store, baseEval, profile, actorUserID, amount, allowBonusPersonal, "team_wallet_not_eligible", reasonText)
	}

	live, err := store.ReadCLITeamLiveSpend(ctx, profile)
	if err != nil {
		baseEval.HTTPStatus = 503
		baseEval.ReasonCode = "CLI_FUNDING_UNAVAILABLE"
		baseEval.DetailReason = "team_live_spend_unavailable"
		baseEval.UserMessage = "暂时无法确认团队可用额度，请稍后重试。"
		baseEval.Err = err
		return baseEval
	}

	if amount > 0 {
		walletInflight, walletErr := ReadCLITeamRedisWalletInflight(ctx, profile.PrincipalUserID)
		if walletErr != nil {
			baseEval.HTTPStatus = 503
			baseEval.ReasonCode = "CLI_FUNDING_UNAVAILABLE"
			baseEval.DetailReason = "team_wallet_inflight_unavailable"
			baseEval.UserMessage = "暂时无法确认团队可用余额，请稍后重试。"
			baseEval.Err = walletErr
			return baseEval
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
			baseEval.HTTPStatus = 503
			baseEval.ReasonCode = "CLI_FUNDING_UNAVAILABLE"
			baseEval.DetailReason = "team_budget_inflight_unavailable"
			baseEval.UserMessage = "暂时无法确认团队预算额度，请稍后重试。"
			baseEval.Err = inflightErr
			return baseEval
		}
		live.TeamDailySpend += inflight.TeamDaily.InexactFloat64()
		live.TeamMonthSpend += inflight.TeamMonthly.InexactFloat64()
		live.MemberDailySpend += inflight.MemberDaily.InexactFloat64()
		live.MemberMonthSpend += inflight.MemberMonthly.InexactFloat64()
	}

	const eps = 1e-8
	memberDailyExceeded := profile.MemberDailyCap > 0 && live.MemberDailySpend+amount > profile.MemberDailyCap+eps
	memberMonthlyExceeded := profile.MemberMonthlyCap > 0 && live.MemberMonthSpend+amount > profile.MemberMonthlyCap+eps
	teamDailyExceeded := profile.TeamDailyCap > 0 && live.TeamDailySpend+amount > profile.TeamDailyCap+eps
	teamMonthlyExceeded := profile.TeamMonthlyCap > 0 && live.TeamMonthSpend+amount > profile.TeamMonthlyCap+eps
	budgetExceeded := memberDailyExceeded || memberMonthlyExceeded || teamDailyExceeded || teamMonthlyExceeded
	balanceInsufficient := amount > 0 && live.TeamBalance+eps < amount

	if !budgetExceeded && !balanceInsufficient {
		baseEval.Sufficient = true
		baseEval.Decision = CLITeamBillingDecision{
			ActorUserID:               actorUserID,
			BillingUserID:             profile.PrincipalUserID,
			TeamID:                    &tid,
			TeamName:                  profile.TeamName,
			TeamEffectiveConcurrency:  profile.TeamEffectiveConcurrency,
			TeamRPMLimit:              profile.TeamRPMLimit,
			MemberConcurrencyLimit:    profile.MemberConcurrencyLimit,
			MemberPersonalConcurrency: profile.MemberPersonalConcurrency,
			MemberRPMLimit:            profile.MemberRPMLimit,
		}
		baseEval.UserMessage = fmt.Sprintf("本次预计使用%s公账支付，当前团队额度充足，无需个人余额。", teamLabel)
		return baseEval
	}

	var detailReason, reasonText, msg string
	if budgetExceeded {
		switch {
		case memberDailyExceeded:
			detailReason = "member_daily_budget_exceeded"
			reasonText = "您的团队每日个人预算已达上限"
			msg = fmt.Sprintf("您在%s的每日个人预算剩余额度不足，无法支付本次费用。%s", teamLabel, teamAdminActionHint(profile, "调高您的每日预算上限"))
		case memberMonthlyExceeded:
			detailReason = "member_monthly_budget_exceeded"
			reasonText = "您的团队每月个人预算已达上限"
			msg = fmt.Sprintf("您在%s的每月个人预算剩余额度不足，无法支付本次费用。%s", teamLabel, teamAdminActionHint(profile, "调高您的每月预算上限"))
		case teamDailyExceeded:
			detailReason = "team_daily_budget_exceeded"
			reasonText = "团队每日总预算已达上限"
			msg = fmt.Sprintf("%s的每日总预算已达上限，暂无法继续扣费。%s", teamLabel, teamAdminActionHint(profile, "调高团队每日预算上限"))
		default:
			detailReason = "team_monthly_budget_exceeded"
			reasonText = "团队每月总预算已达上限"
			msg = fmt.Sprintf("%s的每月总预算已达上限，暂无法继续扣费。%s", teamLabel, teamAdminActionHint(profile, "调高团队每月预算上限"))
		}
		if !profile.PersonalFallback {
			baseEval.HTTPStatus = 402
			baseEval.ReasonCode = "TEAM_BUDGET_EXCEEDED"
			baseEval.DetailReason = detailReason
			baseEval.UserMessage = msg
			baseEval.Err = infraerrors.New(402, "TEAM_BUDGET_EXCEEDED", msg)
			return baseEval
		}
		return evaluateFallbackToPersonalCLIWallet(ctx, store, baseEval, profile, actorUserID, amount, allowBonusPersonal, detailReason, reasonText)
	}

	detailReason = "team_balance_insufficient"
	reasonText = "团队公账可用余额不足"
	msg = fmt.Sprintf("%s当前可用余额不足，无法支付本次费用。%s", teamLabel, teamAdminActionHint(profile, "为团队充值"))
	if !profile.PersonalFallback {
		baseEval.HTTPStatus = 402
		baseEval.ReasonCode = "TEAM_BALANCE_INSUFFICIENT"
		baseEval.DetailReason = detailReason
		baseEval.UserMessage = msg
		baseEval.Err = infraerrors.New(402, "TEAM_BALANCE_INSUFFICIENT", msg)
		return baseEval
	}

	return evaluateFallbackToPersonalCLIWallet(ctx, store, baseEval, profile, actorUserID, amount, allowBonusPersonal, detailReason, reasonText)
}

func evaluateFallbackToPersonalCLIWallet(
	ctx context.Context,
	store CLITeamBillingStore,
	eval CLIBillingEvaluation,
	profile *ActiveCLITeamProfile,
	actorUserID int64,
	amount float64,
	allowBonusPersonal bool,
	fallbackReason string,
	fallbackReasonText string,
) CLIBillingEvaluation {
	eval.FallbackReason = fallbackReason
	eval.FallbackReasonText = fallbackReasonText
	if amount > 0 {
		ok, err := store.CanFundCLI(ctx, actorUserID, amount, allowBonusPersonal)
		if err != nil {
			eval.HTTPStatus = 503
			eval.ReasonCode = "CLI_FUNDING_UNAVAILABLE"
			eval.DetailReason = "personal_fallback_unavailable"
			eval.UserMessage = "暂时无法确认个人回退钱包余额，请稍后重试。"
			eval.Err = err
			return eval
		}
		if !ok {
			msg := formatFallbackPersonalInsufficientMessage(profile, fallbackReasonText, allowBonusPersonal)
			eval.HTTPStatus = 402
			eval.ReasonCode = "INSUFFICIENT_BALANCE"
			eval.DetailReason = "personal_fallback_insufficient"
			eval.UserMessage = msg
			eval.Err = infraerrors.BadRequest("INSUFFICIENT_BALANCE", msg)
			return eval
		}
	}
	eval.Decision.FellBackToPersonal = true
	eval.Sufficient = true
	eval.UserMessage = fmt.Sprintf("%s暂无法扣费（%s），本次将按您的设置自动回退使用个人钱包支付，个人余额充足。", formatTeamLabel(profile.TeamName), fallbackReasonText)
	return eval
}
