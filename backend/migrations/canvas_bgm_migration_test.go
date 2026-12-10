package migrations

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCanvasBGMEmbeddedMigration(t *testing.T) {
	sql, err := FS.ReadFile("fork_202612110030_canvas_bgm_spare_pool.sql")
	require.NoError(t, err)
	for _, part := range []string{"CREATE TABLE IF NOT EXISTS canvas_bgm_spare_pool", "idx_canvas_bgm_spare_pool_claim ON canvas_bgm_spare_pool (preset_tag, status, created_at)", "energy_curve_json JSONB NOT NULL DEFAULT '[]'::jsonb", "CREATE TABLE IF NOT EXISTS canvas_bgm_jobs", "UNIQUE (user_id, request_id)", "actual_amount <= hold_amount", "poll_token UUID"} {
		require.Contains(t, string(sql), part)
	}
}
