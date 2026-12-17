package migrations_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSingleTeamAndCLITeamBillingMigration(t *testing.T) {
	sqlBytes, err := os.ReadFile("fork_202612171935_single_team_and_cli_team_billing.sql")
	require.NoError(t, err)
	sql := string(sqlBytes)

	for _, part := range []string{
		"cli_personal_fallback BOOLEAN NOT NULL DEFAULT FALSE",
		"idx_team_members_single_active_user",
		"RAISE WARNING",
		"CREATE TABLE IF NOT EXISTS cli_team_budget_holds",
		"idx_cli_team_budget_holds_active_team",
		"ALTER TABLE batch_image_jobs",
		"ALTER TABLE goodput_video_jobs",
		"ALTER TABLE cc_video_jobs",
		"ALTER TABLE canvas_bgm_jobs",
		"ALTER TABLE cli_idempotency_keys",
	} {
		require.Contains(t, sql, part)
	}
}
