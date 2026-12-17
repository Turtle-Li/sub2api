package migrations

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTeamVoiceQuotaAndSharingMigrationEmbedded(t *testing.T) {
	raw, err := FS.ReadFile("fork_202612172115_team_voice_quota_and_sharing.sql")
	require.NoError(t, err)
	sql := string(raw)
	require.True(t, strings.Contains(sql, "ADD COLUMN IF NOT EXISTS team_id BIGINT REFERENCES teams(id)"))
	require.True(t, strings.Contains(sql, "CREATE TABLE IF NOT EXISTS team_voice_quota_requests"))
	require.True(t, strings.Contains(sql, "idx_user_custom_voices_disabled_reap"))
	require.True(t, strings.Contains(sql, "idx_team_voice_quota_requests_member_active"))
}
