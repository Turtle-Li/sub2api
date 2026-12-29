package migrations

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPublicGalleryMigration(t *testing.T) {
	b, err := FS.ReadFile("fork_202612292200_public_gallery.sql")
	require.NoError(t, err)
	for _, name := range []string{"items", "guideline_acceptances", "likes", "reports", "user_bans"} {
		require.Contains(t, string(b), "CREATE TABLE IF NOT EXISTS gallery_"+name)
	}
	for _, guard := range []string{"CREATE UNIQUE INDEX IF NOT EXISTS gallery_items_active_source_idx", "WHERE status IN ('processing', 'published', 'hidden_reported')", "PRIMARY KEY(item_id, user_id)", "UNIQUE(item_id, reporter_user_id)", "REFERENCES users(id) ON DELETE CASCADE"} {
		require.Contains(t, string(b), guard)
	}
}
