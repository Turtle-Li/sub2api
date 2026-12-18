package migrations_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMuseVideo30sSecondsCheckMigration(t *testing.T) {
	sqlBytes, err := os.ReadFile("fork_202612181935_muse_video_30s_seconds_check.sql")
	require.NoError(t, err)
	sql := string(sqlBytes)

	for _, part := range []string{
		"muse_studio_video_jobs",
		"ADD CONSTRAINT muse_studio_video_jobs_seconds_check CHECK (seconds BETWEEN 4 AND 30)",
		"ALTER TABLE video_studio_jobs",
		"DROP CONSTRAINT IF EXISTS video_studio_jobs_seconds_check",
		"(model = 'muse-video' AND seconds BETWEEN 4 AND 30)",
		"(model IN ('kling-4.5', 'kling-4.5-ref') AND seconds BETWEEN 4 AND 45)",
		"(model IN ('seedance-2.5', 'seedance-2.5-portrait', 'seedance-2.5-flash') AND seconds BETWEEN 5 AND 30)",
		"(model IN ('wan/wan3.0-video', 'wan/wan3.0-video-prime') AND seconds BETWEEN 2 AND 30)",
	} {
		require.Contains(t, sql, part)
	}
}
