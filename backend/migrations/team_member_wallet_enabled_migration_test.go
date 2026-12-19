package migrations_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTeamMemberWalletEnabledMigration(t *testing.T) {
	sqlBytes, err := os.ReadFile("fork_202612191735_team_member_wallet_enabled.sql")
	require.NoError(t, err)
	sql := string(sqlBytes)

	for _, part := range []string{
		"ALTER TABLE team_members",
		"ADD COLUMN IF NOT EXISTS wallet_enabled BOOLEAN NOT NULL DEFAULT TRUE",
		"ALTER TABLE team_invitations",
		"ADD COLUMN IF NOT EXISTS default_wallet_enabled BOOLEAN NOT NULL DEFAULT TRUE",
		"trg_team_members_auth_cache_invalidate",
		"AFTER UPDATE OF status, role, wallet_enabled",
	} {
		require.Contains(t, sql, part)
	}
}
