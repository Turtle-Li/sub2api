package handler

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestOpsErrorLogActorUserID(t *testing.T) {
	t.Parallel()

	memberID := int64(42)
	principalID := int64(200)
	principal := &service.User{ID: principalID, Email: "team-principal-2@team.sub2api.invalid", Status: service.StatusActive}
	member := &service.User{ID: memberID, Email: "alice@example.com", Status: service.StatusActive}

	unifiedBilled := (&service.APIKey{
		ID:                10,
		UserID:            memberID,
		User:              member,
		OwnerUserID:       memberID,
		OwnerUser:         member,
		TeamPrincipalUser: principal,
		WalletBillingMode: service.WalletBillingModeTeam,
		Team: &service.APIKeyTeamSnapshot{
			TeamID:          2,
			PrincipalUserID: principalID,
			MemberUserID:    &memberID,
			KeyScope:        "member",
			IsUnifiedKey:    true,
		},
	}).CloneForTeamBilling()

	got := opsErrorLogActorUserID(unifiedBilled)
	require.NotNil(t, got)
	require.Equal(t, memberID, *got)

	legacyMember := &service.APIKey{
		ID:     11,
		Key:    "sk-team-member-err",
		UserID: principalID,
		User:   principal,
		Team: &service.APIKeyTeamSnapshot{
			TeamID:          2,
			PrincipalUserID: principalID,
			MemberUserID:    &memberID,
			KeyScope:        "member",
			IsUnifiedKey:    false,
		},
	}
	got = opsErrorLogActorUserID(legacyMember)
	require.NotNil(t, got)
	require.Equal(t, memberID, *got)

	legacyService := &service.APIKey{
		ID:     12,
		Key:    "sk-team-service-err",
		UserID: principalID,
		User:   principal,
		Team: &service.APIKeyTeamSnapshot{
			TeamID:          2,
			PrincipalUserID: principalID,
			KeyScope:        "service",
			IsUnifiedKey:    false,
		},
	}
	got = opsErrorLogActorUserID(legacyService)
	require.NotNil(t, got)
	require.Equal(t, principalID, *got)

	personal := &service.APIKey{ID: 13, UserID: memberID, User: member}
	got = opsErrorLogActorUserID(personal)
	require.NotNil(t, got)
	require.Equal(t, memberID, *got)

	noUser := &service.APIKey{ID: 14, UserID: memberID}
	require.Nil(t, opsErrorLogActorUserID(noUser))
	require.Nil(t, opsErrorLogActorUserID(nil))
}
