package repository

import (
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestUnifiedPaymentWebhookInboxClaimReclaimsStaleLease(t *testing.T) {
	const oldID = "11111111-2222-4333-8444-555555555555"
	for _, tc := range []struct {
		name, status  string
		sequence      int64
		fresh, sameID bool
		want          string
	}{
		{"fresh", "PROCESSING", 8, true, false, service.UnifiedWebhookClaimBusy},
		{"fresh sequence collision", "PROCESSING", 7, true, false, service.UnifiedWebhookClaimBusy},
		{"higher", "PROCESSING", 8, false, false, service.UnifiedWebhookClaimNew},
		{"same identity", "PROCESSING", 7, false, true, service.UnifiedWebhookClaimNew},
		{"same sequence missing row", "", 7, false, false, service.UnifiedWebhookClaimNew},
		{"same sequence collision", "PROCESSING", 7, false, false, service.UnifiedWebhookClaimConflict},
		{"processed", "PROCESSED", 8, false, false, service.UnifiedWebhookClaimNew},
		{"rejected", "REJECTED", 8, false, false, service.UnifiedWebhookClaimNew},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer func() { _ = db.Close() }()
			record := service.UnifiedWebhookInboxRecord{EventID: "cccccccc-dddd-4eee-8fff-000000000001", PaymentOrderID: "22222222-2222-4333-8444-555555555555",
				ProductOrderNo: "order-1", EventType: "payment.order.paid", BodySHA256: strings.Repeat("a", 64), Sequence: tc.sequence, OccurredAt: time.Now().UTC()}
			if tc.sameID {
				record.EventID = oldID
			}
			rows := func(status string) *sqlmock.Rows {
				r := sqlmock.NewRows([]string{"event_id", "payment_order_id", "product_order_no", "sequence", "event_type", "body_sha256", "status", "updated_at"})
				if status != "" {
					r.AddRow(oldID, record.PaymentOrderID, record.ProductOrderNo, 7, record.EventType, record.BodySHA256, status, time.Now())
				}
				return r
			}
			ok := sqlmock.NewResult(0, 1)
			mock.ExpectBegin()
			mock.ExpectExec("INSERT INTO unified_payment_webhook_cursor").WillReturnResult(ok)
			mock.ExpectQuery("FROM unified_payment_webhook_cursor .*FOR UPDATE").WithArgs(record.PaymentOrderID, int64(60000)).
				WillReturnRows(sqlmock.NewRows([]string{"product", "max", "active", "seq", "fresh"}).AddRow(record.ProductOrderNo, 0, oldID, 7, tc.fresh))
			if !tc.fresh && !tc.sameID {
				mock.ExpectQuery("WHERE event_id .*FOR UPDATE").WithArgs(oldID).WillReturnRows(rows(tc.status))
				if tc.status == "PROCESSING" {
					mock.ExpectExec("SET status = 'RETRYABLE_FAILED', last_error_code = 'stale_lease_reclaimed'.*status = 'PROCESSING'").
						WithArgs(oldID, record.PaymentOrderID).WillReturnResult(ok)
				}
				mock.ExpectExec("SET active_event_id = CASE").WithArgs(record.PaymentOrderID, oldID).WillReturnResult(ok)
			}
			if tc.sameID {
				mock.ExpectQuery("WHERE event_id .*FOR UPDATE").WithArgs(record.EventID).WillReturnRows(rows(tc.status))
				mock.ExpectExec("SET status = 'PROCESSING', attempts = attempts").WithArgs(record.EventID).WillReturnResult(ok)
			} else {
				mock.ExpectQuery("WHERE event_id .*FOR UPDATE").WithArgs(record.EventID).WillReturnRows(rows(""))
				status := ""
				if tc.sequence == 7 && tc.status != "" {
					status = tc.status
					if !tc.fresh && status == "PROCESSING" {
						status = "RETRYABLE_FAILED"
					}
				}
				mock.ExpectQuery("WHERE payment_order_id .*AND sequence .*FOR UPDATE").WithArgs(record.PaymentOrderID, record.Sequence).WillReturnRows(rows(status))
				if tc.want == service.UnifiedWebhookClaimNew {
					mock.ExpectQuery("INSERT INTO unified_payment_webhook_inbox").WillReturnRows(sqlmock.NewRows([]string{"event_id"}).AddRow(record.EventID))
				}
			}
			if tc.want == service.UnifiedWebhookClaimNew {
				mock.ExpectExec("UPDATE unified_payment_webhook_cursor SET active_event_id").WithArgs(record.PaymentOrderID, record.EventID, record.Sequence).WillReturnResult(ok)
			}
			mock.ExpectCommit()
			claim, err := NewUnifiedPaymentWebhookInboxStore(db).Claim(t.Context(), record, time.Minute)
			require.NoError(t, err)
			require.Equal(t, tc.want, claim)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
