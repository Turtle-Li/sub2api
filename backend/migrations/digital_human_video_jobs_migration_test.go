package migrations

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDigitalHumanCodenameForwardMigration(t *testing.T) {
	raw, err := FS.ReadFile("fork_202612260230_digital_human_codename_ids.sql")
	require.NoError(t, err)
	sql := string(raw)
	const ids = "'echo','pulse','aura','nova','aria'"
	const all = ids + ",'dh-latentsync-lite','dh-infinitetalk-fast','dh-infinitetalk-pro','dh-nova','dh-aria'"
	for _, clause := range []string{
		"digital_human_video_jobs_model_check CHECK (model IN (" + all + "))",
		"video_studio_jobs_seconds_check CHECK (", "CASE WHEN model IN (" + all + ")",
		"THEN seconds BETWEEN 1 AND 180 ELSE seconds BETWEEN 1 AND 120 END",
		"CREATE OR REPLACE FUNCTION video_studio_directory_card(g groups)", all + "]",
		"FROM video_model_registry_models", "INSERT INTO video_studio_price_directory",
		"WHERE (g.models_list_config->'models') ?| ARRAY[" + ids + "]",
		"WHERE video_studio_price_directory.card IS DISTINCT FROM EXCLUDED.card",
	} {
		require.Contains(t, sql, clause)
	}
	require.NotRegexp(t, `(?i)UPDATE\s+(groups|digital_human_video_jobs|video_studio_jobs)\b`, sql)
}

func TestDigitalHumanVideoJobsMigrationEmbedded(t *testing.T) {
	raw, err := FS.ReadFile("fork_202612220100_digital_human_video_jobs.sql")
	require.NoError(t, err)
	sql := string(raw)
	require.Contains(t, sql, "CREATE TABLE IF NOT EXISTS digital_human_video_jobs")
	require.Contains(t, sql, "dh-latentsync-lite")
	require.Contains(t, sql, "dh-infinitetalk-fast")
	require.Contains(t, sql, "dh-infinitetalk-pro")
	require.Contains(t, sql, "seconds BETWEEN 5 AND 60")
	require.Contains(t, sql, "video_studio_directory_card")
	require.True(t, strings.Contains(sql, "^dhv_[0-9a-f]{32}$"))
}

func TestDigitalHumanLongClipsMigrationEmbedded(t *testing.T) {
	raw, err := FS.ReadFile("fork_202612230100_digital_human_long_clips_and_segments.sql")
	require.NoError(t, err)
	for _, clause := range []string{"seconds BETWEEN 5 AND 180", "seconds BETWEEN 1 AND 120", "seconds BETWEEN 1 AND 180", "model IN ('dh-latentsync-lite','dh-infinitetalk-fast','dh-infinitetalk-pro')", "PRIMARY KEY (parent_job_id, seg_index)", "(state, next_poll_at, updated_at)", "is_segmented BOOLEAN NOT NULL DEFAULT FALSE", "stitched_stage_key TEXT NOT NULL DEFAULT ''"} {
		require.Contains(t, string(raw), clause)
	}
}

func TestDigitalHumanNovaAriaForwardMigration(t *testing.T) {
	raw, err := FS.ReadFile("fork_202612250200_digital_human_nova_aria.sql")
	require.NoError(t, err)
	sql := string(raw)
	for _, clause := range []string{
		"digital_human_video_jobs_model_check CHECK (model IN ('dh-latentsync-lite','dh-infinitetalk-fast','dh-infinitetalk-pro','dh-nova','dh-aria'))",
		"digital_human_video_jobs_tier_check CHECK (tier IN ('a1_latentsync','b1_infinitetalk_fast','b1_infinitetalk_v2v','c1_vidu_s3','d1_heygen_avatar6'))",
		"CASE WHEN model IN ('dh-latentsync-lite','dh-infinitetalk-fast','dh-infinitetalk-pro','dh-nova','dh-aria')",
		"THEN seconds BETWEEN 1 AND 180 ELSE seconds BETWEEN 1 AND 120 END",
		"CREATE OR REPLACE FUNCTION video_studio_directory_card(g groups)",
		"'dh-latentsync-lite','dh-infinitetalk-fast','dh-infinitetalk-pro','dh-nova','dh-aria']",
		"WHERE (g.models_list_config->'models') ?| ARRAY['dh-nova','dh-aria']",
		"ON CONFLICT (group_id) DO UPDATE", "WHERE video_studio_price_directory.card IS DISTINCT FROM EXCLUDED.card",
	} {
		require.Contains(t, sql, clause)
	}
}
