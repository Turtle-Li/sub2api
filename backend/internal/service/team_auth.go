package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var ErrTeamEndpointNotSupported = infraerrors.Forbidden("TEAM_ENDPOINT_NOT_SUPPORTED", "Team credentials are not supported on this endpoint")
var ErrTeamPrincipalProtected = infraerrors.Forbidden("TEAM_PRINCIPAL_PROTECTED", "Use team workspace management for this account")
var ErrTeamSettlementUnavailable = errors.New("team usage requires attributed transactional settlement")
var ErrInvalidTeamProject = infraerrors.BadRequest("INVALID_TEAM_PROJECT", "无效或未获授权的团队项目。")
var ErrTeamGatewayPolicy = infraerrors.Forbidden("TEAM_POLICY_DENIED", "团队、成员或 API Key 已停用，或该分组未获团队授权。")

func (k *APIKey) IsTeamCredential() bool {
	return k != nil && (k.Team != nil || IsTeamKeyCredential(k.Key) || (k.User != nil && IsTeamPrincipalEmail(k.User.Email)))
}

// ResolvedTeamAttribution belongs to one request/turn, never an auth cache entry.
type ResolvedTeamAttribution struct {
	project        *TeamProjectAttribution
	projectHeaders []string
	at             time.Time
}

// TeamFundingProject reports the already-resolved project and how it was
// selected, so durable admission can recheck it against the live binding.
func (k *APIKey) TeamFundingProject() (project *int64, override, resolved bool) {
	if k == nil || k.Team == nil || k.TeamAttribution == nil {
		return nil, false, false
	}
	a := k.TeamAttribution
	if a.project != nil {
		id := a.project.ID
		project = &id
	}
	return project, k.Team.AllowHeaderProjectOverride && len(a.projectHeaders) > 0, true
}

type teamGatewayProjectReader interface {
	ReadTeamGatewayProject(ctx context.Context, teamID int64, code string) (*TeamProjectAttribution, error)
}

func (s *APIKeyService) AuthorizeTeamGatewayKey(ctx context.Context, key *APIKey, projectHeaders []string) (*APIKey, error) {
	if s == nil || s.teamSettings == nil || !s.teamSettings.IsTeamWorkspaceEnabled(ctx) {
		return nil, ErrTeamDisabled
	}
	// Simple mode intentionally bypasses transactional usage billing.
	if s.cfg != nil && s.cfg.RunMode == config.RunModeSimple {
		return nil, ErrTeamEndpointNotSupported
	}
	if key != nil && key.Team != nil && key.Team.KeyScope == "member" && key.Team.MemberWalletDisabled {
		return nil, ErrTeamMemberWalletDisabled
	}
	if key == nil || !key.Team.IsActive() || !key.IsActive() || key.IsExpired() || !key.AllowsTeamGroup(key.Group) {
		return nil, ErrTeamGatewayPolicy
	}
	var reader teamGatewayProjectReader
	if s.apiKeyRepo != nil {
		reader, _ = s.apiKeyRepo.(teamGatewayProjectReader)
	}
	return resolveTeamGatewayProject(ctx, key, projectHeaders, reader)
}

func resolveTeamGatewayProject(ctx context.Context, key *APIKey, headers []string, reader teamGatewayProjectReader) (*APIKey, error) {
	policy := key.Team
	var project *TeamProjectAttribution
	var requestedCode string
	if policy.AllowHeaderProjectOverride {
		for _, value := range headers {
			if !ValidTeamCode(value) || (requestedCode != "" && requestedCode != value) {
				return nil, ErrInvalidTeamProject
			}
			requestedCode = value
		}
	}
	if requestedCode != "" {
		if reader == nil {
			return nil, ErrBillingServiceUnavailable
		}
		var err error
		project, err = reader.ReadTeamGatewayProject(ctx, policy.TeamID, requestedCode)
		if err != nil {
			return nil, ErrBillingServiceUnavailable.WithCause(err)
		}
	} else if policy.DefaultProjectID != nil {
		for _, candidate := range policy.Projects {
			if candidate.ID == *policy.DefaultProjectID {
				project = &candidate
				break
			}
		}
	}
	if project != nil {
		if project.Status != StatusActive || (requestedCode != "" && len(policy.AllowedProjectIDs) > 0 && !slices.Contains(policy.AllowedProjectIDs, project.ID)) {
			return nil, ErrInvalidTeamProject
		}
	} else if requestedCode != "" || policy.DefaultProjectID != nil {
		return nil, ErrInvalidTeamProject
	}
	clone := *key
	// Retain original header values privately so an already-open WS can reapply
	// authorization after a policy change. They never reach an upstream header map.
	clone.TeamAttribution = &ResolvedTeamAttribution{project: project, projectHeaders: slices.Clone(headers), at: time.Now()}
	return &clone, nil
}

