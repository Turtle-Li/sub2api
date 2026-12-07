package service

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/shopspring/decimal"
)

const (
	TeamBillingBalance = "balance"
	TeamBillingSeat    = "seat_subscription"
	TeamOverageBlock   = "block"
	TeamOveragePool    = "overage_pool"
	TeamOverageWallet  = "fallback_balance"
	TeamGrantSeats     = "add_seats"
	TeamGrantPool      = "topup_pool"
)

var (
	ErrTeamSubscriptionDisabled          = infraerrors.Forbidden("TEAM_SEAT_SUBSCRIPTION_DISABLED", "Team subscriptions are disabled for new writes")
	ErrTeamSubscriptionActiveCycleExists = infraerrors.Conflict("TEAM_SUBSCRIPTION_ACTIVE_CYCLE_EXISTS", "The team still has an active or scheduled subscription cycle")
	ErrTeamSubscriptionInflightHolds     = infraerrors.Conflict("TEAM_SUBSCRIPTION_INFLIGHT_HOLDS_EXIST", "The team still has in-flight subscription funding holds")
	ErrTeamRedeemUseWorkspace            = infraerrors.BadRequest("TEAM_REDEEM_CODE_USE_WORKSPACE", "Redeem this code in the team workspace")
	ErrTeamRedeemUnavailable             = infraerrors.NotFound("TEAM_REDEEM_CODE_UNAVAILABLE", "Team redemption code is unavailable")
	ErrTeamRedeemUsed                    = infraerrors.Conflict("TEAM_REDEEM_CODE_USED", "Team redemption code has already been used")
	ErrTeamSubscriptionNoActive          = infraerrors.Conflict("TEAM_SUBSCRIPTION_NO_ACTIVE_CYCLE", "The team does not have an active subscription cycle")
	ErrTeamSubscriptionChanged           = infraerrors.Conflict("TEAM_SUBSCRIPTION_CYCLE_CHANGED", "The team subscription cycle has changed")
	ErrTeamSeatAssigned                  = infraerrors.Conflict("TEAM_SEAT_ALREADY_ASSIGNED", "The member already holds a seat in this cycle")
	ErrTeamSeatLimit                     = infraerrors.Conflict("TEAM_SEAT_LIMIT_EXCEEDED", "The subscription seat limit would be exceeded")
	ErrTeamRedeemRateLimited             = infraerrors.TooManyRequests("TEAM_REDEEM_RATE_LIMITED", "Too many team redemption attempts")
)

func ValidTeamBillingMode(mode string) bool {
	return mode == TeamBillingBalance || mode == TeamBillingSeat
}

func NormalizeTeamRedeemCode(code string) string { return strings.ToUpper(strings.TrimSpace(code)) }
func IsTeamRedeemCode(code string) bool {
	return strings.HasPrefix(NormalizeTeamRedeemCode(code), "TM-")
}

var teamSubscriptionAmountPattern = regexp.MustCompile(`^[0-9]{1,12}(\.[0-9]{1,8})?$`)

func ParseTeamSubscriptionAmount(s string) (decimal.Decimal, error) {
	if !teamSubscriptionAmountPattern.MatchString(s) {
		return decimal.Zero, ErrTeamInvalid
	}
	d, err := decimal.NewFromString(s)
	if err != nil {
		return decimal.Zero, ErrTeamInvalid
	}
	return d, nil
}

func ValidTeamOveragePolicy(s string) bool {
	return s == TeamOverageBlock || s == TeamOveragePool || s == TeamOverageWallet
}

// TeamSubscriptionInput contains action-specific fields, validated as one unit.
// Pointers distinguish absent fields from explicitly supplied zero values.
type TeamSubscriptionInput struct {
	SeatCount    *int    `json:"seat_count,omitempty"`
	PerSeatQuota *string `json:"per_seat_quota,omitempty"`
	CycleDays    *int    `json:"cycle_days,omitempty"`
	CycleCount   *int    `json:"cycle_count,omitempty"`
	PoolQuota    *string `json:"pool_quota,omitempty"`
}

