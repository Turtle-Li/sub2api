package migrations

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestUsageLogsIndexTrimMigration(t *testing.T) {
	content, err := FS.ReadFile("fork_202612281330_trim_usage_logs_indexes_notx.sql")
	require.NoError(t, err)
	sql := strings.TrimSpace(string(content))
	for _, forbidden := range []string{"BEGIN", "COMMIT", "ROLLBACK"} {
		require.NotContains(t, strings.ToUpper(sql), forbidden)
	}
	require.NotContains(t, sql, "idx_usage_logs_effective_upstream_model_created")
	require.NotContains(t, sql, "idx_usage_logs_subscription_id")

	var want []string
	for _, name := range []string{
		"idx_usage_logs_created_model_upstream_model",
		"idx_usage_logs_sub_created",
		"idx_usage_logs_api_key_created_at",
		"idx_usage_logs_model",
		"idx_usage_logs_ip_address",
		"idx_usage_logs_billing_type",
	} {
		want = append(want, "DROP INDEX CONCURRENTLY IF EXISTS "+name+";")
	}
	require.Equal(t, want, strings.Split(sql, "\n"))
}
