package migrations

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCCVideoResolutionMigration(t *testing.T) {
	data, err := FS.ReadFile("fork_202612211800_cc_video_jobs_drop_legacy_resolution_check.sql")
	require.NoError(t, err)
	ddl := strings.Join(strings.Fields(string(data)), " ")
	require.Contains(t, ddl, "ALTER TABLE cc_video_jobs DROP CONSTRAINT IF EXISTS cc_video_jobs_resolution_check,")
	require.Contains(t, ddl, "DROP CONSTRAINT IF EXISTS cc_video_jobs_resolution_model_check,")
	require.Contains(t, ddl, "ADD CONSTRAINT cc_video_jobs_resolution_model_check CHECK (currency = 'CNY' AND resolution IN ('480p', '720p', '1080p', '4k'))")
}
