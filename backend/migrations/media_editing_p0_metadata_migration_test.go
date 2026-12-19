package migrations

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMediaEditingP0MetadataEmbeddedMigration(t *testing.T) {
	sql, err := FS.ReadFile("fork_202612191800_media_editing_p0_metadata.sql")
	require.NoError(t, err)
	for _, part := range []string{
		"ALTER TABLE video_studio_jobs",
		"ADD COLUMN IF NOT EXISTS media_sha256 TEXT",
		"ADD COLUMN IF NOT EXISTS media_probe JSONB",
		"ALTER TABLE canvas_bgm_spare_pool",
		"ADD COLUMN IF NOT EXISTS media_metadata JSONB",
	} {
		require.Contains(t, string(sql), part)
	}
}
