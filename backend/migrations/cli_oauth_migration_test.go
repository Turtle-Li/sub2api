package migrations

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCLIOAuthMigration(t *testing.T) {
	b, e := FS.ReadFile("fork_202612092320_cli_oauth.sql")
	require.NoError(t, e)
	s := string(b)
	require.NotContains(t, s, "mcp_oauth")
	for _, v := range []string{"CREATE TABLE IF NOT EXISTS cli_oauth_grants", "CREATE TABLE IF NOT EXISTS cli_oauth_codes", "CREATE TABLE IF NOT EXISTS cli_oauth_credentials", "idx_cli_oauth_grants_user_created", "idx_cli_oauth_grants_expiry", "idx_cli_oauth_codes_grant", "idx_cli_oauth_credentials_grant", "scopes TEXT[] NOT NULL", "REFERENCES users(id) ON DELETE CASCADE", "REFERENCES cli_oauth_grants(id) ON DELETE CASCADE", "code_hash VARCHAR(64) PRIMARY KEY", "key_hash VARCHAR(64) PRIMARY KEY", "CHECK (kind IN ('access', 'refresh'))"} {
		require.Contains(t, s, v)
	}
}
