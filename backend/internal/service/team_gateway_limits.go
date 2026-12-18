package service

import (
	"context"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/google/uuid"
	"golang.org/x/sync/singleflight"
)

var (
	ErrTeamInsufficientBalance = infraerrors.Forbidden("TEAM_INSUFFICIENT_BALANCE", "团队钱包余额不足，请联系团队管理员充值。")
	ErrTeamBillingUnavailable  = infraerrors.ServiceUnavailable("BILLING_SERVICE_UNAVAILABLE", "团队计费暂不可用，请稍后重试。")
	ErrTeamRPMExceeded         = infraerrors.TooManyRequests("TEAM_RPM_EXCEEDED", "团队成员或 API Key 的每分钟请求次数已达上限。")
	ErrTeamConcurrencyExceeded = infraerrors.TooManyRequests("TEAM_CONCURRENCY_EXCEEDED", "团队成员或 API Key 的并发请求数已达上限。")
)

type TeamBudgetCounter struct {
	Spent      float64
	ExactSpent string // PG NUMERIC(20,8) text for atomic budget comparisons.
	Generation int64  // Monotone committed request count for this exact period row.
}

type teamBudgetReader interface {
	ReadTeamBudgetCounters(context.Context, int64, []TeamBudgetDimension) ([]TeamBudgetCounter, error)
}

const teamGatewayLeaseTTL = 15 * time.Minute

type teamBudgetLease struct {
	release     func(context.Context)
	stopRenewal func()
}

type teamBudgetCache interface {
	AdmitTeamBudget(context.Context, int64, []TeamBudgetDimension, []TeamBudgetCounter, string, float64) (int, error)
	RenewTeamBudget(context.Context, int64, []TeamBudgetDimension, string, float64) (bool, error)
	ReleaseTeamBudget(context.Context, int64, []TeamBudgetDimension, []TeamBudgetCounter, string, float64) error
	CheckTeamRPM(context.Context, int64, []TeamRequestScope) (bool, error)
}

type teamBudgetRead struct {
	counters []TeamBudgetCounter
	until    time.Time
}

type teamBudgetProtection struct {
	mu           sync.Mutex
	reads        map[string]teamBudgetRead
	dbOpenUntil  time.Time
	single       singleflight.Group
	activeReads  chan struct{}
	redisRetryAt time.Time
}

func (p *teamBudgetProtection) read(ctx context.Context, repo teamBudgetReader, teamID int64, dims []TeamBudgetDimension, allowCached bool) ([]TeamBudgetCounter, error) {
	var id strings.Builder
	_, _ = id.WriteString(strconv.FormatInt(teamID, 10))
	for _, d := range dims {
		_, _ = id.WriteString("/" + d.Scope + "/" + strconv.FormatInt(d.ID, 10) + "/" + d.Period + "/" + d.Key)
	}
	key := id.String()
	p.mu.Lock()
	prior := p.reads[key]
	if allowCached && time.Now().Before(prior.until) {
		p.mu.Unlock()
		return prior.counters, nil
	}
	if time.Now().Before(p.dbOpenUntil) {
		p.mu.Unlock()
		return nil, ErrTeamBillingUnavailable
	}
	if p.activeReads == nil {
		p.activeReads = make(chan struct{}, 16)
	}
	activeReads := p.activeReads
	p.mu.Unlock()
	// Limit aggregate DB pressure as well as duplicate reads for one scope set.
	ch := p.single.DoChan(key, func() (any, error) {
		select {
		case activeReads <- struct{}{}:
			defer func() { <-activeReads }()
		default:
			return nil, ErrTeamBillingUnavailable
		}
		readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 750*time.Millisecond)
		defer cancel()
		counters, err := repo.ReadTeamBudgetCounters(readCtx, teamID, dims)
		if err != nil || len(counters) != len(dims) {
			p.mu.Lock()
			p.dbOpenUntil = time.Now().Add(2 * time.Second)
			p.mu.Unlock()
			return nil, ErrTeamBillingUnavailable.WithCause(err)
		}
		p.mu.Lock()
		if p.reads == nil || len(p.reads) >= 512 {
			p.reads = make(map[string]teamBudgetRead)
		}
		p.reads[key] = teamBudgetRead{counters, time.Now().Add(2 * time.Second)}
		p.mu.Unlock()
		return counters, nil
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case result := <-ch:
		if result.Err != nil {
			return nil, result.Err
		}
		counters, ok := result.Val.([]TeamBudgetCounter)
		if !ok {
			return nil, ErrTeamBillingUnavailable
		}
		return counters, nil
	}
}

