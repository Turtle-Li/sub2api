package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestResolveEffectiveTeamMemberConcurrency(t *testing.T) {
	require.Equal(t, 50, DefaultTeamConcurrency)
	require.Equal(t, 5, DefaultTeamMemberConcurrency)

	cases := []struct {
		name     string
		teamCap  int
		personal int
		want     int
	}{
		{name: "team unlimited shares pool", teamCap: 0, personal: 5, want: 0},
		{name: "team cap higher than personal", teamCap: 15, personal: 5, want: 15},
		{name: "personal tier higher than team cap", teamCap: 5, personal: 25, want: 25},
		{name: "equal caps", teamCap: 10, personal: 10, want: 10},
		{name: "personal unlimited preserves unlimited", teamCap: 10, personal: 0, want: 0},
		{name: "negative personal unlimited preserves unlimited", teamCap: 10, personal: -1, want: 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, ResolveEffectiveTeamMemberConcurrency(tc.teamCap, tc.personal))
		})
	}
}

func TestAPIKeyTeamRequestScopesUseMaxWithPersonalConcurrency(t *testing.T) {
	memberID := int64(88)
	key := &APIKey{
		ID: 101,
		Team: &APIKeyTeamSnapshot{
			TeamID:                    7,
			MemberUserID:              &memberID,
			MemberPersonalConcurrency: 20,
			Member:                    TeamScopeLimits{ConcurrencyLimit: 5, RPMLimit: 60},
			Binding:                   TeamScopeLimits{ConcurrencyLimit: 12},
		},
	}

	concScopes := key.teamRequestScopes(false)
	require.Len(t, concScopes, 2)
	require.Equal(t, TeamRequestScope{Scope: "member", ID: 88, Limit: 20}, concScopes[0])
	require.Equal(t, TeamRequestScope{Scope: "api_key", ID: 101, Limit: 12}, concScopes[1])

	// When member team concurrency limit is 0 (shared pool), member scope is still emitted with Limit=0
	// so live in-flight team concurrency can be tracked per user in admin user lists.
	key.Team.Member.ConcurrencyLimit = 0
	key.Team.Binding.ConcurrencyLimit = 0
	concScopes = key.teamRequestScopes(false)
	require.Len(t, concScopes, 1)
	require.Equal(t, TeamRequestScope{Scope: "member", ID: 88, Limit: 0}, concScopes[0])

	// RPM scopes keep original behavior.
	rpmScopes := key.teamRequestScopes(true)
	require.Len(t, rpmScopes, 1)
	require.Equal(t, TeamRequestScope{Scope: "member", ID: 88, Limit: 60}, rpmScopes[0])
}

