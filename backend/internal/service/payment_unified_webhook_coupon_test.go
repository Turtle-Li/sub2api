package service

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/ent/paymentauditlog"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/Wei-Shaw/sub2api/internal/payment/unifiedpay"
	"github.com/stretchr/testify/require"
)

func TestPaymentUnifiedWebhookReleasesCouponAtomically(t *testing.T) {
	for _, tc := range []struct{ event, remote, status, audit string }{
		{unifiedpay.EventPaymentClosed, unifiedpay.StatusClosed, OrderStatusCancelled, "UNIFIED_PAYMENT_CLOSED"},
		{unifiedpay.EventPaymentExpired, unifiedpay.StatusExpired, OrderStatusExpired, "UNIFIED_PAYMENT_EXPIRED"},
	} {
		t.Run(tc.event, func(t *testing.T) {
			ctx := context.Background()
			client := newUnifiedRefundSQLiteClient(t)
			installPaymentDiscountTestSchema(t, client)
			svc := &PaymentService{entClient: client}
			user := createPaymentDiscountCouponTestUser(t, client, "webhook")
			perUser := 1
			coupon, err := svc.SavePaymentDiscountCode(ctx, user.ID, 0, paymentDiscountCouponTestInput("SAVE2026", "fixed", "20.00", "CNY", 1, &perUser), 0)
			require.NoError(t, err)
			order, err := newDiscountIntegrationOrder(t, svc, user, coupon.Code, "a")
			require.NoError(t, err)
			event := unifiedpay.WebhookEvent{
				EventType: tc.event, Environment: unifiedpay.EnvironmentSandbox,
				OrganizationID: "org", ProductID: "product", AppID: "app",
				Resource: unifiedpay.PaymentOrderResource{
					PaymentOrderID: "11111111-2222-4333-8444-555555555555", ProductOrderNo: order.OutTradeNo,
					OrderType: order.OrderType, AmountFen: 8000, Currency: payment.DefaultPaymentCurrency,
					PaymentMethod: unifiedpay.PaymentMethodAlipay, Status: tc.remote,
				},
			}
			err = client.PaymentOrder.UpdateOneID(order.ID).SetProviderSnapshot(map[string]any{
				"schema_version": 2, "provider_key": payment.TypeUnifiedPay,
				"payment_order_id": event.Resource.PaymentOrderID, "environment": event.Environment.String(),
				"organization_id": event.OrganizationID, "product_id": event.ProductID, "app_id": event.AppID,
			}).Exec(ctx)
			require.NoError(t, err)
			verified := unifiedpay.VerifiedWebhook{Event: event}
			check := func(status, reservation string, audits int) {
				t.Helper()
				current, err := client.PaymentOrder.Get(ctx, order.ID)
				require.NoError(t, err)
				require.Equal(t, status, current.Status)
				uses, _, err := svc.ListPaymentDiscountUses(ctx, coupon.ID, 1, 20)
				require.NoError(t, err)
				require.Len(t, uses, 1)
				require.Equal(t, reservation, uses[0].Status)
				count, err := client.PaymentAuditLog.Query().Where(paymentauditlog.ActionEQ(tc.audit)).Count(ctx)
				require.NoError(t, err)
				require.Equal(t, audits, count)
			}
			// A failure after coupon release must roll back both writes.
			_, err = client.ExecContext(ctx, `CREATE TRIGGER reject_close BEFORE UPDATE OF status ON payment_orders
				BEGIN SELECT RAISE(ABORT, 'forced rollback'); END`)
			require.NoError(t, err)
			require.ErrorContains(t, svc.processUnifiedPaymentEvent(ctx, verified), "forced rollback")
			check(OrderStatusPending, "reserved", 0)
			_, err = client.ExecContext(ctx, "DROP TRIGGER reject_close")
			require.NoError(t, err)
			require.NoError(t, svc.processUnifiedPaymentEvent(ctx, verified))
			require.NoError(t, svc.processUnifiedPaymentEvent(ctx, verified))
			check(tc.status, "released", 1)
		})
	}
}
