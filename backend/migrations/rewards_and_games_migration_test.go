package migrations

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRewardsAndGamesMigration(t *testing.T) {
	raw, err := FS.ReadFile("301_rewards_and_games.sql")
	require.NoError(t, err)
	sql := string(raw)
	for _, fragment := range []string{
		"SET LOCAL lock_timeout = '5s';",
		"ALTER TABLE users ADD COLUMN IF NOT EXISTS bonus_balance NUMERIC(20,8) NOT NULL DEFAULT 0;",
		"CHECK (bonus_balance >= 0) NOT VALID;",
		"UNIQUE(user_id, bucket_key)", "CHECK (granted_amount = consumed_amount + expired_amount + revoked_amount + reserved_amount + remaining_amount)",
		"ALTER TABLE usage_logs ADD COLUMN IF NOT EXISTS bonus_cost NUMERIC(20,8) NOT NULL DEFAULT 0;",
		"CHECK (bonus_cost >= 0) NOT VALID;",
		"usage_bonus_receipts_created_at_idx",
		"(user_id, expires_at, id) WHERE status = 'active'", "(expires_at) WHERE status = 'active'",
		"(user_id, source_type, source_ref) WHERE event_type = 'grant'", "UNIQUE(user_id, checkin_date)",
		"(user_id, activity_date) WHERE activity_type = 'minigame_claim'", "ON CONFLICT (id) DO NOTHING",
	} {
		require.Contains(t, sql, fragment)
	}
	for _, table := range []string{"bonus_balance_buckets", "bonus_credit_ledger", "reward_system_configs", "user_checkin_records", "user_reward_wallets", "user_farm_plots", "user_minigame_records", "reward_activity_logs", "reward_daily_budgets", "reward_checkin_networks", "batch_image_bonus_funding", "usage_bonus_receipts"} {
		require.Contains(t, sql, "CREATE TABLE "+table+" (")
	}
	seed := strings.Split(sql, "$seed$")
	require.Len(t, seed, 3)
	require.True(t, json.Valid([]byte(seed[1])))
	// Fingerprint the verbatim default configuration approved by the contract.
	require.Equal(t, "c625c28f289a049f35198bb2fbd09e4bb0bd4be52f57c21b819d2cfaa1ef5feb", fmt.Sprintf("%x", sha256.Sum256([]byte(strings.TrimSpace(seed[1])))))
}
