package dto

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAccountDTO_PinnedProjectionAndExtraRedaction(t *testing.T) {
	const ts = "2026-12-19T09:15:00.000000000Z"

	pinnedAcc := &service.Account{
		ID:       11,
		Name:     "openai-official",
		Platform: service.PlatformOpenAI,
		Type:     service.AccountTypeOAuth,
		Extra: map[string]any{
			service.AccountPinnedAtExtraKey: ts,
			"email":                         "owner@example.com",
		},
	}

	shallow := AccountFromServiceShallow(pinnedAcc)
	require.True(t, shallow.Pinned)
	require.NotNil(t, shallow.PinnedAt)
	require.Equal(t, ts, *shallow.PinnedAt)
	require.NotContains(t, shallow.Extra, service.AccountPinnedAtExtraKey)
	require.Equal(t, "owner@example.com", shallow.Extra["email"])

	listItem := AccountListItemFromAccount(shallow)
	require.True(t, listItem.Pinned)
	require.NotNil(t, listItem.PinnedAt)
	require.Equal(t, ts, *listItem.PinnedAt)
	require.NotContains(t, listItem.Extra, service.AccountPinnedAtExtraKey)

	unpinnedAcc := &service.Account{
		ID:       12,
		Name:     "openai-relay",
		Platform: service.PlatformOpenAI,
		Type:     service.AccountTypeAPIKey,
		Extra: map[string]any{
			service.AccountPinnedAtExtraKey: "   ",
		},
	}
	unpinnedDTO := AccountListItemFromAccount(AccountFromServiceShallow(unpinnedAcc))
	require.False(t, unpinnedDTO.Pinned)
	require.Nil(t, unpinnedDTO.PinnedAt)
	require.NotContains(t, unpinnedDTO.Extra, service.AccountPinnedAtExtraKey)
}
