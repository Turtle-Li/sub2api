package service

import (
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
)

// API Key status constants
const (
	StatusAPIKeyActive         = "active"
	StatusAPIKeyDisabled       = "disabled"
	StatusAPIKeyQuotaExhausted = "quota_exhausted"
	StatusAPIKeyExpired        = "expired"
)

// Rate limit window durations
const (
	RateLimitWindow5h = 5 * time.Hour
	RateLimitWindow1d = 24 * time.Hour
	RateLimitWindow7d = 7 * 24 * time.Hour
)

// IsWindowExpired returns true if the window starting at windowStart has exceeded the given duration.
// A nil windowStart is treated as expired — no initialized window means any accumulated usage is stale.
func IsWindowExpired(windowStart *time.Time, duration time.Duration) bool {
	return windowStart == nil || time.Since(*windowStart) >= duration
}

type APIKey struct {
	ID          int64
	UserID      int64
	Key         string
	Name        string
	GroupID     *int64
	Status      string
	IPWhitelist []string
	IPBlacklist []string
	// 预编译的 IP 规则，用于认证热路径避免重复 ParseIP/ParseCIDR。
	CompiledIPWhitelist  *ip.CompiledIPRules `json:"-"`
	CompiledIPBlacklist  *ip.CompiledIPRules `json:"-"`
	LastUsedAt           *time.Time
	LastUsedIP           *string
	CreatedAt            time.Time
	UpdatedAt            time.Time
	User                 *User
	Group                *Group
	TeamID               *int64
	TeamName             string
	WalletScope          string
	WalletBillingMode    string
	TeamDefaultProjectID *int64
	TeamBindingStatus    string
	OwnerUserID          int64                    `json:"-"`
	OwnerUser            *User                    `json:"-"`
	TeamPrincipalUser    *User                    `json:"-"`
	Team                 *APIKeyTeamSnapshot      `json:"-"`
	TeamAttribution      *ResolvedTeamAttribution `json:"-"`
	IsBundleCredential   bool                     `json:"-"`
	BundleDecision       *ResolvedBundleDecision  `json:"-"`
	AllowedCapabilities  []string
	CurrentConcurrency   int

	// Quota fields
	Quota     float64    // Quota limit in USD (0 = unlimited)
	QuotaUsed float64    // Used quota amount
	ExpiresAt *time.Time // Expiration time (nil = never expires)

	// Rate limit fields
	RateLimit5h   float64    // Rate limit in USD per 5h (0 = unlimited)
	RateLimit1d   float64    // Rate limit in USD per 1d (0 = unlimited)
	RateLimit7d   float64    // Rate limit in USD per 7d (0 = unlimited)
	Usage5h       float64    // Used amount in current 5h window
	Usage1d       float64    // Used amount in current 1d window
	Usage7d       float64    // Used amount in current 7d window
	Window5hStart *time.Time // Start of current 5h window
	Window1dStart *time.Time // Start of current 1d window
	Window7dStart *time.Time // Start of current 7d window
}

func (k *APIKey) IsActive() bool {
	return k.Status == StatusActive
}

// EffectiveWalletBillingMode returns the normalized billing mode for this API key.
// Legacy principal-owned sk-team- credentials always resolve to WalletBillingModeTeam.
func (k *APIKey) EffectiveWalletBillingMode() string {
	if k == nil {
		return WalletBillingModePersonal
	}
	if k.IsLegacyPrincipalTeamKey() {
		return WalletBillingModeTeam
	}
	return NormalizeWalletBillingMode(k.WalletBillingMode)
}

// IsLegacyPrincipalTeamKey reports whether this credential is a legacy team-principal-owned key
// (api_keys.user_id belongs to team_principals / sk-team- prefix) rather than a user-owned unified key.
func (k *APIKey) IsLegacyPrincipalTeamKey() bool {
	if k == nil {
		return false
	}
	if k.Team != nil {
		return !k.Team.IsUnifiedKey
	}
	if k.OwnerUserID > 0 {
		return false
	}
	return IsTeamKeyCredential(k.Key) || (k.User != nil && IsTeamPrincipalEmail(k.User.Email))
}

// EffectiveOwnerUserID returns the real user ID that owns this key (or UserID for personal/legacy keys).
func (k *APIKey) EffectiveOwnerUserID() int64 {
	if k == nil {
		return 0
	}
	if k.OwnerUserID > 0 {
		return k.OwnerUserID
	}
	return k.UserID
}

