package routes

import (
	"github.com/stretchr/testify/require"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestArchitectureGuardAffiliateWalletAndRefundBoundary(t *testing.T) {
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(architectureGuardRepoRoot(t), "backend", name))
		require.NoError(t, err)
		return strings.Join(strings.Fields(string(data)), " ")
	}
	for _, file := range []string{"internal/repository/affiliate_credit.go", "internal/repository/affiliate_settlement.go", "migrations/fork_202701020300_affiliate_auto_credit_and_team.sql"} {
		source := read(file)
		require.NotContains(t, source, "total_recharged")
		require.NotContains(t, source, "wallet_available_paid")
		if !strings.Contains(file, "settlement") {
			require.Contains(t, source, "affiliate_auto_credit")
		}
	}
	sql := read("internal/repository/affiliate_settlement.go")
	for _, guard := range []string{"FOR UPDATE OF p SKIP LOCKED", "FOR UPDATE OF a SKIP LOCKED", "REFUND_REQUESTED", "REFUND_PENDING", "REFUNDING", "OrderStatusRefunded", "settlement_status='frozen'", "cancelled_amount=cancelled_amount+"} {
		require.Contains(t, sql, guard)
	}
	require.Contains(t, read("internal/service/payment_refund.go"), "ClawbackFrozenRebateForOrderTx")
	require.Contains(t, read("internal/repository/finance_ledger.go"), "SUM(GREATEST(a.amount - COALESCE(a.cancelled_amount, 0), 0))")
	require.Contains(t, read("cmd/server/wire_gen.go"), "ProvideAffiliateSettlementService")
	require.Contains(t, read("internal/service/affiliate_settlement_service.go"), "runtimegate.SharedWorkAllowed()")
}
