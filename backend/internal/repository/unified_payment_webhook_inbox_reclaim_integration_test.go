//go:build integration

package repository

import (
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestUnifiedPaymentWebhookInboxPostgresStaleTakeover(t *testing.T) {
	ctx := t.Context()
	store := &unifiedPaymentWebhookInbox{db: integrationDB}
	old := unifiedInboxIntegrationRecord("ccddeeff-0000-4111-8111-111111111111", "ccddeeff-0000-4222-8222-222222222221", "sub2_stale_takeover", 7)
	cleanupUnifiedInboxIntegrationRows(t, old.PaymentOrderID)
	next := old
	next.EventID = "ccddeeff-0000-4222-8222-222222222222"
	next.Sequence++
	check := func(r service.UnifiedWebhookInboxRecord, want string) {
		t.Helper()
		claim, err := store.Claim(ctx, r, time.Minute)
		require.NoError(t, err)
		require.Equal(t, want, claim)
	}
	expire := func() {
		t.Helper()
		_, err := integrationDB.ExecContext(ctx, `UPDATE unified_payment_webhook_cursor SET active_updated_at=clock_timestamp()-interval '2 minutes' WHERE payment_order_id=$1::uuid`, old.PaymentOrderID)
		require.NoError(t, err)
	}
	check(old, service.UnifiedWebhookClaimNew)
	check(next, service.UnifiedWebhookClaimBusy)
	expire()
	check(old, service.UnifiedWebhookClaimNew)
	expire()
	check(next, service.UnifiedWebhookClaimNew)
	var status, code string
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT status,last_error_code FROM unified_payment_webhook_inbox WHERE event_id=$1::uuid`, old.EventID).Scan(&status, &code))
	require.Equal(t, "RETRYABLE_FAILED", status)
	require.Equal(t, "stale_lease_reclaimed", code)
	require.Error(t, store.MarkProcessed(ctx, old.EventID))
	require.NoError(t, store.MarkProcessed(ctx, next.EventID))
	check(old, service.UnifiedWebhookClaimDuplicate)
}
