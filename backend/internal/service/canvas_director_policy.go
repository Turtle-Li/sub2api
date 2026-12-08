package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	canvasDirectorPolicySetting     = "canvas_director_model_policy"
	canvasDirectorPolicyMaxGroups   = 128
	canvasDirectorPolicyMaxModels   = 256
)

// CanvasDirectorGroupRule configures which pay-as-you-go text models inside one
// group are exposed to the Creative Canvas AI Director.
type CanvasDirectorGroupRule struct {
	GroupID   int64    `json:"group_id"`
	AllModels bool     `json:"all_models"`
	Models    []string `json:"models,omitempty"`
}

// CanvasDirectorModelPolicy controls which eligible pay-as-you-go groups and
// text models are shown in the Creative Canvas AI Director.
//
// When Restricted is false (the default before an administrator saves an
// explicit selection), all eligible pay-as-you-go text groups are exposed.
// When Restricted is true, only the configured Groups (and their selected
// models) are exposed; an empty Groups slice intentionally exposes none.
type CanvasDirectorModelPolicy struct {
	Restricted bool                      `json:"restricted"`
	Groups     []CanvasDirectorGroupRule `json:"groups"`
}

type CanvasDirectorModelPolicySnapshot struct {
	Revision string                    `json:"revision"`
	Policy   CanvasDirectorModelPolicy `json:"policy"`
}

type CanvasDirectorModelPolicyUpdate struct {
	ExpectedRevision string
	Policy           CanvasDirectorModelPolicy
}

var (
	ErrCanvasDirectorPolicyInvalid = infraerrors.BadRequest("CANVAS_DIRECTOR_POLICY_INVALID", "Invalid AI director model policy")
	ErrCanvasDirectorPolicyChanged = infraerrors.Conflict("CANVAS_DIRECTOR_POLICY_CHANGED", "AI director model settings have changed; reload before saving")
)

// IsCanvasDirectorGroupEligible reports whether a group can be used by the
// Creative Canvas AI Director (active, pay-as-you-go standard group, not
// blocked as media-only, and not CLI-only without a fallback group).
func IsCanvasDirectorGroupEligible(cfg *config.Config, group *Group) bool {
	if group == nil || !group.IsActive() || group.IsSubscriptionType() {
		return false
	}
	if IsPlaygroundGroupBlocked(cfg, group) {
		return false
	}
	if group.ClaudeCodeOnly && (group.FallbackGroupID == nil || *group.FallbackGroupID <= 0) {
		return false
	}
	return true
}

func normalizeCanvasDirectorPolicy(in CanvasDirectorModelPolicy) (CanvasDirectorModelPolicy, bool) {
	if !in.Restricted {
		return CanvasDirectorModelPolicy{
			Restricted: false,
			Groups:     []CanvasDirectorGroupRule{},
		}, true
	}
	if len(in.Groups) > canvasDirectorPolicyMaxGroups {
		return CanvasDirectorModelPolicy{}, false
	}
	out := CanvasDirectorModelPolicy{
		Restricted: true,
		Groups:     make([]CanvasDirectorGroupRule, 0, len(in.Groups)),
	}
	seenGroups := make(map[int64]struct{}, len(in.Groups))
	for _, rule := range in.Groups {
		if rule.GroupID <= 0 {
			return CanvasDirectorModelPolicy{}, false
		}
		if _, dup := seenGroups[rule.GroupID]; dup {
			return CanvasDirectorModelPolicy{}, false
		}
		seenGroups[rule.GroupID] = struct{}{}
		if rule.AllModels {
			out.Groups = append(out.Groups, CanvasDirectorGroupRule{
				GroupID:   rule.GroupID,
				AllModels: true,
			})
			continue
		}
		if len(rule.Models) == 0 || len(rule.Models) > canvasDirectorPolicyMaxModels {
			return CanvasDirectorModelPolicy{}, false
		}
		models := make([]string, 0, len(rule.Models))
		seenModels := make(map[string]struct{}, len(rule.Models))
		for _, raw := range rule.Models {
			name := strings.TrimSpace(raw)
			if !mediaStudioModelID.MatchString(name) {
				return CanvasDirectorModelPolicy{}, false
			}
			key := strings.ToLower(name)
			if _, dup := seenModels[key]; dup {
				continue
			}
			seenModels[key] = struct{}{}
			models = append(models, name)
		}
		if len(models) == 0 {
			return CanvasDirectorModelPolicy{}, false
		}
		out.Groups = append(out.Groups, CanvasDirectorGroupRule{
			GroupID:   rule.GroupID,
			AllModels: false,
			Models:    models,
		})
	}
	return out, true
}