// ReloadTeamGatewayKey deliberately bypasses both auth cache tiers. An open
// Responses connection must not outlive revocation or a missed cache event.
func (s *APIKeyService) ReloadTeamGatewayKey(ctx context.Context, previous *APIKey) (*APIKey, error) {
	if s == nil || previous == nil || previous.TeamAttribution == nil || previous.Group == nil {
		return nil, ErrTeamGatewayPolicy
	}
	latest, err := s.lookupAPIKeyForAuth(ctx, previous.Key)
	if errors.Is(err, ErrAPIKeyNotFound) {
		return nil, ErrTeamGatewayPolicy
	}
	if err != nil {
		return nil, err
	}
	if latest == nil || latest.ID != previous.ID || latest.Group == nil ||
		latest.Group.ID != previous.Group.ID || latest.Group.Platform != previous.Group.Platform {
		return nil, ErrTeamGatewayPolicy
	}
	if !latest.IsLegacyPrincipalTeamKey() {
		if latest.EffectiveWalletBillingMode() == WalletBillingModePersonal || latest.Team == nil || latest.TeamPrincipalUser == nil {
			return nil, ErrTeamGatewayPolicy
		}
		latest = latest.CloneForTeamBilling()
	}
	if latest.UserID != previous.UserID {
		return nil, ErrTeamGatewayPolicy
	}
	return s.AuthorizeTeamGatewayKey(ctx, latest, previous.TeamAttribution.projectHeaders)
}

func (k *APIKey) AllowsTeamGroup(group *Group) bool {
	if k.Team == nil {
		return true
	}
	if k.User == nil || !k.User.IsActive() || group == nil || !group.IsActive() || group.IsSubscriptionType() || !k.User.CanBindGroup(group.ID, group.IsExclusive) {
		return false
	}
	for _, limits := range k.Team.gatewayLimits() {
		if len(limits.AllowedGroupIDs) > 0 && !slices.Contains(limits.AllowedGroupIDs, group.ID) {
			return false
		}
	}
	return true
}

func (s *APIKeyTeamSnapshot) gatewayLimits() []TeamScopeLimits {
	if s.KeyScope == "member" {
		return []TeamScopeLimits{s.Team, s.Member, s.Binding}
	}
	return []TeamScopeLimits{s.Team, s.Binding}
}

func (k *APIKey) HasTeamModelPolicy() bool {
	if k == nil || k.Team == nil {
		return false
	}
	for _, limits := range k.Team.gatewayLimits() {
		if len(limits.AllowedModels) > 0 {
			return true
		}
	}
	return false
}

func (k *APIKey) AllowsTeamModel(model string) bool {
	if k == nil || k.Team == nil {
		return true
	}
	for _, limits := range k.Team.gatewayLimits() {
		if len(limits.AllowedModels) > 0 && !slices.Contains(limits.AllowedModels, model) && !digitalHumanListContains(limits.AllowedModels, model) {
			return false
		}
	}
	return true
}

const TeamPrincipalEmailDomain = "@team.sub2api.invalid"
const TeamBillingReasonHeader = "X-Sub2-Billing-Reason"

const (
	// DefaultTeamConcurrency is the default shared concurrency pool for newly created teams.
	DefaultTeamConcurrency = 50
	// DefaultTeamMemberConcurrency is the default per-member team concurrency limit for new members.
	DefaultTeamMemberConcurrency = 5
	// DefaultTeamMaxCustomVoices is the default shared custom-voice pool cap for newly created teams.
	DefaultTeamMaxCustomVoices = 3
	// DefaultTeamStorageQuotaMB is the default base cloud storage quota (1 GB) for teams.
	// Effective team storage quota = 0 if base == 0 (disabled), else max(base, recharge_tier_quota_mb).
	DefaultTeamStorageQuotaMB = 1024
	// DefaultTeamMaxPersistentAssets is the default cap on long-term saved non-voice digital assets per team.
	DefaultTeamMaxPersistentAssets = 5

	WalletBillingModePersonal         = "personal"
	WalletBillingModeTeam             = "team"
	WalletBillingModeTeamThenPersonal = "team_then_personal"
)

func NormalizeWalletBillingMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case WalletBillingModeTeam:
		return WalletBillingModeTeam
	case WalletBillingModeTeamThenPersonal:
		return WalletBillingModeTeamThenPersonal
	default:
		return WalletBillingModePersonal
	}
}

func ValidWalletBillingMode(mode string) bool {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", WalletBillingModePersonal, WalletBillingModeTeam, WalletBillingModeTeamThenPersonal:
		return true
	default:
		return false
	}
}

// ResolveEffectiveTeamMemberConcurrency applies the floor-only personal concurrency policy
// on top of a team's per-member limit for team-billed requests:
//   - memberTeamLimit <= 0 means no separate per-member limit (shares the team pool).
//   - memberPersonalConcurrency <= 0 means the user has unlimited personal concurrency.
//   - Otherwise returns max(memberTeamLimit, memberPersonalConcurrency).
func ResolveEffectiveTeamMemberConcurrency(memberTeamLimit int, memberPersonalConcurrency int) int {
	if memberTeamLimit <= 0 {
		return 0
	}
	if memberPersonalConcurrency <= 0 {
		return 0
	}
	if memberPersonalConcurrency > memberTeamLimit {
		return memberPersonalConcurrency
	}
	return memberTeamLimit
}

func IsTeamPrincipalEmail(email string) bool {
	email = strings.ToLower(strings.TrimSpace(email))
	return strings.HasPrefix(email, "team-principal-") && strings.HasSuffix(email, TeamPrincipalEmailDomain)
}

func IsInvalidMailDomain(email string) bool {
	_, domain, ok := strings.Cut(strings.ToLower(strings.TrimSpace(email)), "@")
	return ok && strings.HasSuffix(strings.TrimSuffix(domain, "."), ".invalid")
}

type TeamScopeLimits struct {
	DailyBudgetCap    float64  `json:"daily_budget_cap"`
	MonthlyBudgetCap  float64  `json:"monthly_budget_cap"`
	AlertThresholdPct int      `json:"alert_threshold_pct"`
	ConcurrencyLimit  int      `json:"concurrency_limit"`
	RPMLimit          int      `json:"rpm_limit"`
	AllowedGroupIDs   []int64  `json:"allowed_group_ids"`
	AllowedModels     []string `json:"allowed_models"`
}

type TeamProjectAttribution struct {
	ID         int64  `json:"id"`
	Code       string `json:"code"`
	CostCenter string `json:"cost_center"`
	Status     string `json:"status"`
	TeamScopeLimits
}

type TeamGatewaySubscriptionCycle struct {
	ID        int64     `json:"id"`
	ExpiresAt time.Time `json:"expires_at"`
}

type TeamGatewaySubscriptionSeat struct {
	ID                int64  `json:"id"`
	SeatNo            int    `json:"seat_no"`
	AssignmentVersion int64  `json:"assignment_version"`
	QuotaLimit        string `json:"quota_limit"`
	UsedAmount        string `json:"used_amount"`
	ReservedAmount    string `json:"reserved_amount"`
	RemainingAmount   string `json:"remaining_amount"`
}