func (k *APIKey) teamBudgetDimensions(ownOnly bool) ([]TeamBudgetDimension, error) {
	dims, err := k.teamBudgetDimensionsForReservation()
	if err != nil {
		return nil, err
	}
	capped := dims[:0]
	for _, d := range dims {
		if d.Cap > 0 && (!ownOnly || d.Scope == "member" || d.Scope == "api_key") {
			capped = append(capped, d)
		}
	}
	return capped, nil
}

func (k *APIKey) teamBudgetDimensionsForReservation() ([]TeamBudgetDimension, error) {
	if k == nil || k.Team == nil {
		return nil, nil
	}
	if k.TeamAttribution == nil {
		return nil, ErrTeamBillingUnavailable
	}
	policy := TeamUsageBilling{Policy: *k.Team, Project: k.TeamAttribution.project, At: k.TeamAttribution.at}
	dims, err := policy.BudgetDimensionsForKey(k.ID)
	if err != nil {
		return nil, ErrTeamBillingUnavailable.WithCause(err)
	}
	return dims, nil
}

func teamBudgetExceeded(d TeamBudgetDimension) error {
	labels := map[string]string{"team": "团队", "member": "团队成员", "api_key": "团队 API Key", "project": "团队项目"}
	period := "每日"
	if d.Period == "monthly" {
		period = "每月"
	}
	scope := strings.ToUpper(d.Scope)
	switch scope {
	case "TEAM":
		scope = ""
	case "API_KEY":
		scope = "KEY_"
	default:
		scope += "_"
	}
	return infraerrors.TooManyRequests("TEAM_"+scope+strings.ToUpper(d.Period)+"_BUDGET_EXCEEDED", labels[d.Scope]+period+"预算不足，请联系团队管理员。")
}

func TeamBillingReason(err error) string {
	reason := infraerrors.Reason(err)
	switch reason {
	case "TEAM_SEAT_QUOTA_EXCEEDED", "TEAM_OVERAGE_POOL_EXHAUSTED", "TEAM_SEAT_NOT_ASSIGNED", "TEAM_SERVICE_KEY_REQUIRES_OVERAGE_FUNDING", "TEAM_SUBSCRIPTION_EXPIRED":
		return reason
	}
	if reason == "TEAM_INSUFFICIENT_BALANCE" || (strings.HasPrefix(reason, "TEAM_") && strings.HasSuffix(reason, "_BUDGET_EXCEEDED")) {
		return reason
	}
	return ""
}

// CheckTeamBudget checks budget without reserving or consuming RPM. It is also
// safe to invoke before a WebSocket handshake (where there is no model yet).
func (s *BillingCacheService) CheckTeamBudget(ctx context.Context, key *APIKey) error {
	_, err := s.teamBudgetAdmission(ctx, key, 0, "")
	return err
}

