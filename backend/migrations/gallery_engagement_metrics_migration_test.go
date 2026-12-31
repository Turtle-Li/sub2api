package migrations

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGalleryEngagementMetricsMigration(t *testing.T) {
	b, err := FS.ReadFile("fork_202701010150_gallery_engagement_metrics.sql")
	require.NoError(t, err)
	sqlText := string(b)
	for _, needle := range []string{
		"ALTER TABLE gallery_items",
		"ADD COLUMN IF NOT EXISTS view_count BIGINT NOT NULL DEFAULT 0 CHECK (view_count >= 0)",
		"ADD COLUMN IF NOT EXISTS download_count BIGINT NOT NULL DEFAULT 0 CHECK (download_count >= 0)",
	} {
		require.Contains(t, sqlText, needle)
	}
}
