package migrations_test

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTeamCLIMediaAttributionBackfillMigration(t *testing.T) {
	b, err := os.ReadFile("fork_202612242340_backfill_cli_team_media_attributions.sql")
	require.NoError(t, err)
	sql := strings.Join(strings.Fields(string(b)), " ")
	for _, part := range []string{
		"DO $$", "to_regclass('public.team_wallet_ledger') IS NOT NULL", "to_regclass('public.team_usage_attributions') IS NOT NULL",
		"FROM team_wallet_ledger twl WHERE twl.entry_type = 'usage_debit' AND twl.amount < 0 AND twl.ref_id <> ''",
		"twl.ref_type IN ('cli_batch_image', 'cli_video', 'cli_bgm', 'cli_tts_reconcile', 'cli_voice_reconcile')",
		"octet_length(twl.ref_type || ':' || twl.ref_id) <= 128 THEN twl.ref_type || ':' || twl.ref_id",
		"left(twl.ref_type, 32) || ':' || encode(sha256((twl.ref_type || ':' || twl.ref_id)::bytea), 'hex')",
		"INSERT INTO team_usage_attributions ( team_id, request_id, api_key_id, member_user_id, billing_mode, debited_amount, actual_cost, total_cost, billable_amount, wallet_debited, created_at",
		"0, twl.actor_user_id", "ABS(twl.amount), ABS(twl.amount), ABS(twl.amount), ABS(twl.amount), ABS(twl.amount), twl.created_at",
		"ON CONFLICT (request_id, api_key_id) DO NOTHING", "to_regclass('public.batch_image_jobs')", "j.studio_group_id", "j.entry_group_id", "j.success_count", "j.provider",
		"'cc_video_jobs'", "'goodput_video_jobs'", "'workbuddy_video_jobs'", "'muse_studio_video_jobs'", "'hiapi_video_jobs'", "'digital_human_video_jobs'",
		"to_regclass('public.' || video_table)", "round(j.reference_amount * j.billed_seconds / j.seconds, 8)",
		"to_regclass('public.canvas_bgm_jobs')", "to_regclass('public.canvas_audio_assets')", "s.id = j.asset_id", "g.platform",
	} {
		require.Contains(t, sql, part)
	}
	for ref, mode := range map[string]string{"cli_batch_image": "image", "cli_video": "video", "cli_bgm": "bgm", "cli_tts_reconcile": "tts", "cli_voice_reconcile": "voice_enrollment"} {
		require.Contains(t, sql, "WHEN '"+ref+"' THEN '"+mode+"'")
	}
	require.NotContains(t, sql, "cli_gateway")
	require.NotContains(t, strings.ToLower(sql), "digest(")
	for _, match := range regexp.MustCompile(`(?i)\b(?:update|insert into|delete from|truncate|alter table|drop table)\s+([\w.]+)`).FindAllStringSubmatch(sql, -1) {
		require.Equal(t, "team_usage_attributions", match[1])
	}
	for _, update := range strings.Split(sql, "UPDATE team_usage_attributions")[1:] {
		require.Contains(t, strings.SplitN(update, ";", 2)[0], "a.api_key_id = 0")
	}
}
