package migrations_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestUnifiedTeamKeysAndConcurrencyMigration(t *testing.T) {
	sqlBytes, err := os.ReadFile("fork_202612181700_unified_team_keys_and_concurrency.sql")
	require.NoError(t, err)
	sql := string(sqlBytes)

	for _, part := range []string{
		"CREATE TABLE IF NOT EXISTS api_key_wallet_policies",
		"CHECK (billing_mode IN ('personal', 'team', 'team_then_personal'))",
		"ALTER TABLE team_members",
		"ALTER COLUMN concurrency_limit SET DEFAULT 5",
		"SET concurrency = 50",
		"sub2api.team_key_binding_transition",
		"trg_api_key_wallet_policies_auth_cache_invalidate",
		"AFTER UPDATE OF status, deleted_at, concurrency, rpm_limit OR DELETE ON users",
		"CREATE OR REPLACE FUNCTION virtual_bundle_path_authorized",
	} {
		require.Contains(t, sql, part)
	}
}
