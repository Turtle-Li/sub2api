package migrations

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGalleryAsyncPublishMigration(t *testing.T) {
	b, err := FS.ReadFile("fork_202612311730_gallery_async_publish.sql")
	require.NoError(t, err)
	sql := string(b)
	for _, needle := range []string{
		"gallery_items_status_check",
		"'processing','published','failed','hidden_reported','withdrawn','removed'",
		"publish_attempts INT NOT NULL DEFAULT 0",
		"publish_max_attempts INT NOT NULL DEFAULT 5",
		"publish_next_attempt_at TIMESTAMPTZ",
		"publish_lease_until TIMESTAMPTZ",
		"publish_last_error TEXT NOT NULL DEFAULT ''",
		"publish_completed_at TIMESTAMPTZ",
		"gallery_items_processing_due_idx",
		"WHERE status = 'processing'",
		"ALTER TABLE video_studio_jobs",
		"prompt_summary TEXT NOT NULL DEFAULT ''",
	} {
		require.Contains(t, sql, needle)
	}
}
