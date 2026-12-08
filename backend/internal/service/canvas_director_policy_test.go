//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type canvasDirectorPolicyMemory struct {
	SettingRepository
	raw           string
	forceConflict bool
}

func (r *canvasDirectorPolicyMemory) GetValue(_ context.Context, key string) (string, error) {
	if key != canvasDirectorPolicySetting || r.raw == "" {
		return "", ErrSettingNotFound
	}
	return r.raw, nil
}

func (r *canvasDirectorPolicyMemory) CompareAndSet(_ context.Context, key, expected, value string) (bool, error) {
	if r.forceConflict || key != canvasDirectorPolicySetting || expected != r.raw {
		return false, nil
	}
	r.raw = value
	return true, nil
}

func TestCanvasDirectorModelPolicyDefaultsAndCAS(t *testing.T) {
	repo := &canvasDirectorPolicyMemory{}
	settings := NewSettingService(repo, nil)
	ctx := t.Context()

	initial, err := settings.CanvasDirectorModelPolicy(ctx)
	require.NoError(t, err)
	require.False(t, initial.Policy.Restricted)
	require.Empty(t, initial.Policy.Groups)
	require.Len(t, initial.Revision, 64)

	saved, err := settings.UpdateCanvasDirectorModelPolicy(ctx, CanvasDirectorModelPolicyUpdate{
		ExpectedRevision: initial.Revision,
		Policy: CanvasDirectorModelPolicy{
			Restricted: true,
			Groups: []CanvasDirectorGroupRule{
				{GroupID: 17, AllModels: true, Models: []string{"ignored-when-all"}},
				{GroupID: 6, AllModels: false, Models: []string{" gpt-5.6-sol ", "GPT-5.6-SOL", "gpt-6-astra"}},
			},
		},
	})
	require.NoError(t, err)
	require.NotEqual(t, initial.Revision, saved.Revision)
	require.True(t, saved.Policy.Restricted)
	require.Equal(t, []CanvasDirectorGroupRule{
		{GroupID: 17, AllModels: true},
		{GroupID: 6, AllModels: false, Models: []string{"gpt-5.6-sol", "gpt-6-astra"}},
	}, saved.Policy.Groups)

	// Stale revision fails with conflict
	_, err = settings.UpdateCanvasDirectorModelPolicy(ctx, CanvasDirectorModelPolicyUpdate{
		ExpectedRevision: initial.Revision,
		Policy:           CanvasDirectorModelPolicy{Restricted: false},
	})
	require.ErrorIs(t, err, ErrCanvasDirectorPolicyChanged)

	// Concurrent CAS failure returns conflict
	repo.forceConflict = true
	_, err = settings.UpdateCanvasDirectorModelPolicy(ctx, CanvasDirectorModelPolicyUpdate{
		ExpectedRevision: saved.Revision,
		Policy:           CanvasDirectorModelPolicy{Restricted: false},
	})
	require.ErrorIs(t, err, ErrCanvasDirectorPolicyChanged)
	repo.forceConflict = false

	// Resetting to unrestricted clears groups cleanly
	reset, err := settings.UpdateCanvasDirectorModelPolicy(ctx, CanvasDirectorModelPolicyUpdate{
		ExpectedRevision: saved.Revision,
		Policy: CanvasDirectorModelPolicy{
			Restricted: false,
			Groups:     []CanvasDirectorGroupRule{{GroupID: 6, AllModels: true}},
		},
	})
	require.NoError(t, err)
	require.False(t, reset.Policy.Restricted)
	require.Empty(t, reset.Policy.Groups)
}

func TestCanvasDirectorModelPolicyValidation(t *testing.T) {
	settings := NewSettingService(&canvasDirectorPolicyMemory{}, nil)
	ctx := t.Context()
	initial, err := settings.CanvasDirectorModelPolicy(ctx)
	require.NoError(t, err)

	cases := []struct {
		name   string
		policy CanvasDirectorModelPolicy
	}{
		{
			name: "non-positive group id",
			policy: CanvasDirectorModelPolicy{
				Restricted: true,
				Groups:     []CanvasDirectorGroupRule{{GroupID: 0, AllModels: true}},
			},
		},
		{
			name: "duplicate group id",
			policy: CanvasDirectorModelPolicy{
				Restricted: true,
				Groups: []CanvasDirectorGroupRule{
					{GroupID: 6, AllModels: true},
					{GroupID: 6, AllModels: true},
				},
			},
		},
		{
			name: "specific models mode with empty list",
			policy: CanvasDirectorModelPolicy{
				Restricted: true,
				Groups:     []CanvasDirectorGroupRule{{GroupID: 6, AllModels: false, Models: []string{}}},
			},
		},
		{
			name: "invalid model identifier",
			policy: CanvasDirectorModelPolicy{
				Restricted: true,
				Groups:     []CanvasDirectorGroupRule{{GroupID: 6, AllModels: false, Models: []string{"bad model with spaces"}}},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := settings.UpdateCanvasDirectorModelPolicy(ctx, CanvasDirectorModelPolicyUpdate{
				ExpectedRevision: initial.Revision,
				Policy:           tc.policy,
			})
			require.ErrorIs(t, err, ErrCanvasDirectorPolicyInvalid)
		})
	}
}

func TestIsCanvasDirectorGroupEligible(t *testing.T) {
	cfg := &config.Config{Gateway: config.GatewayConfig{VideoStudioUnifiedGroupID: 50}}
	fb := int64(20)

	require.True(t, IsCanvasDirectorGroupEligible(cfg, &Group{
		ID: 6, Status: StatusActive, Platform: PlatformOpenAI, SubscriptionType: SubscriptionTypeStandard,
	}))
	require.False(t, IsCanvasDirectorGroupEligible(cfg, &Group{
		ID: 4, Status: StatusActive, Platform: PlatformOpenAI, SubscriptionType: SubscriptionTypeSubscription,
	}))
	require.False(t, IsCanvasDirectorGroupEligible(cfg, &Group{
		ID: 10, Status: StatusActive, Platform: PlatformAnthropic, SubscriptionType: SubscriptionTypeStandard, ClaudeCodeOnly: true,
	}))
	require.True(t, IsCanvasDirectorGroupEligible(cfg, &Group{
		ID: 10, Status: StatusActive, Platform: PlatformAnthropic, SubscriptionType: SubscriptionTypeStandard, ClaudeCodeOnly: true, FallbackGroupID: &fb,
	}))
	require.False(t, IsCanvasDirectorGroupEligible(cfg, &Group{
		ID: 50, Status: StatusActive, Platform: PlatformOpenAI, SubscriptionType: SubscriptionTypeStandard,
	}))
	require.False(t, IsCanvasDirectorGroupEligible(cfg, &Group{
		ID: 6, Status: StatusDisabled, Platform: PlatformOpenAI, SubscriptionType: SubscriptionTypeStandard,
	}))
}
