package migrations

import (
	"github.com/stretchr/testify/require"
	"os"
	"strings"
	"testing"
)

func TestAffiliateAutoCreditMigration(t *testing.T) {
	b, err := os.ReadFile("fork_202701020300_affiliate_auto_credit_and_team.sql")
	require.NoError(t, err)
	sql := strings.Join(strings.Fields(string(b)), " ")
	for _, part := range []string{"source_team_id BIGINT NULL REFERENCES teams(id) ON DELETE SET NULL", "source_type VARCHAR(32) NULL", "settlement_status VARCHAR(24) NOT NULL DEFAULT 'settled'", "settled_at TIMESTAMPTZ NULL", "cancelled_amount DECIMAL(20,8) NOT NULL DEFAULT 0", "frozen_until IS NOT NULL AND settlement_status <> 'cancelled'", "COALESCE(settled_at, updated_at, created_at)", "ua.aff_quota > 0 AND u.deleted_at IS NULL", "FOR UPDATE OF u, ua", "set_config('sub2api.wallet_event_kind', 'affiliate_auto_credit', true)", "balance = balance + item.aff_quota", "SET aff_quota = 0", "'auto_credit', item.aff_quota, 'settled', NOW(), new_balance", "idx_ual_frozen_auto_settle", "idx_ual_source_team_id"} {
		require.Contains(t, sql, part)
	}
	require.Equal(t, 5, strings.Count(sql, "ADD COLUMN IF NOT EXISTS"))
	for _, bad := range []string{"DROP ", "DELETE FROM", "wallet_available_paid", "total_recharged"} {
		require.NotContains(t, sql, bad)
	}
}
