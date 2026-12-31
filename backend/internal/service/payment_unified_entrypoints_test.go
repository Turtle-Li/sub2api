//go:build unit

package service

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/Wei-Shaw/sub2api/internal/payment/unifiedpay"
	"github.com/stretchr/testify/require"
)

func TestUnifiedPaymentCheckoutEntrypointsRejectBeforeInsert(t *testing.T) {
	ctx := t.Context()
	f := newOwnerTestOrderFixture(t)
	f.settings.values[SettingPaymentEnabled] = "true"
	f.settings.values[SettingPaymentVisibleMethodAlipayEnabled] = "false"
	delete(f.settings.values, SettingPaymentVisibleMethodAlipaySource)
	var sent atomic.Int32
	f.service.SetUnifiedPayment(testUnifiedRuntime(t, true, false, &sent), nil)
	assertNoOrder := func(err error, admin bool) {
		t.Helper()
		assertUnifiedUnavailable(t, err, admin)
		n, err := f.client.PaymentOrder.Query().Count(ctx)
		require.NoError(t, err)
		require.Zero(t, n)
		require.Zero(t, sent.Load())
	}
	req := CreateOrderRequest{UserID: f.userID, PaymentType: payment.TypeAlipay, OrderType: payment.OrderTypeBalance, Amount: 10, ReturnURL: ownerTestReturnURL}
	_, err := f.service.CreateOrder(ctx, req)
	assertNoOrder(err, false)
	_, err = f.client.ExecContext(ctx, "CREATE TABLE teams(id INTEGER PRIMARY KEY,principal_user_id INTEGER,status TEXT); CREATE TABLE team_members(team_id INTEGER,user_id INTEGER,status TEXT,role TEXT)")
	require.NoError(t, err)
	_, err = f.client.ExecContext(ctx, "INSERT INTO teams VALUES(1,$1,'active')", f.userID)
	require.NoError(t, err)
	_, err = f.client.ExecContext(ctx, "INSERT INTO team_members VALUES(1,$1,'active','owner')", f.userID)
	require.NoError(t, err)
	_, err = f.service.CreateTeamRechargeOrder(ctx, 1, f.userID, req)
	assertNoOrder(err, false)
	_, err = f.service.CreateOwnerTestOrder(ctx, f.request("owner-test-unavailable-01", 1, payment.TypeAlipay))
	assertNoOrder(err, true)
	req.OrderType = payment.OrderTypeResetCard
	req.IdempotencyKey = "reset-card-unavailable-01"
	req.SubscriptionID = 1
	f.service.subscriptionSvc = &SubscriptionService{entClient: f.client}
	_, err = f.service.CreateOrder(ctx, req)
	assertNoOrder(err, false)

	ext := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != shopExtPrefix+"/checkout/prepare" {
			t.Errorf("unexpected checkout request %s", r.URL.Path)
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"price_fen":1234,"public_product":{"id":7,"revision":2,"name":"test","summary":"test","duration_value":7,"duration_unit":"day","fulfillment_mode":"account_delivery","concurrency":3}}`)
	}))
	defer ext.Close()
	f.service.shopService = NewShopService(f.client, shopExtTestConfig(ext.URL, "ext"), nil, nil)
	_, err = f.service.CreateShopOrder(ctx, 7, 2, CreateOrderRequest{UserID: f.userID, PaymentType: payment.TypeAlipay, IdempotencyKey: "shop-checkout-unavailable-01", ShopSKU: ShopSKUSelection{ID: "week", Concurrency: 3, DurationDays: 7}, ShopDaypass: ShopDaypassCardSelection{Action: ShopDaypassNewCard}, SrcURL: ownerTestReturnURL})
	assertNoOrder(err, false)
}

func TestUnifiedMissingOrderUnavailableNeverProvesAbsence(t *testing.T) {
	ctx := t.Context()
	client := newPaymentOrderLifecycleTestClient(t)
	order := newMissingUnifiedPaymentOrder(t, client, time.Now().Add(-2*unifiedpay.MaximumClockSkew-time.Minute))
	var sent atomic.Int32
	svc := &PaymentService{entClient: client}
	g := testUnifiedRuntime(t, false, false, &sent)
	svc.SetUnifiedPayment(g, nil)
	require.Equal(t, missingUnifiedPaymentOrderRetry, svc.reconcileMissingUnifiedPaymentOrder(ctx, order))
	got, err := client.PaymentOrder.Get(ctx, order.ID)
	require.NoError(t, err)
	require.Equal(t, OrderStatusPending, got.Status)
	require.Empty(t, got.PaymentTradeNo)
	require.Zero(t, sent.Load())
	_, _, err = svc.resetCardProviderForOrder(ctx, got, CreateOrderRequest{PaymentType: got.PaymentType})
	assertUnifiedUnavailable(t, err, false)
	_, err = svc.getOrderProvider(ctx, got)
	assertUnifiedUnavailable(t, err, false)
}
