//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/stretchr/testify/require"
)

func TestShopExtAdminOrderPresentationsScopeAndFallback(t *testing.T) {
	ctx := context.Background()
	client := newPaymentConfigServiceTestClient(t)
	createInvoiceUnitRefundFenceTables(t, ctx, client)
	for _, ok := range []bool{true, false} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			payload, _ := io.ReadAll(r.Body)
			if string(payload) != `{"order_ids":[7]}` || r.URL.Path != shopExtPrefix+"/orders/fulfillment-availability" {
				w.WriteHeader(400)
				return
			}
			if !ok {
				w.WriteHeader(503)
				return
			}
			_, _ = io.WriteString(w, `{"available":{"7":true,"8":true,"9":true}}`)
		}))
		t.Cleanup(srv.Close)
		now := time.Now()
		order := &dbent.PaymentOrder{ID: 7, OrderType: payment.OrderTypeManualShop, Status: OrderStatusPaid, PaidAt: &now}
		completed := &dbent.PaymentOrder{ID: 8, OrderType: payment.OrderTypeManualShop, Status: OrderStatusPaid, PaidAt: &now, CompletedAt: &now}
		balance := &dbent.PaymentOrder{ID: 9, OrderType: payment.OrderTypeBalance, Status: OrderStatusPaid, PaidAt: &now}
		s := &PaymentService{entClient: client, shopService: NewShopService(nil, shopExtTestConfig(srv.URL, "ext"), nil, nil)}
		results, err := s.AdminOrderPresentations(ctx, []*dbent.PaymentOrder{order, completed, balance})
		require.NoError(t, err)
		require.Equal(t, ok, results[7].CanOpenShopFulfillment)
		require.False(t, results[8].CanOpenShopFulfillment)
		require.False(t, results[9].CanOpenShopFulfillment)
	}
	for _, state := range []string{"core", "frozen"} {
		now := time.Now()
		order := &dbent.PaymentOrder{ID: 7, OrderType: payment.OrderTypeManualShop, Status: OrderStatusPaid, PaidAt: &now}
		s := &PaymentService{entClient: client, shopService: NewShopService(nil, shopExtTestConfig("http://127.0.0.1:1", state), nil, nil)}
		results, err := s.AdminOrderPresentations(ctx, []*dbent.PaymentOrder{order})
		require.NoError(t, err)
		require.False(t, results[7].CanOpenShopFulfillment)
	}
}
