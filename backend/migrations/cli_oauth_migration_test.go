package migrations

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCLIOAuthRefreshRecoveryMigration(t *testing.T) {
	b, err := FS.ReadFile("fork_202612241930_cli_oauth_refresh_recovery.sql")
	require.NoError(t, err)
	for _, clause := range []string{
		"ALTER TABLE cli_oauth_credentials",
		"ADD COLUMN IF NOT EXISTS refresh_attempt_hash VARCHAR(64)",
		"ADD COLUMN IF NOT EXISTS recovery_count INTEGER NOT NULL DEFAULT 0",
		"ADD COLUMN IF NOT EXISTS parent_refresh_hash VARCHAR(64)",
		"CREATE INDEX IF NOT EXISTS idx_cli_oauth_credentials_parent",
		"ON cli_oauth_credentials(grant_id, parent_refresh_hash)",
		"WHERE parent_refresh_hash IS NOT NULL",
	} {
		require.Contains(t, string(b), clause)
	}
	require.NotContains(t, string(b), "refresh_attempt_id")
	require.NotContains(t, string(b), "_token")
}

func TestCLIOAuthMigration(t *testing.T) {
	b, e := FS.ReadFile("fork_202612092320_cli_oauth.sql")
	require.NoError(t, e)
	s := string(b)
	require.NotContains(t, s, "mcp_oauth")
	for _, v := range []string{"CREATE TABLE IF NOT EXISTS cli_oauth_grants", "CREATE TABLE IF NOT EXISTS cli_oauth_codes", "CREATE TABLE IF NOT EXISTS cli_oauth_credentials", "idx_cli_oauth_grants_user_created", "idx_cli_oauth_grants_expiry", "idx_cli_oauth_codes_grant", "idx_cli_oauth_credentials_grant", "scopes TEXT[] NOT NULL", "REFERENCES users(id) ON DELETE CASCADE", "REFERENCES cli_oauth_grants(id) ON DELETE CASCADE", "code_hash VARCHAR(64) PRIMARY KEY", "key_hash VARCHAR(64) PRIMARY KEY", "CHECK (kind IN ('access', 'refresh'))"} {
		require.Contains(t, s, v)
	}
}
