package migrations_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMediaActivityLogsMigration(t *testing.T) {
	sqlBytes, err := os.ReadFile("fork_202612171920_media_activity_logs.sql")
	require.NoError(t, err)
	sql := string(sqlBytes)

	for _, part := range []string{
		"CREATE TABLE IF NOT EXISTS media_activity_logs",
		"PARTITION BY RANGE (created_at)",
		"PRIMARY KEY (created_at, id)",
		"idx_media_activity_failures",
		"idx_media_activity_user_time",
		"idx_media_activity_open",
		"media_activity_logs_default",
		"CREATE TABLE IF NOT EXISTS media_activity_hourly",
	} {
		require.Contains(t, sql, part)
	}
}

func TestRebuildMediaActivityHourlyMigration(t *testing.T) {
	sqlBytes, err := os.ReadFile("fork_202612201245_rebuild_media_activity_hourly.sql")
	require.NoError(t, err)
	sql := string(sqlBytes)

	for _, part := range []string{
		"DELETE FROM media_activity_hourly",
		"INSERT INTO media_activity_hourly",
		"date_trunc('hour', created_at AT TIME ZONE 'UTC') AT TIME ZONE 'UTC'",
		"WHERE status NOT IN (1, 4)",
		"ON CONFLICT (bucket_hour, source, operation, status, error_code) DO UPDATE SET",
		"request_count   = EXCLUDED.request_count",
	} {
		require.Contains(t, sql, part)
	}
}