func decodeCanvasDirectorPolicy(raw string) (CanvasDirectorModelPolicySnapshot, error) {
	snapshot := CanvasDirectorModelPolicySnapshot{
		Policy: CanvasDirectorModelPolicy{
			Restricted: false,
			Groups:     []CanvasDirectorGroupRule{},
		},
	}
	if strings.TrimSpace(raw) != "" {
		if err := json.Unmarshal([]byte(raw), &snapshot.Policy); err != nil {
			return CanvasDirectorModelPolicySnapshot{}, fmt.Errorf("decode canvas director model policy: %w", err)
		}
		if snapshot.Policy.Groups == nil {
			snapshot.Policy.Groups = []CanvasDirectorGroupRule{}
		}
	}
	snapshot.Revision = mediaStudioPolicyRevision(raw)
	return snapshot, nil
}

func (s *SettingService) CanvasDirectorGatewayConfig() *config.Config {
	if s == nil {
		return nil
	}
	return s.cfg
}

func (s *SettingService) readCanvasDirectorPolicy(ctx context.Context) (CanvasDirectorModelPolicySnapshot, string, error) {
	if s == nil || s.settingRepo == nil {
		snapshot, err := decodeCanvasDirectorPolicy("")
		return snapshot, "", err
	}
	raw, err := s.settingRepo.GetValue(ctx, canvasDirectorPolicySetting)
	if err != nil && !errors.Is(err, ErrSettingNotFound) {
		return CanvasDirectorModelPolicySnapshot{}, "", fmt.Errorf("read canvas director model policy: %w", err)
	}
	snapshot, err := decodeCanvasDirectorPolicy(raw)
	return snapshot, raw, err
}

func (s *SettingService) CanvasDirectorModelPolicy(ctx context.Context) (CanvasDirectorModelPolicySnapshot, error) {
	snapshot, _, err := s.readCanvasDirectorPolicy(ctx)
	return snapshot, err
}

func (s *SettingService) UpdateCanvasDirectorModelPolicy(ctx context.Context, update CanvasDirectorModelPolicyUpdate) (CanvasDirectorModelPolicySnapshot, error) {
	normalized, ok := normalizeCanvasDirectorPolicy(update.Policy)
	if !ok {
		return CanvasDirectorModelPolicySnapshot{}, ErrCanvasDirectorPolicyInvalid
	}
	snapshot, before, err := s.readCanvasDirectorPolicy(ctx)
	if err != nil {
		return CanvasDirectorModelPolicySnapshot{}, err
	}
	if snapshot.Revision != update.ExpectedRevision {
		return CanvasDirectorModelPolicySnapshot{}, ErrCanvasDirectorPolicyChanged
	}
	encoded, err := json.Marshal(normalized)
	if err != nil {
		return CanvasDirectorModelPolicySnapshot{}, fmt.Errorf("encode canvas director model policy: %w", err)
	}
	repo, ok := s.settingRepo.(interface {
		CompareAndSet(context.Context, string, string, string) (bool, error)
	})
	if !ok {
		return CanvasDirectorModelPolicySnapshot{}, errors.New("canvas director policy updates unavailable")
	}
	saved, err := repo.CompareAndSet(ctx, canvasDirectorPolicySetting, before, string(encoded))
	if err != nil {
		return CanvasDirectorModelPolicySnapshot{}, fmt.Errorf("save canvas director model policy: %w", err)
	}
	if !saved {
		return CanvasDirectorModelPolicySnapshot{}, ErrCanvasDirectorPolicyChanged
	}
	return CanvasDirectorModelPolicySnapshot{
		Revision: mediaStudioPolicyRevision(string(encoded)),
		Policy:   normalized,
	}, nil
}
