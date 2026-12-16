package migrations

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCLIOAuthDeviceMigration(t *testing.T) {
	b, err := FS.ReadFile("fork_202612161645_cli_oauth_device_authorizations.sql")
	require.NoError(t, err)
	s := string(b)
	require.NotContains(t, s, "mcp_oauth")
	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS cli_oauth_device_authorizations",
		"device_code_hash VARCHAR(64) PRIMARY KEY",
		"user_code_hash VARCHAR(64) NOT NULL UNIQUE",
		"requested_scopes TEXT[] NOT NULL",
		"grant_id VARCHAR(43) UNIQUE REFERENCES cli_oauth_grants(id) ON DELETE CASCADE",
		"CHECK (status IN ('pending', 'approved', 'denied', 'consumed'))",
		"poll_interval INTEGER NOT NULL CHECK (poll_interval > 0)",
		"idx_cli_oauth_device_expires",
	} {
		require.Contains(t, s, want)
	}
}
