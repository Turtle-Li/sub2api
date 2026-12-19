package migrations_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBackfillTeamUsageLogActorUserMigration(t *testing.T) {
	sqlBytes, err := os.ReadFile("fork_202612182320_backfill_team_usage_log_actor_user.sql")
	require.NoError(t, err)
	sql := string(sqlBytes)

	for _, part := range []string{
		"to_regclass('public.usage_logs')",
		"to_regclass('public.team_principals')",
		"LEFT JOIN team_usage_attributions tua",
		"LEFT JOIN team_api_key_bindings b",
		"LEFT JOIN api_keys k",
		"UPDATE usage_logs ul",
		"SET user_id = r.actor_user_id",
		"to_regclass('public.ops_error_logs')",
		"UPDATE ops_error_logs oel",
	} {
		require.Contains(t, sql, part)
	}
}