func TestUnifiedAPIKeySnapshotRoundTripAndClones(t *testing.T) {
	memberID := int64(42)
	groupID := int64(9)
	personalTierConc := 18
	owner := &User{
		ID:                    42,
		Email:                 "alice@example.com",
		Username:              "alice",
		Status:                StatusActive,
		Role:                  RoleUser,
		Balance:               12.5,
		Concurrency:           5,
		MembershipConcurrency: &personalTierConc,
	}
	principal := &User{
		ID:          9001,
		Email:       "team-principal-3@team.sub2api.invalid",
		Status:      StatusActive,
		Role:        RoleUser,
		Balance:     500,
		Concurrency: 50,
	}
	orig := &APIKey{
		ID:                777,
		UserID:            owner.ID,
		OwnerUserID:       owner.ID,
		OwnerUser:         owner,
		User:              owner,
		TeamPrincipalUser: principal,
		GroupID:           &groupID,
		Key:               "sk-unified-test-key-1234567890",
		Name:              "Unified Work Key",
		Status:            StatusActive,
		WalletBillingMode: WalletBillingModeTeamThenPersonal,
		Team: &APIKeyTeamSnapshot{
			TeamID:                    3,
			PrincipalUserID:           principal.ID,
			TeamStatus:                StatusActive,
			MemberUserID:              &memberID,
			MemberUserStatus:          StatusActive,
			MemberStatus:              StatusActive,
			MemberRole:                "member",
			MemberPersonalConcurrency: owner.EffectiveConcurrency(),
			IsUnifiedKey:              true,
			KeyScope:                  "member",
			BindingStatus:             StatusActive,
			Member:                    TeamScopeLimits{ConcurrencyLimit: 5},
		},
	}

	svc := &APIKeyService{}
	snap := svc.snapshotFromAPIKey(context.Background(), orig)
	require.NotNil(t, snap)
	require.Equal(t, apiKeyAuthSnapshotVersion, snap.Version)
	require.Equal(t, WalletBillingModeTeamThenPersonal, snap.WalletBillingMode)
	require.Equal(t, int64(42), snap.OwnerUserID)
	require.NotNil(t, snap.TeamPrincipalUser)
	require.Equal(t, int64(9001), snap.TeamPrincipalUser.ID)
	require.Equal(t, 50, snap.TeamPrincipalUser.Concurrency)
	require.Equal(t, 18, snap.User.Concurrency)

	restored := svc.snapshotToAPIKey(orig.Key, snap)
	require.NotNil(t, restored)
	require.False(t, restored.IsLegacyPrincipalTeamKey())
	require.Equal(t, WalletBillingModeTeamThenPersonal, restored.EffectiveWalletBillingMode())
	require.NotNil(t, restored.TeamPrincipalUser)
	require.Equal(t, int64(9001), restored.TeamPrincipalUser.ID)

	teamView := restored.CloneForTeamBilling()
	require.Equal(t, int64(9001), teamView.UserID)
	require.Equal(t, int64(9001), teamView.User.ID)
	require.Equal(t, 50, teamView.User.EffectiveConcurrency())
	require.NotNil(t, teamView.Team)
	require.Equal(t, 18, teamView.Team.MemberPersonalConcurrency)

	personalView := restored.CloneForPersonalBilling()
	require.Equal(t, int64(42), personalView.UserID)
	require.Equal(t, int64(42), personalView.User.ID)
	require.Equal(t, 18, personalView.User.EffectiveConcurrency())
	require.Nil(t, personalView.Team)
	require.Nil(t, personalView.TeamAttribution)
	require.False(t, personalView.IsTeamCredential())
}

type stubTeamWalletSettingRepo struct {
	SettingRepository
}

func (stubTeamWalletSettingRepo) GetValue(_ context.Context, key string) (string, error) {
	if key == SettingKeyTeamWorkspaceEnabled {
		return "true", nil
	}
	return "", ErrSettingNotFound
}

func TestTeamMemberWalletDisabledGateAndSnapshot(t *testing.T) {
	memberID := int64(42)
	groupID := int64(9)
	principal := &User{
		ID:          9001,
		Email:       "team-principal-3@team.sub2api.invalid",
		Status:      StatusActive,
		Role:        RoleUser,
		Balance:     500,
		Concurrency: 50,
	}
	baseSnap := func(disabled bool, scope string) *APIKeyTeamSnapshot {
		return &APIKeyTeamSnapshot{
			TeamID:               3,
			PrincipalUserID:      principal.ID,
			TeamStatus:           StatusActive,
			MemberUserID:         &memberID,
			MemberUserStatus:     StatusActive,
			MemberStatus:         StatusActive,
			MemberRole:           "member",
			MemberWalletDisabled: disabled,
			KeyScope:             scope,
			BindingStatus:        StatusActive,
		}
	}

	// Default zero value (legacy cached snapshots without the field) stays active.
	require.True(t, baseSnap(false, "member").IsActive())
	// Disabled member wallet immediately deactivates member-scoped snapshots in memory.
	require.False(t, baseSnap(true, "member").IsActive())
	// Service-scoped keys are unaffected by member wallet toggles.
	require.True(t, baseSnap(true, "service").IsActive())

	svc := &APIKeyService{teamSettings: &SettingService{settingRepo: stubTeamWalletSettingRepo{}}}
	key := &APIKey{
		ID:      888,
		UserID:  principal.ID,
		User:    principal,
		GroupID: &groupID,
		Group: &Group{
			ID:               groupID,
			Status:           StatusActive,
			SubscriptionType: SubscriptionTypeStandard,
		},
		Status: StatusActive,
		Team:   baseSnap(true, "member"),
	}
	resolved, err := svc.AuthorizeTeamGatewayKey(context.Background(), key, nil)
	require.Nil(t, resolved)
	require.ErrorIs(t, err, ErrTeamMemberWalletDisabled)
}