// EffectiveUsageActorUserID returns the real human user ID to attribute usage and error logs to.
// When a request bills against a team wallet via CloneForTeamBilling(), apiKey.UserID is switched
// to the team's virtual principal user (team-principal-{id}@team.sub2api.invalid) for wallet
// locking and balance deduction, while the actual caller remains on OwnerUserID (unified keys)
// or Team.MemberUserID (legacy member-bound sk-team- keys).
// Only an unbound shared legacy team key falls back to fallbackUserID / apiKey.UserID.
func (k *APIKey) EffectiveUsageActorUserID(fallbackUserID int64) int64 {
	if k != nil {
		isPrincipalID := func(id int64) bool {
			if id <= 0 {
				return false
			}
			if k.TeamPrincipalUser != nil && k.TeamPrincipalUser.ID == id {
				return true
			}
			if k.Team != nil && k.Team.PrincipalUserID > 0 && k.Team.PrincipalUserID == id {
				return true
			}
			return false
		}
		if k.OwnerUserID > 0 && !isPrincipalID(k.OwnerUserID) {
			return k.OwnerUserID
		}
		if k.OwnerUser != nil && k.OwnerUser.ID > 0 && !isPrincipalID(k.OwnerUser.ID) && !IsTeamPrincipalEmail(k.OwnerUser.Email) {
			return k.OwnerUser.ID
		}
		if k.Team != nil && k.Team.MemberUserID != nil && *k.Team.MemberUserID > 0 && !isPrincipalID(*k.Team.MemberUserID) {
			return *k.Team.MemberUserID
		}
	}
	if fallbackUserID > 0 {
		return fallbackUserID
	}
	if k != nil && k.UserID > 0 {
		return k.UserID
	}
	if k != nil && k.User != nil && k.User.ID > 0 {
		return k.User.ID
	}
	return 0
}

// ResolveUsageLogActorUserID resolves the user_id to persist on usage_logs while keeping
// billing commands bound to the wallet principal (user.ID).
func ResolveUsageLogActorUserID(apiKey *APIKey, user *User) int64 {
	var fallback int64
	if user != nil {
		fallback = user.ID
	}
	return apiKey.EffectiveUsageActorUserID(fallback)
}

// CloneForTeamBilling returns a shallow clone configured to bill and rate-limit against the team principal.
func (k *APIKey) CloneForTeamBilling() *APIKey {
	if k == nil {
		return nil
	}
	clone := *k
	if clone.OwnerUserID <= 0 && !k.IsLegacyPrincipalTeamKey() {
		clone.OwnerUserID = k.UserID
	}
	if clone.OwnerUser == nil && !k.IsLegacyPrincipalTeamKey() {
		clone.OwnerUser = k.User
	}
	if k.TeamPrincipalUser != nil {
		clone.UserID = k.TeamPrincipalUser.ID
		clone.User = k.TeamPrincipalUser
	}
	return &clone
}

// CloneForPersonalBilling returns a shallow clone stripped of team runtime state so the request
// executes strictly under the owner's personal wallet, personal concurrency, and personal group rates.
func (k *APIKey) CloneForPersonalBilling() *APIKey {
	if k == nil {
		return nil
	}
	clone := *k
	if k.OwnerUser != nil {
		clone.UserID = k.OwnerUser.ID
		clone.User = k.OwnerUser
	} else if k.OwnerUserID > 0 {
		clone.UserID = k.OwnerUserID
	}
	clone.Team = nil
	clone.TeamAttribution = nil
	return &clone
}

// HasRateLimits returns true if any rate limit window is configured
func (k *APIKey) HasRateLimits() bool {
	return k.RateLimit5h > 0 || k.RateLimit1d > 0 || k.RateLimit7d > 0
}

// IsExpired checks if the API key has expired
func (k *APIKey) IsExpired() bool {
	if k.ExpiresAt == nil {
		return false
	}
	return time.Now().After(*k.ExpiresAt)
}

// IsQuotaExhausted checks if the API key quota is exhausted
func (k *APIKey) IsQuotaExhausted() bool {
	if k.Quota <= 0 {
		return false // unlimited
	}
	return k.QuotaUsed >= k.Quota
}

// GetQuotaRemaining returns remaining quota (-1 for unlimited)
func (k *APIKey) GetQuotaRemaining() float64 {
	if k.Quota <= 0 {
		return -1 // unlimited
	}
	remaining := k.Quota - k.QuotaUsed
	if remaining < 0 {
		return 0
	}
	return remaining
}

// GetDaysUntilExpiry returns days until expiry (-1 for never expires)
func (k *APIKey) GetDaysUntilExpiry() int {
	if k.ExpiresAt == nil {
		return -1 // never expires
	}
	duration := time.Until(*k.ExpiresAt)
	if duration < 0 {
		return 0
	}
	return int(duration.Hours() / 24)
}

// EffectiveUsage5h returns the 5h window usage, or 0 if the window has expired.
func (k *APIKey) EffectiveUsage5h() float64 {
	if IsWindowExpired(k.Window5hStart, RateLimitWindow5h) {
		return 0
	}
	return k.Usage5h
}

// EffectiveUsage1d returns the 1d window usage, or 0 if the window has expired.
func (k *APIKey) EffectiveUsage1d() float64 {
	if IsWindowExpired(k.Window1dStart, RateLimitWindow1d) {
		return 0
	}
	return k.Usage1d
}

// EffectiveUsage7d returns the 7d window usage, or 0 if the window has expired.
func (k *APIKey) EffectiveUsage7d() float64 {
	if IsWindowExpired(k.Window7dStart, RateLimitWindow7d) {
		return 0
	}
	return k.Usage7d
}

// APIKeyListFilters holds optional filtering parameters for listing API keys.
type APIKeyListFilters struct {
	Search  string
	Status  string
	GroupID *int64 // nil=不筛选, 0=无分组, >0=指定分组
}
