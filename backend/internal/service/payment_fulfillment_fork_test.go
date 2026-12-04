//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestForkManualShopExcludedFromRecoveryCandidatesAndClaims(t *testing.T) {
	ctx := t.Context()
	client := newPaymentConfigServiceTestClient(t)
	svc := &PaymentService{entClient: client}
	createPaymentFulfillmentRecoveryFenceTables(t, ctx, svc)
	old := time.Now().UTC().Add(-time.Hour)
	order := createPaymentFulfillmentSubscriptionOrder(t, ctx, client, OrderStatusPaid, old)
	order, err := client.PaymentOrder.UpdateOneID(order.ID).SetOrderType(payment.OrderTypeManualShop).SetUpdatedAt(old).Save(ctx)
	require.NoError(t, err)
	require.False(t, isPaymentFulfillmentRecoveryClaimable(order, time.Now().UTC()))
	eligible := *order
	eligible.OrderType = payment.OrderTypeBalance
	require.True(t, isPaymentFulfillmentRecoveryClaimable(&eligible, time.Now().UTC()))
	require.Equal(t, "SHOP_MANUAL_ACTION_REQUIRED", infraerrors.Reason(svc.RetryFulfillment(ctx, order.ID)))
	var sawCandidates bool
	client.PaymentOrder.Intercept(dbent.InterceptFunc(func(next dbent.Querier) dbent.Querier {
		return dbent.QuerierFunc(func(qctx context.Context, q dbent.Query) (dbent.Value, error) {
			result, err := next.Query(qctx, q)
			if orders, ok := result.([]*dbent.PaymentOrder); ok {
				sawCandidates = true
				require.Empty(t, orders, "manual shop must not be returned by the candidate SQL query")
			}
			return result, err
		})
	}))
	n, err := svc.RecoverPendingPaymentOrderFulfillments(ctx)
	require.NoError(t, err)
	require.Zero(t, n)
	require.True(t, sawCandidates)
}

func TestForkDefaultFulfillmentRegistry(t *testing.T) {
	svc := &PaymentService{}
	manual, ok := svc.forkFulfillers().Lookup(payment.OrderTypeManualShop)
	require.True(t, ok)
	require.NotNil(t, manual.OnPaidTx)
	require.NotNil(t, manual.BeforeRetry)
	require.NoError(t, manual.Fulfill(t.Context(), nil, nil))
	reset, ok := svc.forkFulfillers().Lookup(payment.OrderTypeResetCard)
	require.True(t, ok)
	require.NotNil(t, reset.Fulfill)
	require.Nil(t, reset.OnPaidTx)
	require.Nil(t, reset.BeforeRetry)
	_, ok = svc.forkFulfillers().Lookup(payment.OrderTypeBalance)
	require.False(t, ok)
	require.True(t, isSupportedPaymentOrderType(payment.OrderTypeBalance))
	require.True(t, isSupportedPaymentOrderType(payment.OrderTypeResetCard))
	require.True(t, isSupportedPaymentOrderType(payment.OrderTypeManualShop))
	require.False(t, isSupportedPaymentOrderType("unregistered"))
}
