package migrations

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTeamWorkspaceMigrationContracts(t *testing.T) {
	core, err := FS.ReadFile("308_team_workspace_core.sql")
	require.NoError(t, err)
	for _, name := range []string{"teams", "team_principals", "team_members", "team_invitations", "team_projects", "team_api_key_bindings", "team_budget_counters", "team_wallet_ledger", "team_payment_orders", "team_usage_attributions", "team_audit_logs", "team_budget_alert_outbox"} {
		require.Contains(t, string(core), "CREATE TABLE IF NOT EXISTS "+name+" (")
	}
	require.Contains(t, string(core), "'team_workspace_enabled', 'false'")
	require.Contains(t, string(core), "token_hash")
	require.Contains(t, string(core), "role = 'member'")
	triggers, err := FS.ReadFile("309_team_workspace_triggers.sql")
	require.NoError(t, err)
	require.Contains(t, string(triggers), "enqueue_auth_cache_invalidation(")
	require.NotContains(t, strings.ToLower(string(triggers)), "digest(")
	require.Contains(t, string(triggers), "CREATE TRIGGER trg_users_team_member_auth_cache_invalidate")
	require.Contains(t, string(triggers), "CREATE TRIGGER trg_teams_guard_identity")
	require.Contains(t, string(triggers), "CREATE TRIGGER trg_team_key_bindings_guard_identity")
	require.Contains(t, string(triggers), "CREATE TRIGGER trg_guard_team_principal_user")

	refinements, err := FS.ReadFile("fork_202612052000_team_workspace_refinements.sql")
	require.NoError(t, err)
	require.Contains(t, string(refinements), "restrict_public_groups = FALSE")
	require.Contains(t, string(refinements), "'team_delete'")
	require.Contains(t, string(refinements), "RETURN OLD;")

	createPerm, err := FS.ReadFile("fork_202612052350_user_can_create_team.sql")
	require.NoError(t, err)
	require.Contains(t, string(createPerm), "ADD COLUMN IF NOT EXISTS can_create_team BOOLEAN NOT NULL DEFAULT FALSE")

	optionalSlug, err := FS.ReadFile("fork_202612081500_team_optional_slug.sql")
	require.NoError(t, err)
	require.Contains(t, string(optionalSlug), "ALTER COLUMN slug SET DEFAULT ''")
	require.Contains(t, string(optionalSlug), "WHERE deleted_at IS NULL AND slug <> ''")
}
