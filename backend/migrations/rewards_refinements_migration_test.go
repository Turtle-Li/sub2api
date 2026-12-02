package migrations

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRewardsRefinementsMigration(t *testing.T) {
	raw, err := FS.ReadFile("304_rewards_refinements.sql")
	require.NoError(t, err)
	sql := string(raw)
	for _, fragment := range []string{
		"SET LOCAL lock_timeout = '5s';",
		"ADD COLUMN IF NOT EXISTS bonus_extra_items JSONB NOT NULL DEFAULT '[]'::jsonb;",
		"CREATE INDEX IF NOT EXISTS bonus_credit_ledger_created_bucket_idx",
		"'{anti_abuse,require_captcha}'",
		"'{bonus_policy,ledger_retention_days}'",
		"'{checkin,min_credit}'",
		"'{checkin,max_credit}'",
		"'{checkin,daily_bonus_mode}'",
		"'{checkin,daily_bonus_items}'",
		"'{lottery,prizes}'",
		"'{cards,card_assets_base_url}'",
		"'{cards,sources,api_usage}'",
		"'{cards,sources,farm_harvest}'",
		"'{cards,sources,checkin}'",
		"'{cards,sources,lottery,chance}'",
		"'{cards,sources,minigame,chance}'",
		"UPDATE membership_tiers",
	} {
		require.Contains(t, sql, fragment)
	}
}
