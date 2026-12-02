package migrations

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRewardsEconomyRebalanceMigration(t *testing.T) {
	raw, err := FS.ReadFile("305_rewards_economy_rebalance.sql")
	require.NoError(t, err)
	sql := string(raw)
	for _, fragment := range []string{
		"SET LOCAL lock_timeout = '5s';",
		"UPDATE reward_system_configs",
		"'{anti_abuse,max_active_bonus_balance}'",
		"'8.0'::jsonb",
		"'{checkin,min_credit}'",
		"'0.2'::jsonb",
		"'{checkin,max_credit}'",
		"'0.5'::jsonb",
		"'{checkin,fixed_credit}'",
		"'0.35'::jsonb",
		"'{checkin,streak_bonus_credit}'",
		"'0.4'::jsonb",
		"'{checkin,level_multipliers_bps}'",
		"'[10000,10500,11000,11800,12800,13800,15000]'::jsonb",
		"'{lottery,prizes}'",
		`"amount":1.50,"weight":2`,
		"'{farm,exchange_items}'",
		`"id":"ex_credit_020","name":"$0.20 限时算力额度","target_type":"bonus_credit","cost_coins":400,"reward_amount":0.20,"weekly_limit":2`,
		`"id":"ex_lottery_ticket","name":"盲盒抽奖券 ×1","target_type":"lottery_ticket","cost_coins":420,"reward_amount":1,"weekly_limit":1`,
		"revision = revision + 1",
		"WHERE id = 1;",
	} {
		require.Contains(t, sql, fragment)
	}
}
