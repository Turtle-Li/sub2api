package service

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"regexp"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

type TeamWorkspaceStore interface {
	Create(context.Context, int64, TeamCreate) (json.RawMessage, error)
	List(context.Context, int64, bool, int64, int) ([]json.RawMessage, error)
	Get(context.Context, int64, int64, bool) (json.RawMessage, error)
	Update(context.Context, int64, int64, TeamUpdate) (json.RawMessage, error)
	SetStatus(context.Context, int64, int64, bool, string) error
	SetBillingMode(context.Context, int64, int64, TeamBillingModeUpdate) (json.RawMessage, error)
	Delete(context.Context, int64, int64, bool) error
	TransferOwner(context.Context, int64, int64, int64) error
	Members(context.Context, int64, int64, int64, int) ([]json.RawMessage, error)
	UpdateMember(context.Context, int64, int64, int64, TeamMemberUpdate) error
	SetMemberStatus(context.Context, int64, int64, int64, string) error
	Invitations(context.Context, int64, int64, int64, int) ([]json.RawMessage, error)
	CreateInvite(context.Context, int64, int64, TeamInviteInput) (json.RawMessage, error)
	RevokeInvite(context.Context, int64, int64, int64) error
	PreviewInvite(context.Context, int64, string) (json.RawMessage, error)
	AcceptInvite(context.Context, int64, string) (json.RawMessage, error)
	Wallet(context.Context, int64, int64, bool) (json.RawMessage, error)
	WalletLedger(context.Context, int64, int64, bool, int, int) ([]json.RawMessage, error)
	MutateWallet(context.Context, int64, int64, bool, TeamWalletMutation) (json.RawMessage, error)
	Projects(context.Context, int64, int64, int64, int) ([]json.RawMessage, error)
	WriteProject(context.Context, int64, int64, int64, TeamProjectInput, bool) (json.RawMessage, error)
	Keys(context.Context, int64, int64, int64, int) ([]json.RawMessage, error)
	Key(context.Context, int64, int64, int64) (json.RawMessage, error)
	WriteKey(context.Context, int64, int64, int64, TeamKeyAction, TeamKeyInput) (TeamKeyWriteResult, error)
	TeamAudit(context.Context, int64, int64, int64, int) ([]json.RawMessage, error)
	AvailableGroups(context.Context, int64, int64) ([]json.RawMessage, error)
	SetGroupPolicy(context.Context, int64, int64, TeamGroupPolicyUpdate) error
	Report(context.Context, int64, int64, TeamReportFilter) (json.RawMessage, error)
	ExportReport(context.Context, int64, int64, TeamReportFilter, func() io.Writer) error
}

type TeamReportFilter struct {
	Start, End      time.Time
	View, Dimension string
}

func (f TeamReportFilter) Validate() error {
	if f.Start.IsZero() || f.End.IsZero() || !f.Start.Before(f.End) || f.End.Sub(f.Start) > 93*24*time.Hour {
		return ErrTeamInvalid
	}
	return nil
}

type TeamGroupGrant struct {
	GroupID        int64    `json:"group_id"`
	RateMultiplier *float64 `json:"rate_multiplier"`
}

type TeamGroupPolicyUpdate struct {
	Groups               []TeamGroupGrant `json:"groups"`
	GroupRateFactor      *float64         `json:"group_rate_factor"`
	ClearGroupRateFactor bool             `json:"clear_group_rate_factor"`
}

type TeamBillingModeUpdate struct {
	BillingMode string `json:"billing_mode"`
	Reason      string `json:"reason,omitempty"`
}

