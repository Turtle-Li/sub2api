package migrations_test

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDigitalHumanActivityObservabilityMigration(t *testing.T) {
	b, err := os.ReadFile("fork_202612250010_digital_human_activity_observability.sql")
	require.NoError(t, err)
	sql := strings.Join(strings.Fields(string(b)), " ")
	require.Equal(t, 9, strings.Count(sql, "ADD COLUMN IF NOT EXISTS"))
	for _, s := range []string{
		"ALTER TABLE digital_human_video_jobs", "ALTER TABLE digital_human_video_segments",
		"fallback_trace JSONB NOT NULL DEFAULT '[]'::jsonb",
		"to_regclass('public.media_activity_logs') IS NOT NULL", "to_regclass('public.media_activity_hourly') IS NOT NULL",
		"SET operation = 7 WHERE operation = 2 AND lower(model) LIKE 'dh-%' AND source = affected.source",
		"SELECT DISTINCT date_trunc('hour', created_at AT TIME ZONE 'UTC') AT TIME ZONE 'UTC' AS bucket_hour, source",
		"DELETE FROM media_activity_hourly WHERE bucket_hour = affected.bucket_hour AND source = affected.source AND operation IN (2, 7)",
		"created_at >= affected.bucket_hour AND created_at < affected.bucket_hour + INTERVAL '1 hour'",
		"source = affected.source AND operation IN (2, 7) AND status NOT IN (1, 4)",
		"SUM(repeat_count), COALESCE(SUM(charged_amount), 0), SUM(GREATEST(duration_ms, 0))",
		"GROUP BY source, operation, status, error_code",
	} {
		require.Contains(t, sql, s)
	}
	require.NotContains(t, sql, "UPDATE digital_human_video_jobs")
}