type APIKeyTeamSnapshot struct {
	BillingMode                string                        `json:"billing_mode"`
	OveragePolicy              string                        `json:"overage_policy"`
	PolicyVersion              int64                         `json:"policy_version"`
	ActiveCycle                *TeamGatewaySubscriptionCycle `json:"active_cycle"`
	ActiveSeat                 *TeamGatewaySubscriptionSeat  `json:"active_seat"`
	HadExpiredSeat             bool                          `json:"had_expired_seat"`
	SubscriptionCurrency       string                        `json:"subscription_currency"`
	TeamID                     int64                         `json:"team_id"`
	PrincipalUserID            int64                         `json:"principal_user_id,omitempty"`
	TeamStatus                 string                        `json:"team_status"`
	BillingTimezone            string                        `json:"billing_timezone"`
	PendingBillingTimezone     string                        `json:"pending_billing_timezone"`
	TimezoneEffectiveAt        *time.Time                    `json:"timezone_effective_at"`
	LowBalanceAlertThreshold   float64                       `json:"low_balance_alert_threshold"`
	MemberUserID               *int64                        `json:"member_user_id"`
	MemberUserStatus           string                        `json:"member_user_status"`
	MemberStatus               string                        `json:"member_status"`
	MemberRole                 string                        `json:"member_role"`
	MemberWalletDisabled       bool                          `json:"member_wallet_disabled,omitempty"`
	MemberPersonalConcurrency  int                           `json:"member_personal_concurrency,omitempty"`
	IsUnifiedKey               bool                          `json:"is_unified_key,omitempty"`
	KeyScope                   string                        `json:"key_scope"`
	BindingStatus              string                        `json:"binding_status"`
	DefaultProjectID           *int64                        `json:"default_project_id"`
	AllowedProjectIDs          []int64                       `json:"allowed_project_ids"`
	AllowHeaderProjectOverride bool                          `json:"allow_header_project_override"`
	Team                       TeamScopeLimits               `json:"team"`
	Member                     TeamScopeLimits               `json:"member"`
	Binding                    TeamScopeLimits               `json:"binding"`
	Projects                   []TeamProjectAttribution      `json:"projects"`
}

type TeamUsageBilling struct {
	HoldToken string
	// BalanceAdmittedAt is set only by the legacy gateway reservation after a
	// DB check under the team lock; it is not a client or cache timestamp.
	BalanceAdmittedAt time.Time
	Policy            APIKeyTeamSnapshot
	Project           *TeamProjectAttribution
	At                time.Time
	GroupID           *int64
	Platform          string
	BillingMode       string
	TotalCost         float64
	ActualCost        float64
}

func (s APIKeyTeamSnapshot) BudgetTime(at time.Time) (time.Time, error) {
	zone := s.BillingTimezone
	if s.TimezoneEffectiveAt != nil && !at.Before(*s.TimezoneEffectiveAt) {
		zone = s.PendingBillingTimezone
	}
	if zone == "" {
		return time.Time{}, ErrTeamSettlementUnavailable
	}
	l, err := time.LoadLocation(zone)
	if err != nil {
		return time.Time{}, err
	}
	return at.In(l), nil
}

type TeamBudgetDimension struct {
	Scope             string
	ID                int64
	Period, Key       string
	Cap               float64
	AlertThresholdPct int
}

func (b TeamUsageBilling) BudgetDimensions() ([]TeamBudgetDimension, error) {
	at, err := b.Policy.BudgetTime(b.At)
	if err != nil {
		return nil, err
	}
	result := make([]TeamBudgetDimension, 0, 8)
	add := func(scope string, id int64, limits TeamScopeLimits) {
		result = append(result,
			TeamBudgetDimension{scope, id, "daily", at.Format("2006-01-02"), limits.DailyBudgetCap, limits.AlertThresholdPct},
			TeamBudgetDimension{scope, id, "monthly", at.Format("2006-01"), limits.MonthlyBudgetCap, limits.AlertThresholdPct},
		)
	}
	add("team", b.Policy.TeamID, b.Policy.Team)
	if b.Policy.MemberUserID != nil {
		add("member", *b.Policy.MemberUserID, b.Policy.Member)
	}
	if b.Project != nil {
		add("project", b.Project.ID, b.Project.TeamScopeLimits)
	}
	return result, nil
}

func (b TeamUsageBilling) BudgetDimensionsForKey(id int64) ([]TeamBudgetDimension, error) {
	dimensions, err := b.BudgetDimensions()
	if err != nil {
		return nil, err
	}
	return append(dimensions,
		TeamBudgetDimension{"api_key", id, "daily", dimensions[0].Key, b.Policy.Binding.DailyBudgetCap, b.Policy.Binding.AlertThresholdPct},
		TeamBudgetDimension{"api_key", id, "monthly", dimensions[1].Key, b.Policy.Binding.MonthlyBudgetCap, b.Policy.Binding.AlertThresholdPct},
	), nil
}

func (s *APIKeyTeamSnapshot) IsActive() bool {
	return s != nil && s.TeamID > 0 && s.TeamStatus == StatusActive && s.BindingStatus == StatusActive &&
		(s.KeyScope == "service" || (s.KeyScope == "member" && s.MemberUserID != nil &&
			s.MemberStatus == StatusActive && s.MemberUserStatus == StatusActive && !s.MemberWalletDisabled))
}
