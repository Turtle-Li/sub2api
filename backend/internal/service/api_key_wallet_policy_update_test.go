//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

type walletPolicyUpdateRepoStub struct {
	APIKeyRepository
	key          *APIKey
	updateCalls  int
	syncCalls    int
	validateErr  error
	validateArgs struct {
		userID      int64
		keyID       int64
		groupID     *int64
		billingMode string
	}
}

func (s *walletPolicyUpdateRepoStub) GetByID(_ context.Context, _ int64) (*APIKey, error) {
	clone := *s.key
	return &clone, nil
}

func (s *walletPolicyUpdateRepoStub) Update(_ context.Context, _ *APIKey, _ APIKeyUpdateFields) error {
	s.updateCalls++
	return nil
}

func (s *walletPolicyUpdateRepoStub) ValidateUnifiedAPIKeyWalletPolicy(_ context.Context, userID, keyID int64, groupID *int64, billingMode string, _ *int64) error {
	s.validateArgs.userID = userID
	s.validateArgs.keyID = keyID
	s.validateArgs.groupID = groupID
	s.validateArgs.billingMode = billingMode
	return s.validateErr
}

func (s *walletPolicyUpdateRepoStub) SyncUnifiedAPIKeyWalletPolicy(_ context.Context, _, _ int64, _ *int64, _ string, _ *int64) error {
	s.syncCalls++
	return nil
}

type walletPolicyUserRepoStub struct {
	UserRepository
	user *User
}

func (s *walletPolicyUserRepoStub) GetByID(_ context.Context, _ int64) (*User, error) {
	return s.user, nil
}

type walletPolicyGroupRepoStub struct {
	GroupRepository
	group *Group
}

func (s *walletPolicyGroupRepoStub) GetByID(_ context.Context, _ int64) (*Group, error) {
	return s.group, nil
}

func TestAPIKeyService_Update_PrevalidatesTeamWalletBeforePersistingGroupChange(t *testing.T) {
	t.Parallel()

	oldGroupID := int64(5)
	newGroupID := int64(52)
	repo := &walletPolicyUpdateRepoStub{
		key: &APIKey{
			ID:                101,
			UserID:            1,
			Key:               "sk-admin-test",
			Name:              "admin-key",
			GroupID:           &oldGroupID,
			Status:            StatusActive,
			WalletBillingMode: WalletBillingModeTeamThenPersonal,
		},
		validateErr: ErrTeamExclusiveGroupNotAuthorized,
	}
	userRepo := &walletPolicyUserRepoStub{
		user: &User{
			ID:            1,
			Role:          RoleAdmin,
			Status:        StatusActive,
			AllowedGroups: []int64{5, 52},
		},
	}
	groupRepo := &walletPolicyGroupRepoStub{
		group: &Group{
			ID:               52,
			Name:             "测试分组",
			IsExclusive:      true,
			SubscriptionType: SubscriptionTypeStandard,
			Status:           StatusActive,
		},
	}
	svc := NewAPIKeyService(repo, userRepo, groupRepo, nil, nil, nil, nil)

	_, err := svc.Update(context.Background(), 101, 1, UpdateAPIKeyRequest{
		GroupID: &newGroupID,
	})
	require.ErrorIs(t, err, ErrTeamExclusiveGroupNotAuthorized)
	require.Equal(t, 0, repo.updateCalls, "api_keys must not be mutated when team wallet prevalidation fails")
	require.Equal(t, 0, repo.syncCalls)
	require.NotNil(t, repo.validateArgs.groupID)
	require.Equal(t, int64(52), *repo.validateArgs.groupID)
	require.Equal(t, WalletBillingModeTeamThenPersonal, repo.validateArgs.billingMode)
}
