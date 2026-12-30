package migrations

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGallerySeedLikesMigration(t *testing.T) {
	b, err := FS.ReadFile("fork_202612301630_gallery_seed_likes.sql")
	require.NoError(t, err)
	sqlText := string(b)
	for _, needle := range []string{
		"ALTER TABLE gallery_items",
		"ADD COLUMN IF NOT EXISTS seed_like_count BIGINT NOT NULL DEFAULT 0 CHECK (seed_like_count >= 0)",
		"CREATE TABLE IF NOT EXISTS gallery_bot_like_events",
		"idempotency_key VARCHAR(128) NOT NULL UNIQUE",
		"REFERENCES gallery_items(id) ON DELETE CASCADE",
		"gallery_bot_like_events_item_idx",
		"gallery_bot_like_events_created_idx",
	} {
		require.Contains(t, sqlText, needle)
	}
}