func (i TeamSubscriptionInput) Validate(action string) error {
	seats := i.SeatCount != nil && *i.SeatCount >= 1 && *i.SeatCount <= 1000 && i.PerSeatQuota != nil
	if seats {
		n, err := ParseTeamSubscriptionAmount(*i.PerSeatQuota)
		seats = err == nil && n.IsPositive()
	}
	pool := decimal.Zero
	if i.PoolQuota != nil {
		var err error
		pool, err = ParseTeamSubscriptionAmount(*i.PoolQuota)
		if err != nil {
			return err
		}
	}
	switch action {
	case TeamBillingSeat:
		if seats && i.CycleDays != nil && *i.CycleDays >= 1 && *i.CycleDays <= 31 && i.CycleCount != nil && *i.CycleCount >= 1 && *i.CycleCount <= 24 {
			return nil
		}
	case TeamGrantSeats:
		if seats && i.PoolQuota == nil && i.CycleDays == nil && i.CycleCount == nil {
			return nil
		}
	case TeamGrantPool:
		if pool.IsPositive() && i.SeatCount == nil && i.PerSeatQuota == nil && i.CycleDays == nil && i.CycleCount == nil {
			return nil
		}
	}
	return ErrTeamInvalid
}

type TeamRedeemCodeCreate struct {
	TeamSubscriptionInput
	Count           int        `json:"count"`
	Action          string     `json:"code_action"`
	AllowCreateTeam *bool      `json:"allow_create_team,omitempty"`
	BindTeamID      *int64     `json:"bind_team_id,omitempty"`
	ExpiresAt       *time.Time `json:"expires_at,omitempty"`
	Notes           string     `json:"notes,omitempty"`
	IdempotencyKey  string     `json:"idempotency_key"`
}

type TeamRedeemCodePatch struct {
	Status    *string         `json:"status"`
	ExpiresAt json.RawMessage `json:"expires_at"`
	Notes     *string         `json:"notes"`
}

type TeamSubscriptionGrant struct {
	TeamSubscriptionInput
	Action          string `json:"action"`
	ExpectedCycleID *int64 `json:"expected_cycle_id,omitempty"`
	Reason          string `json:"reason"`
	IdempotencyKey  string `json:"idempotency_key"`
}

type TeamRedeemCreateTeam struct {
	TeamCreate
	Code            string `json:"code"`
	BillingTimezone string `json:"billing_timezone"`
}

type TeamSubscriptionStore interface {
	TeamSubscription(context.Context, int64, int64, bool) (json.RawMessage, error)
	TeamSubscriptionLedger(context.Context, int64, int64, int64, int) (json.RawMessage, error)
	TeamSubscriptionWalletRequiresStepUp(context.Context, int64, int64, int64) (bool, error)
	SetTeamSubscriptionPolicy(context.Context, int64, int64, string, int64) (json.RawMessage, error)
	AssignTeamSubscriptionSeat(context.Context, int64, int64, int64, *int64, int64) (json.RawMessage, error)
	PreviewTeamRedeemCode(context.Context, int64, *int64, string) (json.RawMessage, error)
	RedeemTeamSubscription(context.Context, int64, int64, string, *int64) (json.RawMessage, error)
	CreateTeamViaRedeemCode(context.Context, int64, TeamRedeemCreateTeam) (json.RawMessage, error)
	ListTeamRedeemCodes(context.Context, string, string, string, int, int) (json.RawMessage, error)
	CreateTeamRedeemCodes(context.Context, int64, TeamRedeemCodeCreate) (json.RawMessage, error)
	PatchTeamRedeemCode(context.Context, int64, int64, TeamRedeemCodePatch) (json.RawMessage, error)
	DeleteTeamRedeemCode(context.Context, int64, int64) error
	GrantTeamSubscription(context.Context, int64, int64, TeamSubscriptionGrant) (json.RawMessage, error)
	RevokeTeamSubscriptionCycle(context.Context, int64, int64, int64, string, string) (json.RawMessage, error)
}