func (s *BillingCacheService) teamBudgetAdmission(ctx context.Context, key *APIKey, amount float64, token string) (*teamBudgetLease, error) {
	dims, err := key.teamBudgetDimensions(false)
	if err != nil || len(dims) == 0 {
		return nil, err
	}
	if s == nil || amount < 0 || math.IsNaN(amount) || math.IsInf(amount, 0) {
		return nil, ErrTeamBillingUnavailable
	}
	cache, cacheOK := s.cache.(teamBudgetCache)
	repo, repoOK := s.apiKeyRateLimitLoader.(teamBudgetReader)
	if !repoOK {
		return nil, ErrTeamBillingUnavailable
	}
	teamID := key.Team.TeamID
	s.teamBudgetReads.mu.Lock()
	redisOpen := time.Now().Before(s.teamBudgetReads.redisRetryAt)
	s.teamBudgetReads.mu.Unlock()
	if cacheOK && !redisOpen {
		var counters []TeamBudgetCounter
		if token != "" {
			// A cap can be enabled after previously uncapped usage and a worker can
			// crash after SQL commit. Reserve against a fresh PG observation; the
			// Lua generation fence still covers races with concurrent settlement.
			counters, err = s.teamBudgetReads.read(ctx, repo, teamID, dims, false)
			if err != nil {
				return nil, err
			}
		}
		attempt := func() (int, error) {
			redisCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
			defer cancel()
			return cache.AdmitTeamBudget(redisCtx, teamID, dims, counters, token, amount)
		}
		blocked, redisErr := attempt()
		if redisErr == nil && blocked == -1 {
			counters, err = s.teamBudgetReads.read(ctx, repo, teamID, dims, false)
			if err != nil {
				return nil, err
			}
			blocked, redisErr = attempt()
		}
		if redisErr == nil && blocked >= 0 {
			if blocked > 0 {
				return nil, teamBudgetExceeded(dims[blocked-1])
			}
			if token == "" {
				return nil, nil
			}
			return &teamBudgetLease{
				release: s.releaseTeamBudget(cache, repo, teamID, dims, token, amount),
				stopRenewal: startTeamLeaseRenewal(func(ctx context.Context) (bool, error) {
					return cache.RenewTeamBudget(ctx, teamID, dims, token, amount)
				}),
			}, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		s.teamBudgetReads.mu.Lock()
		s.teamBudgetReads.redisRetryAt = time.Now().Add(time.Second)
		s.teamBudgetReads.mu.Unlock()
	}
	// PG can prove a cap is already exhausted; it cannot see outstanding
	// reservations on another node. Never admit capped paid work without Redis.
	counters, err := s.teamBudgetReads.read(ctx, repo, teamID, dims, true)
	if err != nil {
		return nil, err
	}
	for i, d := range dims {
		if counters[i].Spent >= d.Cap || counters[i].Spent+amount > d.Cap {
			return nil, teamBudgetExceeded(d)
		}
	}
	return nil, ErrTeamBillingUnavailable
}

func (s *BillingCacheService) releaseTeamBudget(cache teamBudgetCache, repo teamBudgetReader, teamID int64, dims []TeamBudgetDimension, token string, amount float64) func(context.Context) {
	if token == "" {
		return nil
	}
	return func(ctx context.Context) {
		// Do not join an older admission's PG read: this read must start after
		// settlement. On failure keep the lease until TTL, not a stale undercount.
		counters, err := repo.ReadTeamBudgetCounters(ctx, teamID, dims)
		if err == nil && len(counters) == len(dims) {
			_ = cache.ReleaseTeamBudget(ctx, teamID, dims, counters, token, amount)
		}
	}
}

func (s *BillingCacheService) ReserveTeamInflight(ctx context.Context, key *APIKey, res *InflightReservation, amount float64) (*InflightReservation, error) {
	if key == nil || key.Team == nil {
		return res, nil
	}
	cleanup, err := s.teamBudgetAdmission(ctx, key, amount, uuid.NewString())
	if err != nil {
		res.Release()
		return nil, err
	}
	if cleanup == nil {
		return res, nil
	}
	if res == nil {
		res = &InflightReservation{amount: amount}
		res.refs.Store(1)
	}
	res.teamRelease = cleanup.release
	res.stopTeamRenewal = cleanup.stopRenewal
	return res, nil
}

func (s *BillingCacheService) TeamOwnBudgetRemaining(ctx context.Context, key *APIKey) (*float64, error) {
	dims, err := key.teamBudgetDimensions(true)
	if err != nil || len(dims) == 0 {
		return nil, err
	}
	if s == nil {
		return nil, ErrTeamBillingUnavailable
	}
	repo, ok := s.apiKeyRateLimitLoader.(teamBudgetReader)
	if !ok {
		return nil, ErrTeamBillingUnavailable
	}
	counters, err := s.teamBudgetReads.read(ctx, repo, key.Team.TeamID, dims, false)
	if err != nil {
		return nil, err
	}
	remaining := math.Inf(1)
	for i, d := range dims {
		remaining = math.Min(remaining, math.Max(0, d.Cap-counters[i].Spent))
	}
	return &remaining, nil
}

func (s *APIKeyService) CheckTeamGatewayBudget(ctx context.Context, key *APIKey) error {
	return s.meteredBalanceCache.CheckTeamBudget(ctx, key)
}

type TeamRequestScope struct {
	Scope string
	ID    int64
	Limit int
}

func (k *APIKey) teamRequestScopes(rpm bool) []TeamRequestScope {
	if k == nil || k.Team == nil {
		return nil
	}
	if rpm {
		var result []TeamRequestScope
		if member := k.Team.MemberUserID; member != nil && k.Team.Member.RPMLimit > 0 {
			result = append(result, TeamRequestScope{"member", *member, k.Team.Member.RPMLimit})
		}
		if k.Team.Binding.RPMLimit > 0 {
			result = append(result, TeamRequestScope{"api_key", k.ID, k.Team.Binding.RPMLimit})
		}
		return result
	}
	var result []TeamRequestScope
	if member := k.Team.MemberUserID; member != nil && *member > 0 {
		// Always track member in-flight concurrency (limit=0 tracks without rejecting)
		// so admin user lists can observe live team concurrency per user.
		effectiveLimit := ResolveEffectiveTeamMemberConcurrency(
			k.Team.Member.ConcurrencyLimit,
			k.Team.MemberPersonalConcurrency,
		)
		result = append(result, TeamRequestScope{"member", *member, effectiveLimit})
	}
	if k.Team.Binding.ConcurrencyLimit > 0 {
		result = append(result, TeamRequestScope{"api_key", k.ID, k.Team.Binding.ConcurrencyLimit})
	}
	return result
}

func (s *BillingCacheService) checkTeamRPM(ctx context.Context, key *APIKey) error {
	scopes := key.teamRequestScopes(true)
	if len(scopes) == 0 {
		return nil
	}
	cache, ok := s.cache.(teamBudgetCache)
	if !ok {
		return ErrTeamBillingUnavailable
	}
	allowed, err := cache.CheckTeamRPM(ctx, key.Team.TeamID, scopes)
	if err != nil {
		return ErrTeamBillingUnavailable.WithCause(err)
	}
	if !allowed {
		return ErrTeamRPMExceeded
	}
	return nil
}

type teamConcurrencyCache interface {
	AcquireTeamSlots(context.Context, int64, []TeamRequestScope, string) (bool, error)
	RenewTeamSlots(context.Context, int64, []TeamRequestScope, string) (bool, error)
	ReleaseTeamSlots(context.Context, int64, []TeamRequestScope, string) error
}

func (s *ConcurrencyService) AcquireTeamRequestSlots(ctx context.Context, key *APIKey) (func(), error) {
	return s.AcquireTeamRequestSlotsForOwner(ctx, ctx, key)
}

// AcquireTeamRequestSlotsForOwner separates the cancellable cache request from
// the lifetime of an admitted turn, which can outlive a downstream disconnect.
func (s *ConcurrencyService) AcquireTeamRequestSlotsForOwner(ctx, ownerCtx context.Context, key *APIKey) (func(), error) {
	scopes := key.teamRequestScopes(false)
	if len(scopes) == 0 {
		return noopRelease, nil
	}
	hasHardLimit := false
	for _, sc := range scopes {
		if sc.Limit > 0 {
			hasHardLimit = true
			break
		}
	}
	if s == nil || s.cache == nil {
		if hasHardLimit {
			return nil, ErrTeamBillingUnavailable
		}
		return noopRelease, nil
	}
	cache, ok := s.cache.(teamConcurrencyCache)
	if !ok {
		if hasHardLimit {
			return nil, ErrTeamBillingUnavailable
		}
		return noopRelease, nil
	}
	token := uuid.NewString()
	allowed, err := cache.AcquireTeamSlots(ctx, key.Team.TeamID, scopes, token)
	if err != nil {
		if hasHardLimit {
			return nil, ErrTeamBillingUnavailable.WithCause(err)
		}
		return noopRelease, nil
	}
	if !allowed {
		return nil, ErrTeamConcurrencyExceeded
	}
	stopRenewal := startTeamLeaseRenewal(func(ctx context.Context) (bool, error) {
		return cache.RenewTeamSlots(ctx, key.Team.TeamID, scopes, token)
	})
	var once sync.Once
	release := func() {
		once.Do(func() {
			stopRenewal()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = cache.ReleaseTeamSlots(ctx, key.Team.TeamID, scopes, token)
		})
	}
	stop := context.AfterFunc(ownerCtx, release)
	return func() { stop(); release() }, nil
}

func startTeamLeaseRenewal(renew func(context.Context) (bool, error)) func() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(teamGatewayLeaseTTL / 3)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				op, stop := context.WithTimeout(ctx, 500*time.Millisecond)
				alive, err := renew(op)
				stop()
				if err == nil && !alive {
					return // The token expired; never recreate an unadmitted lease.
				}
			}
		}
	}()
	return func() { cancel(); <-done }
}