var (
	ErrTeamDisabled                     = infraerrors.Forbidden("TEAM_WORKSPACE_DISABLED", "Team workspace is disabled")
	ErrTeamCreatePermissionRequired     = infraerrors.Forbidden("TEAM_CREATE_PERMISSION_REQUIRED", "Team creation permission is required. Please contact an administrator.")
	ErrTeamNotFound                     = infraerrors.NotFound("TEAM_NOT_FOUND", "Team workspace not found")
	ErrTeamForbidden                    = infraerrors.Forbidden("TEAM_FORBIDDEN", "Your role cannot perform this team operation")
	ErrTeamInactive                     = infraerrors.Conflict("TEAM_INACTIVE", "The team is not active")
	ErrTeamInvalid                      = infraerrors.BadRequest("TEAM_INVALID_INPUT", "Invalid team workspace input")
	ErrTeamConflict                     = infraerrors.Conflict("TEAM_CONFLICT", "The requested team workspace change conflicts with existing data")
	ErrTeamInviteInvalid                = infraerrors.NotFound("TEAM_INVITATION_INVALID", "Invitation is invalid or unavailable")
	ErrTeamWalletInsufficient           = infraerrors.Conflict("INSUFFICIENT_BALANCE", "There is not enough permanent balance")
	ErrTeamIdempotencyConflict          = infraerrors.Conflict("TEAM_IDEMPOTENCY_CONFLICT", "This idempotency key was used with different input")
	ErrTeamDeleteNotEmpty               = infraerrors.Conflict("TEAM_DELETE_NOT_EMPTY", "Only empty teams with no other members, zero balance, and no billing or usage history can be deleted")
	ErrUserAlreadyInTeam                = infraerrors.Conflict("TEAM_SINGLE_MEMBERSHIP_ONLY", "每个账号最多只能加入一个团队，请先退出当前团队后再创建或加入新团队。")
	ErrTeamQuotaElevationForbidden      = infraerrors.Forbidden("TEAM_QUOTA_ELEVATION_FORBIDDEN", "团队总并发、RPM、成员数与 Key 上限由会员等级或平台管理员核定，无法自助调高。")
	ErrTeamMemberKeyCreateDisabled      = infraerrors.Forbidden("TEAM_MEMBER_KEY_CREATE_DISABLED", "当前团队未向普通成员开放绑定团队密钥，请联系团队管理员开通。")
	ErrTeamMemberWalletDisabled         = infraerrors.Forbidden("TEAM_MEMBER_WALLET_DISABLED", "团队管理员暂未向你开放团队钱包使用权限，请联系团队管理员开通。")
	ErrTeamSubscriptionGroupUnsupported = infraerrors.BadRequest("TEAM_SUBSCRIPTION_GROUP_UNSUPPORTED", "订阅制分组不支持团队钱包计费，请使用个人钱包或更换为标准分组。")
	ErrTeamExclusiveGroupNotAuthorized  = infraerrors.Forbidden("TEAM_EXCLUSIVE_GROUP_NOT_AUTHORIZED", "当前密钥绑定的专属分组尚未授权给该团队，无法使用团队钱包（请在管理后台 → 团队管理为团队授权该专属分组，或切回个人钱包）。")
	ErrTeamGroupNotAllowed              = infraerrors.Forbidden("TEAM_GROUP_NOT_ALLOWED", "当前密钥绑定的分组不在团队或成员允许使用范围内，无法使用团队钱包。")
	ErrTeamKeyBindingSuspended          = infraerrors.Forbidden("TEAM_KEY_BINDING_SUSPENDED", "该密钥的团队绑定已被暂停或冻结，请联系团队管理员解除后再操作。")
)

type TeamAdminQuotasUpdate struct {
	Concurrency     *int `json:"concurrency"`
	RPMLimit        *int `json:"rpm_limit"`
	MaxMembers      *int `json:"max_members"`
	MaxAPIKeys      *int `json:"max_api_keys"`
	MaxCustomVoices *int `json:"max_custom_voices"`
	StorageQuotaMB  *int `json:"storage_quota_mb"`
}

func (in *TeamAdminQuotasUpdate) Validate() error {
	if in == nil {
		return ErrTeamInvalid
	}
	if in.Concurrency == nil && in.RPMLimit == nil && in.MaxMembers == nil && in.MaxAPIKeys == nil && in.MaxCustomVoices == nil && in.StorageQuotaMB == nil {
		return ErrTeamInvalid
	}
	if (in.Concurrency != nil && (*in.Concurrency < 1 || *in.Concurrency > 10000)) ||
		(in.RPMLimit != nil && (*in.RPMLimit < 0 || *in.RPMLimit > 1000000)) ||
		(in.MaxMembers != nil && (*in.MaxMembers < 1 || *in.MaxMembers > 1000)) ||
		(in.MaxAPIKeys != nil && (*in.MaxAPIKeys < 1 || *in.MaxAPIKeys > 5000)) ||
		(in.MaxCustomVoices != nil && (*in.MaxCustomVoices < 0 || *in.MaxCustomVoices > 200)) ||
		(in.StorageQuotaMB != nil && (*in.StorageQuotaMB < 0 || *in.StorageQuotaMB > 1048576)) {
		return ErrTeamInvalid
	}
	return nil
}

