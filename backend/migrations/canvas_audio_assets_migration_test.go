package migrations

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCanvasAudioAssetsMigration(t *testing.T) {
	raw, err := FS.ReadFile("fork_202612100030_canvas_audio_assets.sql")
	require.NoError(t, err)
	sql := string(raw)

	require.Contains(t, sql, "CREATE TABLE IF NOT EXISTS canvas_audio_assets")
	require.Contains(t, sql, "REFERENCES users(id) ON DELETE CASCADE")
	require.Contains(t, sql, "REFERENCES creative_canvases(id) ON DELETE SET NULL")
	require.Contains(t, sql, "'tts', 'bgm', 'sfx', 'upload'")
	require.Contains(t, sql, "'tts_generated', 'preset_library', 'user_upload', 'ai_bgm_generated'")
	require.Contains(t, sql, "idx_canvas_audio_assets_user_billing_req_unique")
	require.Contains(t, sql, "idx_canvas_audio_assets_user_board_created")
}