// AcquireCLITeamRequestGuard enforces the team's shared RPM and concurrency slots
// (team principal total RPM via IncrementUserRPM + member RPM via CheckTeamRPM +
// team principal total concurrency + member concurrency) for synchronous team-billed
// CLI operations (TTS, voice enrollment), using the exact same Redis keys as team API keys.
// Whenever a limit is configured (> 0), missing/failing enforcement fails closed.
func AcquireCLITeamRequestGuard(
	ctx context.Context,
	d CLITeamBillingDecision,
	concurrency *ConcurrencyService,
	billingCache *BillingCacheService,
) (func(), error) {
	if !d.IsTeam() {
		return noopRelease, nil
	}
	teamID := *d.TeamID

	// 1a. Enforce team principal total RPM using the EXACT same user RPM counter as team API keys.
	if d.TeamRPMLimit > 0 {
		if billingCache == nil || billingCache.userRPMCache == nil {
			return nil, ErrTeamBillingUnavailable
		}
		count, err := billingCache.userRPMCache.IncrementUserRPM(ctx, d.EffectiveBillingUserID())
		if err != nil {
			return nil, ErrTeamBillingUnavailable.WithCause(err)
		}
		if count > d.TeamRPMLimit {
			return nil, ErrTeamRPMExceeded
		}
	}

	// 1b. Enforce member-level team RPM cap (shared with member's team API keys).
	if d.MemberRPMLimit > 0 && d.ActorUserID > 0 {
		if billingCache == nil || billingCache.cache == nil {
			return nil, ErrTeamBillingUnavailable
		}
		cache, ok := billingCache.cache.(teamBudgetCache)
		if !ok {
			return nil, ErrTeamBillingUnavailable
		}
		scopes := []TeamRequestScope{{Scope: "member", ID: d.ActorUserID, Limit: d.MemberRPMLimit}}
		allowed, err := cache.CheckTeamRPM(ctx, teamID, scopes)
		if err != nil {
			return nil, ErrTeamBillingUnavailable.WithCause(err)
		}
		if !allowed {
			return nil, ErrTeamRPMExceeded
		}
	}

	// 2. Acquire team principal total concurrency slot (shared with team API keys).
	var principalRelease func()
	if d.TeamEffectiveConcurrency > 0 {
		if concurrency == nil {
			return nil, ErrTeamBillingUnavailable
		}
		res, err := concurrency.AcquireUserSlot(ctx, d.EffectiveBillingUserID(), d.TeamEffectiveConcurrency)
		if err != nil {
			return nil, ErrTeamBillingUnavailable.WithCause(err)
		}
		if res == nil || !res.Acquired {
			return nil, ErrTeamConcurrencyExceeded
		}
		principalRelease = res.ReleaseFunc
	}

	// 3. Acquire/track member-level team concurrency slot (shared with member's team API keys).
	var memberRelease func()
	effectiveMemberConc := ResolveEffectiveTeamMemberConcurrency(d.MemberConcurrencyLimit, d.MemberPersonalConcurrency)
	if d.ActorUserID > 0 && (effectiveMemberConc > 0 || (concurrency != nil && concurrency.cache != nil)) {
		if effectiveMemberConc > 0 && (concurrency == nil || concurrency.cache == nil) {
			if principalRelease != nil {
				principalRelease()
			}
			return nil, ErrTeamBillingUnavailable
		}
		var cache teamConcurrencyCache
		var ok bool
		if concurrency != nil && concurrency.cache != nil {
			cache, ok = concurrency.cache.(teamConcurrencyCache)
		}
		if !ok {
			if effectiveMemberConc > 0 {
				if principalRelease != nil {
					principalRelease()
				}
				return nil, ErrTeamBillingUnavailable
			}
		} else {
			scopes := []TeamRequestScope{{Scope: "member", ID: d.ActorUserID, Limit: effectiveMemberConc}}
			token := uuid.NewString()
			allowed, err := cache.AcquireTeamSlots(ctx, teamID, scopes, token)
			if err != nil {
				if effectiveMemberConc > 0 {
					if principalRelease != nil {
						principalRelease()
					}
					return nil, ErrTeamBillingUnavailable.WithCause(err)
				}
			} else if !allowed {
				if principalRelease != nil {
					principalRelease()
				}
				return nil, ErrTeamConcurrencyExceeded
			} else {
				stopRenewal := startTeamLeaseRenewal(func(rctx context.Context) (bool, error) {
					return cache.RenewTeamSlots(rctx, teamID, scopes, token)
				})
				var memberOnce sync.Once
				memberRelease = func() {
					memberOnce.Do(func() {
						stopRenewal()
						rctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
						defer cancel()
						_ = cache.ReleaseTeamSlots(rctx, teamID, scopes, token)
					})
				}
			}
		}
	}

	var once sync.Once
	release := func() {
		once.Do(func() {
			if memberRelease != nil {
				memberRelease()
			}
			if principalRelease != nil {
				principalRelease()
			}
		})
	}
	stop := context.AfterFunc(ctx, release)
	return func() { stop(); release() }, nil
}