// TeamAdminQuotaStore is an optional extension implemented by TeamWorkspaceRepository
// for site admins to update platform-governed team concurrency and quota limits.
type TeamAdminQuotaStore interface {
	AdminUpdateQuotas(ctx context.Context, teamID, actor int64, input TeamAdminQuotasUpdate) (json.RawMessage, error)
}

// TeamMemberPreferences holds per-member self-service billing settings within their team.
type TeamMemberPreferences struct {
	TeamID              int64 `json:"team_id"`
	UserID              int64 `json:"user_id"`
	CLIPersonalFallback bool  `json:"cli_personal_fallback"`
}

type TeamMemberPreferencesUpdate struct {
	CLIPersonalFallback bool `json:"cli_personal_fallback"`
}

// TeamMemberPreferenceStore is an optional extension implemented by TeamWorkspaceRepository
// for reading/updating a member's own CLI fallback preferences without breaking existing store mocks.
type TeamMemberPreferenceStore interface {
	GetMyMemberPreferences(ctx context.Context, teamID, actor int64) (*TeamMemberPreferences, error)
	UpdateMyMemberPreferences(ctx context.Context, teamID, actor int64, input TeamMemberPreferencesUpdate) (*TeamMemberPreferences, error)
}

var teamCodePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

func ValidTeamCode(value string) bool { return teamCodePattern.MatchString(value) }

func ValidTeamAmount(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && math.Abs(value) < 1e12
}

