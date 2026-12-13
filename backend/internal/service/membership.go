package service

import (
	"context"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	HighestMembershipLevel = 6
	MinMediaStorageQuotaMB = 50
	MaxMediaStorageQuotaMB = 1048576 // 1 TB
	MinMediaRetentionDays  = 1
	MaxMediaRetentionDays  = 3650
	MinMaxCustomVoices     = 0
	MaxMaxCustomVoices     = 20
)

func ValidMembershipLevel(level int) bool { return level >= 0 && level <= HighestMembershipLevel }

func DefaultMaxCustomVoices(level int) int {
	switch level {
	case 2, 3:
		return 2
	case 4, 5, 6:
		return level - 1
	default:
		return 1
	}
}

func DefaultMediaStorageQuotaMB(level int) int {
	switch level {
	case 1:
		return 1024
	case 2:
		return 2048
	case 3:
		return 5120
	case 4:
		return 10240
	case 5:
		return 20480
	case 6:
		return 51200
	default:
		return 512
	}
}

func DefaultMediaRetentionDays(level int) int {
	switch level {
	case 1:
		return 7
	case 2:
		return 14
	case 3:
		return 21
	case 4, 5, 6:
		return 30
	default:
		return 3
	}
}

type MembershipTier struct {
	Level                int      `json:"level"`
	DisplayName          string   `json:"display_name"` // blank uses the localized built-in title
	RequiredRecharge     *float64 `json:"required_recharge"`
	ReferenceConcurrency *int     `json:"reference_concurrency"` // floor concurrency for the tier (higher of account or tier applies)
	BenefitNote          string   `json:"benefit_note"`
	MediaStorageQuotaMB  *int     `json:"media_storage_quota_mb"`
	MediaRetentionDays   *int     `json:"media_retention_days"`
	MaxCustomVoices      *int     `json:"max_custom_voices"`
}

// ResolveEffectiveConcurrency applies the floor-only membership concurrency policy:
//   - accountConcurrency <= 0 means unlimited and is never narrowed by a tier value.
//   - Otherwise, when the user's effective membership tier configures a higher concurrency,
//     return the tier value; manually higher account concurrency always takes precedence.
func ResolveEffectiveConcurrency(accountConcurrency int, tierConcurrency *int) int {
	if accountConcurrency <= 0 {
		return accountConcurrency
	}
	if tierConcurrency != nil && *tierConcurrency > accountConcurrency {
		return *tierConcurrency
	}
	return accountConcurrency
}

type MembershipCatalog struct {
	Revision int64            `json:"revision"`
	Tiers    []MembershipTier `json:"tiers"`
}

type MembershipUpgrade struct {
	Level     int     `json:"level"`
	Target    float64 `json:"target"`
	Remaining float64 `json:"remaining"`
}

var ErrMembershipCatalogConflict = infraerrors.Conflict("MEMBERSHIP_CATALOG_CONFLICT", "The membership catalog has changed; reload before publishing")

// Stable IDs keep existing manual assignments meaningful even when titles change.
func (c *MembershipCatalog) Validate() error {
	invalid := func(message string) error { return infraerrors.BadRequest("INVALID_MEMBERSHIP_CATALOG", message) }
	if c.Revision < 1 || len(c.Tiers) != HighestMembershipLevel+1 {
		return invalid("A revision and all seven tiers in level order are required")
	}
	previous := 0.0
	for i, tier := range c.Tiers {
		if tier.Level != i {
			return invalid("Tiers must be in level order, starting at zero")
		}
		if strings.TrimSpace(tier.DisplayName) != tier.DisplayName || utf8.RuneCountInString(tier.DisplayName) > 32 || strings.TrimSpace(tier.BenefitNote) != tier.BenefitNote || utf8.RuneCountInString(tier.BenefitNote) > 160 {
			return invalid(fmt.Sprintf("Invalid display text at level %d", i))
		}
		if v := tier.ReferenceConcurrency; v != nil && (*v < 1 || *v > 10000) {
			return invalid(fmt.Sprintf("Reference concurrency at level %d must be 1–10000", i))
		}
		if v := tier.MediaStorageQuotaMB; v != nil && (*v < MinMediaStorageQuotaMB || *v > MaxMediaStorageQuotaMB) {
			return invalid(fmt.Sprintf("Media storage quota at level %d must be %d–%d MB", i, MinMediaStorageQuotaMB, MaxMediaStorageQuotaMB))
		}
		if v := tier.MediaRetentionDays; v != nil && (*v < MinMediaRetentionDays || *v > MaxMediaRetentionDays) {
			return invalid(fmt.Sprintf("Media retention days at level %d must be %d–%d", i, MinMediaRetentionDays, MaxMediaRetentionDays))
		}
		if v := tier.MaxCustomVoices; v != nil && (*v < MinMaxCustomVoices || *v > MaxMaxCustomVoices) {
			return invalid(fmt.Sprintf("Custom voice limit at level %d must be %d–%d", i, MinMaxCustomVoices, MaxMaxCustomVoices))
		}
		if p := tier.RequiredRecharge; p != nil {
			v := *p
			if i == 0 || math.IsNaN(v) || math.IsInf(v, 0) || v <= previous || v > 1e9 || math.Round(v*100)/100 != v {
				return invalid(fmt.Sprintf("Invalid recharge threshold at level %d; use increasing positive amounts, up to 1 billion and two decimal places", i))
			}
			previous = v
		}
	}
	return nil
}

// ManualLevel distinguishes a manual Standard (0) from following recharge history
// (nil). EffectiveConcurrency resolves the floor-only concurrency cap from
// AccountConcurrency and the active tier's ReferenceConcurrency.
type Membership struct {
	Level                int                `json:"level"`
	AutomaticLevel       int                `json:"automatic_level"`
	ManualLevel          *int               `json:"manual_level"`
	TotalRecharged       float64            `json:"total_recharged"`
	AccountConcurrency   int                `json:"account_concurrency"`
	EffectiveConcurrency int                `json:"effective_concurrency"`
	NextUpgrade          *MembershipUpgrade `json:"next_upgrade"` // nil for a manual title or no higher published tier
	Tiers                []MembershipTier   `json:"tiers"`
	AssignmentReason     *string            `json:"-"` // only the explicit admin response may expose an operator's note
}

// ResolvedEffectiveConcurrency computes the active concurrency cap from
// AccountConcurrency and the active tier in Tiers (falling back to any
// precomputed EffectiveConcurrency when Tiers is empty).
func (m *Membership) ResolvedEffectiveConcurrency() int {
	if m == nil {
		return 0
	}
	for i := range m.Tiers {
		if m.Tiers[i].Level == m.Level {
			return ResolveEffectiveConcurrency(m.AccountConcurrency, m.Tiers[i].ReferenceConcurrency)
		}
	}
	if m.EffectiveConcurrency > 0 {
		return m.EffectiveConcurrency
	}
	return m.AccountConcurrency
}

type MembershipStore interface {
	Catalog(ctx context.Context) (*MembershipCatalog, error)
	PublishCatalog(ctx context.Context, catalog MembershipCatalog) (*MembershipCatalog, error)
	Get(ctx context.Context, userID int64) (*Membership, error)
	// A nil level releases the override; it never changes the recharge record.
	SetOverride(ctx context.Context, userID, actorID int64, level *int, reason string) (*Membership, error)
}
