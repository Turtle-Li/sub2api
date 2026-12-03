//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

type walletPoolTestAccountRepo struct {
	schedulerTestOpenAIAccountRepo
	byID map[int64]*Account
}

func (r walletPoolTestAccountRepo) GetByIDs(_ context.Context, ids []int64) ([]*Account, error) {
	out := make([]*Account, 0, len(ids))
	for _, id := range ids {
		if acc, ok := r.byID[id]; ok {
			copied := *acc
			out = append(out, &copied)
		}
	}
	return out, nil
}

func TestOpenAIImageWalletAccountsPoolMergesForUnifiedGroupOnly(t *testing.T) {
	groupID := int64(45)
	otherGroupID := int64(6)

	directAcc := Account{
		ID:          251,
		Name:        "rainflow",
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Credentials: map[string]any{
			"api_key":       "sk-direct",
			"model_mapping": map[string]any{"gpt-image-2": "gpt-image-2"},
		},
	}
	walletGPT := Account{
		ID:          249,
		Name:        "gpt-26",
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Credentials: map[string]any{
			"api_key":       "sk-249",
			"model_mapping": map[string]any{"gpt-image-2.6-sunburst": "gpt-image-2.6-sunburst"},
		},
	}
	walletMuse := Account{
		ID:          227,
		Name:        "muse",
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Credentials: map[string]any{
			"api_key":       "sk-227",
			"model_mapping": map[string]any{"muse-image": "muse-image"},
		},
	}
	walletGemini := Account{
		ID:          3,
		Name:        "gemini",
		Platform:    PlatformGemini,
		Type:        AccountTypeOAuth,
		Status:      StatusActive,
		Schedulable: true,
	}

	repo := walletPoolTestAccountRepo{
		schedulerTestOpenAIAccountRepo: schedulerTestOpenAIAccountRepo{accounts: []Account{directAcc}},
		byID: map[int64]*Account{
			249: &walletGPT,
			227: &walletMuse,
			3:   &walletGemini,
		},
	}
	svc := &OpenAIGatewayService{accountRepo: repo}

	// Without wallet context: only direct account 251 is seen; 2.6-sunburst is unavailable.
	baseDiag := svc.DiagnoseModelAvailabilityForPlatform(context.Background(), &groupID, "gpt-image-2.6-sunburst", PlatformOpenAI)
	require.True(t, baseDiag.HasAccountsInPool)
	require.False(t, baseDiag.HasModelSupport)

	// With wallet context matching group 45: merges 249 and 227, skips Gemini account 3.
	walletCtx := WithOpenAIImageWalletAccounts(context.Background(), groupID, []int64{3, 227, 249})
	list, err := svc.listSchedulableAccounts(walletCtx, &groupID, PlatformOpenAI)
	require.NoError(t, err)
	require.Len(t, list, 3)

	walletDiag := svc.DiagnoseModelAvailabilityForPlatform(walletCtx, &groupID, "gpt-image-2.6-sunburst", PlatformOpenAI)
	require.True(t, walletDiag.HasAccountsInPool)
	require.True(t, walletDiag.HasModelSupport)

	museDiag := svc.DiagnoseModelAvailabilityForPlatform(walletCtx, &groupID, "muse-image", PlatformOpenAI)
	require.True(t, museDiag.HasModelSupport)

	// Non-matching group must NEVER inherit group 45's wallet accounts.
	otherList, err := svc.listSchedulableAccounts(walletCtx, &otherGroupID, PlatformOpenAI)
	require.NoError(t, err)
	require.Len(t, otherList, 1)
	require.Equal(t, int64(251), otherList[0].ID)
}
