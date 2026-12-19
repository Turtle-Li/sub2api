package service

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func newTeamActorGatewayServiceForTest(usageRepo UsageLogRepository, billingRepo UsageBillingRepository) *GatewayService {
	cfg := &config.Config{}
	cfg.Default.RateMultiplier = 1.0
	svc := NewGatewayService(
		nil,
		nil,
		usageRepo,
		nil,
		&openAIRecordUsageUserRepoStub{},
		&openAIRecordUsageSubRepoStub{},
		nil,
		nil,
		cfg,
		nil,
		nil,
		NewBillingService(cfg, nil),
		nil,
		&BillingCacheService{},
		nil,
		nil,
		&DeferredService{},
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
	)
	svc.usageBillingRepo = billingRepo
	return svc
}

func TestAPIKeyEffectiveUsageActorUserID(t *testing.T) {
	t.Parallel()

	memberID := int64(42)
	principalID := int64(200)
	principalUser := &User{ID: principalID, Email: "team-principal-2@team.sub2api.invalid", Status: StatusActive}
	memberUser := &User{ID: memberID, Email: "alice@example.com", Status: StatusActive}

	t.Run("unified key cloned for team billing attributes to real member", func(t *testing.T) {
		unifiedKey := &APIKey{
			ID:                10,
			UserID:            memberID,
			User:              memberUser,
			OwnerUserID:       memberID,
			OwnerUser:         memberUser,
			TeamPrincipalUser: principalUser,
			WalletBillingMode: WalletBillingModeTeam,
			Team: &APIKeyTeamSnapshot{
				TeamID:          2,
				PrincipalUserID: principalID,
				TeamStatus:      StatusActive,
				BindingStatus:   StatusActive,
				MemberUserID:    &memberID,
				KeyScope:        "member",
				IsUnifiedKey:    true,
			},
		}
		billedKey := unifiedKey.CloneForTeamBilling()
		require.Equal(t, principalID, billedKey.UserID, "billing principal remains on cloned key")
		require.Equal(t, principalID, billedKey.User.ID)
		require.Equal(t, memberID, billedKey.EffectiveUsageActorUserID(billedKey.User.ID))
		require.Equal(t, memberID, ResolveUsageLogActorUserID(billedKey, billedKey.User))
	})

	t.Run("legacy member-bound sk-team key attributes to member_user_id", func(t *testing.T) {
		legacyMemberKey := &APIKey{
			ID:     11,
			Key:    "sk-team-member-fixture",
			UserID: principalID,
			User:   principalUser,
			Team: &APIKeyTeamSnapshot{
				TeamID:          2,
				PrincipalUserID: principalID,
				TeamStatus:      StatusActive,
				BindingStatus:   StatusActive,
				MemberUserID:    &memberID,
				KeyScope:        "member",
				IsUnifiedKey:    false,
			},
		}
		require.Equal(t, memberID, ResolveUsageLogActorUserID(legacyMemberKey, principalUser))
	})

	t.Run("legacy unbound service sk-team key falls back to principal", func(t *testing.T) {
		legacyServiceKey := &APIKey{
			ID:     12,
			Key:    "sk-team-service-fixture",
			UserID: principalID,
			User:   principalUser,
			Team: &APIKeyTeamSnapshot{
				TeamID:          2,
				PrincipalUserID: principalID,
				TeamStatus:      StatusActive,
				BindingStatus:   StatusActive,
				KeyScope:        "service",
				IsUnifiedKey:    false,
			},
		}
		require.Equal(t, principalID, ResolveUsageLogActorUserID(legacyServiceKey, principalUser))
	})

	t.Run("corrupted owner_user_id matching principal falls through to member_user_id", func(t *testing.T) {
		key := &APIKey{
			ID:                13,
			UserID:            principalID,
			User:              principalUser,
			OwnerUserID:       principalID,
			TeamPrincipalUser: principalUser,
			Team: &APIKeyTeamSnapshot{
				TeamID:          2,
				PrincipalUserID: principalID,
				MemberUserID:    &memberID,
			},
		}
		require.Equal(t, memberID, ResolveUsageLogActorUserID(key, principalUser))
	})

	t.Run("personal key and nil api key fall back to caller user", func(t *testing.T) {
		personalKey := &APIKey{ID: 14, UserID: memberID, User: memberUser}
		require.Equal(t, memberID, ResolveUsageLogActorUserID(personalKey, memberUser))
		require.Equal(t, memberID, ResolveUsageLogActorUserID(nil, memberUser))
	})
}

