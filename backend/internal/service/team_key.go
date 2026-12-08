package service

import (
	"encoding/json"
	"math"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const TeamKeyPrefix = "sk-team-"

func IsTeamKeyCredential(key string) bool { return strings.HasPrefix(key, TeamKeyPrefix) }

var ErrTeamKeyLimit = infraerrors.Conflict("TEAM_KEY_LIMIT", "Team or member API key count limit reached")

type TeamKeyAction string

const (
	TeamKeyCreate TeamKeyAction = "create"
	TeamKeyUpdate TeamKeyAction = "update"
	TeamKeyRotate TeamKeyAction = "rotate"
	TeamKeyRevoke TeamKeyAction = "revoke"
)

type TeamKeyInput struct {
	AllowedCapabilities        *[]string  `json:"allowed_capabilities"`
	Name                       *string    `json:"name"`
	GroupID                    *int64     `json:"group_id"`
	KeyScope                   string     `json:"key_scope"`
	MemberUserID               *int64     `json:"member_user_id"`
	DefaultProjectID           *int64     `json:"default_project_id"` // zero clears the default
	AllowedProjectIDs          []int64    `json:"allowed_project_ids"`
	AllowHeaderProjectOverride *bool      `json:"allow_header_project_override"`
	DailyBudgetCap             *float64   `json:"daily_budget_cap"`
	MonthlyBudgetCap           *float64   `json:"monthly_budget_cap"`
	AlertThresholdPct          *int       `json:"alert_threshold_pct"`
	ConcurrencyLimit           *int       `json:"concurrency_limit"`
	RPMLimit                   *int       `json:"rpm_limit"`
	AllowedModels              []string   `json:"allowed_models"`
	ExpiresAt                  *time.Time `json:"expires_at"`
}

func (in TeamKeyInput) Validate(create bool) error {
	if create && (in.Name == nil || in.GroupID == nil) || !create && (in.KeyScope != "" || in.MemberUserID != nil) {
		return ErrTeamInvalid
	}
	if (in.Name != nil && !ValidTeamLabel(*in.Name, 100)) || (in.GroupID != nil && *in.GroupID <= 0) ||
		(in.KeyScope != "" && in.KeyScope != "member" && in.KeyScope != "service") || (in.MemberUserID != nil && *in.MemberUserID <= 0) ||
		(in.DefaultProjectID != nil && *in.DefaultProjectID < 0) || len(in.AllowedProjectIDs) > 100 || len(in.AllowedModels) > 200 ||
		(in.ExpiresAt != nil && !in.ExpiresAt.After(time.Now())) {
		return ErrTeamInvalid
	}
	if in.AlertThresholdPct != nil && (*in.AlertThresholdPct < 0 || *in.AlertThresholdPct > 100) {
		return ErrTeamInvalid
	}
	for _, n := range []*int{in.ConcurrencyLimit, in.RPMLimit} {
		if n != nil && (*n < 0 || *n > math.MaxInt32) {
			return ErrTeamInvalid
		}
	}
	for _, cap := range []*float64{in.DailyBudgetCap, in.MonthlyBudgetCap} {
		if cap != nil && (*cap < 0 || !ValidTeamAmount(*cap)) {
			return ErrTeamInvalid
		}
	}
	for _, project := range in.AllowedProjectIDs {
		if project <= 0 {
			return ErrTeamInvalid
		}
	}
	for _, model := range in.AllowedModels {
		if !ValidTeamLabel(model, 128) || strings.TrimSpace(model) != model {
			return ErrTeamInvalid
		}
	}
	return nil
}

func (in TeamKeyInput) ChangesPolicy() bool {
	return in.GroupID != nil || in.DefaultProjectID != nil || in.AllowedProjectIDs != nil || in.AllowHeaderProjectOverride != nil ||
		in.DailyBudgetCap != nil || in.MonthlyBudgetCap != nil || in.AlertThresholdPct != nil || in.ConcurrencyLimit != nil ||
		in.RPMLimit != nil || in.AllowedModels != nil || in.AllowedCapabilities != nil || in.ExpiresAt != nil
}

type TeamKeyWriteResult struct {
	APIKey json.RawMessage `json:"api_key"`
	Key    string          `json:"key,omitempty"`
}
