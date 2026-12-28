package migrations

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWalletHoldComponentsMigration(t *testing.T) {
	raw, err := FS.ReadFile("fork_202612281400_wallet_hold_components.sql")
	require.NoError(t, err)
	sql := string(raw)
	for _, clause := range []string{
		"REFERENCES users(id) ON DELETE RESTRICT",
		"UNIQUE (hold_scope, hold_key)", "ON wallet_hold_components (user_id, state, id)",
		"paid_amount + unpaid_amount = total_amount",
		"VALUES (TRUE, FALSE) ON CONFLICT (singleton) DO NOTHING",
		"explicit_version := NEW.wallet_component_version IS DISTINCT FROM OLD.wallet_component_version",
		"IF NOT (explicit_version OR explicit_available OR explicit_frozen) THEN",
		"BEFORE UPDATE OF balance, frozen_balance, wallet_available_paid, wallet_frozen_paid, wallet_component_version",
		"NEW.wallet_component_version := OLD.wallet_component_version + 1",
		"OR NEW.wallet_frozen_paid > new_frozen_total",
	} {
		require.Contains(t, sql, clause)
	}
	for _, part := range []string{"total", "paid", "unpaid", "bonus"} {
		require.Contains(t, sql, "captured_"+part+" + released_"+part+" = "+part+"_amount")
		require.Contains(t, sql, "captured_"+part+" = 0")
		require.Contains(t, sql, "released_"+part+" = 0")
	}
	require.NotContains(t, sql, "SET LOCAL")
}
