package migrations

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestVirtualBundleMigrationLeavesHotTablesAdditive(t *testing.T) {
	data, err := FS.ReadFile("fork_202612082030_virtual_bundle_groups.sql")
	require.NoError(t, err)
	ddl := string(data)
	for _, table := range []string{"group_bundles", "group_bundle_routes", "api_key_capability_scopes", "bundle_client_model_profiles"} {
		require.Contains(t, ddl, "CREATE TABLE IF NOT EXISTS "+table+" (")
	}
	for _, table := range []string{"usage_logs", "batch_image_jobs", "goodput_video_jobs", "hiapi_video_jobs", "muse_studio_video_jobs", "workbuddy_video_jobs"} {
		require.Regexp(t, `ALTER TABLE (?:IF EXISTS )?`+table+`\s+ADD COLUMN IF NOT EXISTS entry_group_id BIGINT\s*[,;]`, ddl)
	}
	require.Contains(t, ddl, "('virtual_bundle_groups_enabled', 'false', NOW())")
	require.Contains(t, ddl, "('virtual_bundle_max_depth', '2', NOW())")
	require.NotContains(t, ddl, "platform='bundle'")

	indexes, err := FS.ReadFile("fork_202612082031_virtual_bundle_group_indexes_notx.sql")
	require.NoError(t, err)
	require.Contains(t, string(indexes), "CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_usage_logs_entry_group_created")
}