func TestGatewayServiceRecordUsage_TeamBillingAttributesUsageLogToMemberWhileBillingPrincipal(t *testing.T) {
	t.Parallel()

	memberID := int64(42)
	principalID := int64(200)
	groupID := int64(7)
	principalUser := &User{ID: principalID, Email: "team-principal-2@team.sub2api.invalid", Status: StatusActive}
	memberUser := &User{ID: memberID, Email: "alice@example.com", Status: StatusActive}

	cases := []struct {
		name string
		key  *APIKey
	}{
		{
			name: "unified team key",
			key: (&APIKey{
				ID:                101,
				Key:               "sk-unified-member",
				UserID:            memberID,
				User:              memberUser,
				OwnerUserID:       memberID,
				OwnerUser:         memberUser,
				TeamPrincipalUser: principalUser,
				WalletBillingMode: WalletBillingModeTeam,
				GroupID:           &groupID,
				Group:             &Group{ID: groupID, Platform: PlatformAnthropic, RateMultiplier: 1.0},
				Team: &APIKeyTeamSnapshot{
					TeamID:           2,
					PrincipalUserID:  principalID,
					TeamStatus:       StatusActive,
					BindingStatus:    StatusActive,
					MemberUserID:     &memberID,
					MemberStatus:     StatusActive,
					MemberUserStatus: StatusActive,
					KeyScope:         "member",
					IsUnifiedKey:     true,
					BillingTimezone:  "UTC",
				},
				TeamAttribution: &ResolvedTeamAttribution{at: time.Now()},
			}).CloneForTeamBilling(),
		},
		{
			name: "legacy member-bound sk-team key",
			key: &APIKey{
				ID:      102,
				Key:     "sk-team-member-legacy",
				UserID:  principalID,
				User:    principalUser,
				GroupID: &groupID,
				Group:   &Group{ID: groupID, Platform: PlatformAnthropic, RateMultiplier: 1.0},
				Team: &APIKeyTeamSnapshot{
					TeamID:           2,
					PrincipalUserID:  principalID,
					TeamStatus:       StatusActive,
					BindingStatus:    StatusActive,
					MemberUserID:     &memberID,
					MemberStatus:     StatusActive,
					MemberUserStatus: StatusActive,
					KeyScope:         "member",
					IsUnifiedKey:     false,
					BillingTimezone:  "UTC",
				},
				TeamAttribution: &ResolvedTeamAttribution{at: time.Now()},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			usageRepo := &openAIRecordUsageLogRepoStub{inserted: true}
			billingRepo := &openAIRecordUsageBillingRepoStub{}
			svc := newTeamActorGatewayServiceForTest(usageRepo, billingRepo)

			err := svc.RecordUsage(context.Background(), &RecordUsageInput{
				Result: &ForwardResult{
					RequestID: "req-gw-team-" + tc.key.Key,
					Model:     "claude-sonnet-4-5",
					Usage:     ClaudeUsage{InputTokens: 1000, OutputTokens: 200},
				},
				APIKey:  tc.key,
				User:    tc.key.User,
				Account: &Account{ID: 5, Platform: PlatformAnthropic, Type: AccountTypeAPIKey},
			})
			require.NoError(t, err)
			require.Equal(t, 1, billingRepo.calls)
			require.NotNil(t, billingRepo.lastCmd)
			require.Equal(t, principalID, billingRepo.lastCmd.UserID, "team wallet debit must stay on team principal")
			require.NotNil(t, billingRepo.lastCmd.TeamBilling)
			require.Equal(t, int64(2), billingRepo.lastCmd.TeamBilling.Policy.TeamID)
			require.NotNil(t, billingRepo.lastCmd.TeamBilling.Policy.MemberUserID)
			require.Equal(t, memberID, *billingRepo.lastCmd.TeamBilling.Policy.MemberUserID)

			require.Equal(t, 1, usageRepo.calls)
			require.NotNil(t, usageRepo.lastLog)
			require.Equal(t, memberID, usageRepo.lastLog.UserID, "usage_logs.user_id must belong to the invoking human member")
		})
	}
}

func TestOpenAIGatewayServiceRecordUsage_TeamBillingAttributesUsageLogToMemberWhileBillingPrincipal(t *testing.T) {
	t.Parallel()

	memberID := int64(42)
	principalID := int64(200)
	groupID := int64(9)
	principalUser := &User{ID: principalID, Email: "team-principal-2@team.sub2api.invalid", Status: StatusActive}
	memberUser := &User{ID: memberID, Email: "alice@example.com", Status: StatusActive}

	billedKey := (&APIKey{
		ID:                201,
		Key:               "sk-unified-openai-member",
		UserID:            memberID,
		User:              memberUser,
		OwnerUserID:       memberID,
		OwnerUser:         memberUser,
		TeamPrincipalUser: principalUser,
		WalletBillingMode: WalletBillingModeTeamThenPersonal,
		GroupID:           &groupID,
		Group:             &Group{ID: groupID, Platform: PlatformOpenAI, RateMultiplier: 1.0},
		Team: &APIKeyTeamSnapshot{
			TeamID:           2,
			PrincipalUserID:  principalID,
			TeamStatus:       StatusActive,
			BindingStatus:    StatusActive,
			MemberUserID:     &memberID,
			MemberStatus:     StatusActive,
			MemberUserStatus: StatusActive,
			KeyScope:         "member",
			IsUnifiedKey:     true,
			BillingTimezone:  "UTC",
		},
		TeamAttribution: &ResolvedTeamAttribution{at: time.Now()},
	}).CloneForTeamBilling()

	usageRepo := &openAIRecordUsageLogRepoStub{inserted: true}
	billingRepo := &openAIRecordUsageBillingRepoStub{}
	svc := newOpenAIRecordUsageServiceWithBillingRepoForTest(usageRepo, billingRepo, &openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{}, nil)

	err := svc.RecordUsage(context.Background(), &OpenAIRecordUsageInput{
		Result: &OpenAIForwardResult{
			RequestID: "req-openai-team-member",
			Model:     "gpt-5.1",
			Usage:     OpenAIUsage{InputTokens: 1200, OutputTokens: 300},
		},
		APIKey:  billedKey,
		User:    billedKey.User,
		Account: &Account{ID: 6, Platform: PlatformOpenAI, Type: AccountTypeAPIKey},
	})
	require.NoError(t, err)

	require.Equal(t, 1, billingRepo.calls)
	require.NotNil(t, billingRepo.lastCmd)
	require.Equal(t, principalID, billingRepo.lastCmd.UserID, "team wallet debit must stay on team principal")
	require.NotNil(t, billingRepo.lastCmd.TeamBilling)
	require.Equal(t, int64(2), billingRepo.lastCmd.TeamBilling.Policy.TeamID)

	require.Equal(t, 1, usageRepo.calls)
	require.NotNil(t, usageRepo.lastLog)
	require.Equal(t, memberID, usageRepo.lastLog.UserID, "usage_logs.user_id must belong to the invoking human member")
}
