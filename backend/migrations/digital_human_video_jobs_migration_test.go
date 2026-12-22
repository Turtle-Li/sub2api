package migrations

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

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
