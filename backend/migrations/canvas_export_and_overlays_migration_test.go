package migrations

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCanvasExportAndOverlaysMigration(t *testing.T) {
	raw, err := FS.ReadFile("fork_202612100110_canvas_export_and_overlays.sql")
	require.NoError(t, err)
	sql := string(raw)

	require.Contains(t, sql, "CREATE TABLE IF NOT EXISTS canvas_overlay_assets")
	require.Contains(t, sql, "CREATE TABLE IF NOT EXISTS canvas_export_jobs")
	require.Contains(t, sql, "REFERENCES users(id) ON DELETE CASCADE")
	require.Contains(t, sql, "REFERENCES creative_canvases(id) ON DELETE CASCADE")
	require.Contains(t, sql, "'queued', 'running', 'completed', 'failed', 'canceled'")
	require.Contains(t, sql, "idx_canvas_export_jobs_user_active")
	require.Contains(t, sql, "idx_canvas_export_jobs_expires_at")
}