type TeamCreate struct {
	Slug        string `json:"slug,omitempty"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

func (in *TeamCreate) Validate() error {
	in.Slug, in.Name = strings.ToLower(strings.TrimSpace(in.Slug)), strings.TrimSpace(in.Name)
	if (in.Slug != "" && !ValidTeamCode(in.Slug)) || !ValidTeamLabel(in.Name, 120) || len(in.Description) > 4000 {
		return ErrTeamInvalid
	}
	return nil
}

func ValidTeamLabel(value string, cap int) bool {
	return strings.TrimSpace(value) != "" && len([]rune(value)) <= cap && !strings.ContainsRune(value, '\x00')
}

type TeamUpdate struct {
	InvoiceProfile           *TeamInvoiceProfile `json:"invoice_profile"`
	Name                     *string             `json:"name"`
	Description              *string             `json:"description"`
	BillingTimezone          *string             `json:"billing_timezone"`
	DailyBudgetCap           *float64            `json:"daily_budget_cap"`
	MonthlyBudgetCap         *float64            `json:"monthly_budget_cap"`
	AlertThresholdPct        *int                `json:"alert_threshold_pct"`
	LowBalanceAlertThreshold *float64            `json:"low_balance_alert_threshold"`
	AllowMemberCreateKey     *bool               `json:"allow_member_create_key"`
	MaxMembers               *int                `json:"max_members"`
	MaxAPIKeys               *int                `json:"max_api_keys"`
	AllowedModels            []string            `json:"allowed_models"`
	Concurrency              *int                `json:"concurrency"`
	RPMLimit                 *int                `json:"rpm_limit"`
}

type TeamInvoiceProfile struct {
	TitleType      string `json:"title_type,omitempty"`
	Title          string `json:"title,omitempty"`
	TaxIdentifier  string `json:"tax_identifier,omitempty"`
	RecipientEmail string `json:"recipient_email,omitempty"`
	RecipientPhone string `json:"recipient_phone,omitempty"`
	Remark         string `json:"remark,omitempty"`
}

func (in TeamUpdate) Validate() error {
	if profile := in.InvoiceProfile; profile != nil {
		for _, field := range []struct {
			value string
			max   int
		}{
			{profile.TitleType, 32}, {profile.Title, 240}, {profile.TaxIdentifier, 64}, {profile.RecipientEmail, 320}, {profile.RecipientPhone, 64}, {profile.Remark, 1000},
		} {
			if len([]rune(field.value)) > field.max || strings.ContainsRune(field.value, '\x00') {
				return ErrTeamInvalid
			}
		}
	}
	if (in.Name != nil && !ValidTeamLabel(*in.Name, 120)) || (in.Description != nil && len(*in.Description) > 4000) {
		return ErrTeamInvalid
	}
	if (in.MaxMembers != nil && (*in.MaxMembers < 1 || *in.MaxMembers > 1000)) ||
		(in.MaxAPIKeys != nil && (*in.MaxAPIKeys < 1 || *in.MaxAPIKeys > 5000)) || len(in.AllowedModels) > 500 {
		return ErrTeamInvalid
	}
	for _, model := range in.AllowedModels {
		if !ValidTeamLabel(model, 128) || strings.TrimSpace(model) != model {
			return ErrTeamInvalid
		}
	}
	if in.BillingTimezone != nil {
		if _, err := time.LoadLocation(*in.BillingTimezone); err != nil || len(*in.BillingTimezone) > 64 || *in.BillingTimezone == "" || *in.BillingTimezone == "Local" {
			return ErrTeamInvalid
		}
	}
	for _, amount := range []*float64{in.DailyBudgetCap, in.MonthlyBudgetCap, in.LowBalanceAlertThreshold} {
		if amount != nil && (!ValidTeamAmount(*amount) || *amount < 0) {
			return ErrTeamInvalid
		}
	}
	if (in.AlertThresholdPct != nil && (*in.AlertThresholdPct < 0 || *in.AlertThresholdPct > 100)) ||
		(in.Concurrency != nil && (*in.Concurrency < 1 || *in.Concurrency > 10000)) || (in.RPMLimit != nil && (*in.RPMLimit < 0 || *in.RPMLimit > 1000000)) {
		return ErrTeamInvalid
	}
	return nil
}

type TeamMemberUpdate struct {
	Role              *string   `json:"role"`
	WalletEnabled     *bool     `json:"wallet_enabled"`
	DailyBudgetCap    *float64  `json:"daily_budget_cap"`
	MonthlyBudgetCap  *float64  `json:"monthly_budget_cap"`
	AlertThresholdPct *int      `json:"alert_threshold_pct"`
	ConcurrencyLimit  *int      `json:"concurrency_limit"`
	RPMLimit          *int      `json:"rpm_limit"`
	AllowedGroupIDs   *[]int64  `json:"allowed_group_ids"`
	AllowedModels     *[]string `json:"allowed_models"`
	MaxAPIKeys        *int      `json:"max_api_keys"`
}

type TeamProjectInput struct {
	Code              *string  `json:"code"`
	Name              *string  `json:"name"`
	CostCenter        *string  `json:"cost_center"`
	Description       *string  `json:"description"`
	DailyBudgetCap    *float64 `json:"daily_budget_cap"`
	MonthlyBudgetCap  *float64 `json:"monthly_budget_cap"`
	AlertThresholdPct *int     `json:"alert_threshold_pct"`
}

type TeamInviteInput struct {
	InviteType           string  `json:"invite_type"`
	TargetEmail          string  `json:"target_email"`
	Role                 string  `json:"role"`
	DefaultWalletEnabled *bool   `json:"default_wallet_enabled"`
	DefaultDailyCap      float64 `json:"default_daily_cap"`
	DefaultMonthlyCap    float64 `json:"default_monthly_cap"`
	MaxUses              int     `json:"max_uses"`
	ExpiresInHours       int     `json:"expires_in_hours"`
}

type TeamWalletMutation struct {
	Amount                   float64  `json:"amount"`
	PaidAmount               *float64 `json:"paid_amount"`
	BonusAmount              *float64 `json:"bonus_amount"`
	Reason                   string   `json:"reason"`
	IdempotencyKey           string   `json:"idempotency_key"`
	AcknowledgeNonRefundable bool     `json:"acknowledge_non_refundable"`
}
