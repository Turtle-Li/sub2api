package service

import (
	"context"
	"errors"
	"math"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/google/uuid"
)

var (
	ErrTeamSeatQuotaExceeded    = infraerrors.TooManyRequests("TEAM_SEAT_QUOTA_EXCEEDED", "The member's subscription seat quota is exhausted")
	ErrTeamOveragePoolExhausted = infraerrors.TooManyRequests("TEAM_OVERAGE_POOL_EXHAUSTED", "The subscription overage pool is exhausted")
	ErrTeamSeatNotAssigned      = infraerrors.Forbidden("TEAM_SEAT_NOT_ASSIGNED", "The team member does not hold a subscription seat")
	ErrTeamServiceKeyFunding    = infraerrors.Forbidden("TEAM_SERVICE_KEY_REQUIRES_OVERAGE_FUNDING", "Service keys require overage funding")
	ErrTeamSubscriptionExpired  = infraerrors.Forbidden("TEAM_SUBSCRIPTION_EXPIRED", "The team subscription has no active cycle")
)

func (k *APIKey) IsSeatSubscriptionKey() bool {
	return k != nil && k.Team != nil && k.Team.BillingMode == TeamBillingSeat
}

func TeamBudgetExceeded(d TeamBudgetDimension) error { return teamBudgetExceeded(d) }

type teamSubscriptionFundingStore interface {
	CheckTeamSubscriptionFunding(context.Context, *APIKey) error
	ReserveTeamSubscriptionFunding(context.Context, *APIKey, string, float64, []TeamBudgetDimension, time.Duration) error
	ReleaseTeamSubscriptionFunding(context.Context, int64, string) error
	RenewTeamSubscriptionFunding(context.Context, int64, string, time.Duration) (bool, error)
	ReadTeamSubscriptionUsage(context.Context, *APIKey) (any, error)
}

func (s *BillingCacheService) teamSubscriptionFundingStore() (teamSubscriptionFundingStore, error) {
	if s != nil {
		if repo, ok := s.apiKeyRateLimitLoader.(teamSubscriptionFundingStore); ok {
			return repo, nil
		}
	}
	return nil, ErrTeamBillingUnavailable
}

func teamFundingError(err error) error {
	if err == nil || TeamBillingReason(err) != "" || errors.Is(err, ErrTeamBillingUnavailable) {
		return err
	}
	return ErrTeamBillingUnavailable.WithCause(err)
}

func (s *BillingCacheService) CheckTeamSubscriptionFunding(ctx context.Context, key *APIKey) error {
	if !key.IsSeatSubscriptionKey() {
		return nil
	}
	repo, err := s.teamSubscriptionFundingStore()
	if err != nil {
		return err
	}
	return teamFundingError(repo.CheckTeamSubscriptionFunding(ctx, key))
}

func (s *APIKeyService) CheckTeamSubscriptionFunding(ctx context.Context, key *APIKey) error {
	return s.meteredBalanceCache.CheckTeamSubscriptionFunding(ctx, key)
}

func (s *BillingCacheService) ReadTeamSubscriptionUsage(ctx context.Context, key *APIKey) (any, error) {
	repo, err := s.teamSubscriptionFundingStore()
	if err != nil {
		return nil, err
	}
	return repo.ReadTeamSubscriptionUsage(ctx, key)
}

func (s *BillingCacheService) reserveTeamSubscription(ctx context.Context, key *APIKey, estimate float64) (*InflightReservation, error) {
	if estimate < 0 || math.IsNaN(estimate) || math.IsInf(estimate, 0) {
		return nil, ErrTeamBillingUnavailable
	}
	repo, err := s.teamSubscriptionFundingStore()
	if err != nil {
		return nil, err
	}
	token := uuid.NewString()
	// Carry uncapped scopes too: a cap enabled while this request is in
	// flight must include its estimate in the next admission decision.
	dims, err := key.teamBudgetDimensionsForReservation()
	if err != nil {
		return nil, err
	}
	if err = repo.ReserveTeamSubscriptionFunding(ctx, key, token, estimate, dims, teamGatewayLeaseTTL); err != nil {
		return nil, teamFundingError(err)
	}
	// Even explicitly free calls keep the admitted authorization snapshot; there
	// is no money reserved, but the command still uses the same durable receipt.
	res := &InflightReservation{amount: estimate, teamFundingToken: token}
	res.refs.Store(1)
	res.teamRelease = func(relCtx context.Context) { _ = repo.ReleaseTeamSubscriptionFunding(relCtx, key.Team.TeamID, token) }
	res.stopTeamRenewal = startTeamLeaseRenewal(func(renewCtx context.Context) (bool, error) {
		return repo.RenewTeamSubscriptionFunding(renewCtx, key.Team.TeamID, token, teamGatewayLeaseTTL)
	})
	return res, nil
}

func (r *InflightReservation) TeamFundingToken() string {
	if r == nil {
		return ""
	}
	return r.teamFundingToken
}

type mandatoryTeamBillingContextKey struct{}

func WithMandatoryTeamUsage(ctx context.Context) context.Context {
	return context.WithValue(ctx, mandatoryTeamBillingContextKey{}, true)
}
func MandatoryTeamUsage(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(mandatoryTeamBillingContextKey{}).(bool)
	return v
}
