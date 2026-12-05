//go:build integration && unit

package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/shopfulfillment"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/stretchr/testify/require"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
)

type extShopMailFixture struct{ recipients []string }

func (m *extShopMailFixture) SendEmail(_ context.Context, to, _, _ string) error {
	m.recipients = append(m.recipients, to)
	return nil
}

type extShopFeishuFixture struct{ messages []string }

func (m *extShopFeishuFixture) SendText(_ context.Context, msg string) error {
	m.messages = append(m.messages, msg)
	return nil
}

func TestShopExtPostgresCheckoutReplayPaidHooksAndSenders(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	container, err := tcpostgres.Run(ctx, "postgres:18-alpine", tcpostgres.WithDatabase("shop_ext_service"), tcpostgres.WithUsername("postgres"), tcpostgres.WithPassword("postgres"), tcpostgres.BasicWaitStrategies())
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Terminate(context.Background()) })
	dsn, err := container.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	t.Cleanup(func() { _ = client.Close() })
	var version int
	require.NoError(t, db.QueryRowContext(ctx, "SHOW server_version_num").Scan(&version))
	require.Equal(t, 18, version/10000)
	require.NoError(t, client.Schema.Create(ctx))
	// Apply the actual idempotency-record migration to this isolated Ent fixture.
	raw, err := migrations.FS.ReadFile("057_add_idempotency_records.sql")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, string(raw))
	require.NoError(t, err)
	user := createPaymentInvoicePostgresUser(t, ctx, client)
	settings := &paymentConfigSettingRepoStub{values: map[string]string{
		SettingPaymentEnabled: "true", SettingOrderTimeoutMinutes: "15", SettingMaxPendingOrders: "10",
		SettingPaymentVisibleMethodAlipaySource: VisibleMethodSourceUnifiedAlipay,
	}}
	cfgService := &PaymentConfigService{entClient: client, settingRepo: settings}
	central := newOwnerTestCentralHarness(t)
	svc := NewPaymentService(client, payment.NewRegistry(), nil, nil, nil, cfgService, &ownerTestOrderUserRepo{client: client}, nil, nil)
	svc.SetUnifiedPayment(central.gateway(t), nil)
	var mu sync.Mutex
	var calls []string
	var notifyIDs = make(chan int64, 4)
	bindFailed := 0
	var boundID int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil || !checkShopExtTestSignature(r, raw) {
			w.WriteHeader(401)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case shopExtPrefix + "/checkout/prepare":
			calls = append(calls, "prepare")
			var req shopExtPrepareRequest
			if json.Unmarshal(raw, &req) != nil || req.UserID != user.ID || req.ProductID != 71 || req.PaymentType != "alipay" || req.ProductRevision != 3 || client.PaymentOrder.Query().CountX(r.Context()) != 0 {
				w.WriteHeader(400)
				return
			}
		case shopExtPrefix + "/checkout/bind":
			calls = append(calls, "bind")
			var req shopExtBindRequest
			if json.Unmarshal(raw, &req) != nil || client.PaymentOrder.Query().CountX(r.Context()) != 1 || client.ShopFulfillment.Query().CountX(r.Context()) != 0 {
				w.WriteHeader(400)
				return
			}
			order, err := client.PaymentOrder.Get(r.Context(), req.OrderID)
			if err != nil || order.OutTradeNo != req.OutTradeNo || req.UserID != order.UserID {
				w.WriteHeader(400)
				return
			}
			if req.ProductRevision != 3 {
				w.WriteHeader(409)
				_, _ = io.WriteString(w, `{"error":{"code":"IDEMPOTENCY_KEY_CONFLICT","message":"fixture collision"}}`)
				return
			}
			if bindFailed < 2 {
				bindFailed++
				w.WriteHeader(503)
				_, _ = io.WriteString(w, `{"error":{"code":"SHOP_AUTOMATION_UNAVAILABLE","message":"fixture bind loss"}}`)
				return
			}
			boundID = order.ID
		case shopExtPrefix + "/orders/notify":
			var payload struct {
				OrderID int64 `json:"order_id"`
			}
			if json.Unmarshal(raw, &payload) != nil {
				w.WriteHeader(400)
				return
			}
			notifyIDs <- payload.OrderID
			w.WriteHeader(202)
			return
		default:
			w.WriteHeader(404)
			return
		}
		_, _ = io.WriteString(w, `{"price_fen":1234,"public_product":{"id":71,"revision":3,"name":"frozen product","summary":"public summary","duration_value":7,"duration_unit":"day","fulfillment_mode":"account_delivery","concurrency":2,"payment_actions":[{"integration":"private-must-not-copy"}]}}`)
	}))
	t.Cleanup(srv.Close)
	remote := NewShopService(client, nil, shopExtTestConfig(srv.URL, "ext"), nil, nil)
	svc.shopService = remote
	require.Error(t, remote.ready(), "ext must not require Core shop encryption")
	input := CreateOrderRequest{UserID: user.ID, PaymentType: payment.TypeAlipay, IdempotencyKey: "pg18-ext-checkout", SrcHost: "www.turtleligpt.com", SrcURL: ownerTestReturnURL}
	_, err = svc.CreateShopOrder(ctx, 71, 3, input)
	require.Equal(t, 503, infraerrors.Code(err), "%v", err)
	_, _, remoteOrders := central.postSnapshot()
	require.Zero(t, remoteOrders, "provider must not run before binding")
	require.Equal(t, 1, client.PaymentOrder.Query().CountX(ctx))
	require.Zero(t, client.ShopFulfillment.Query().CountX(ctx))
	result, err := svc.CreateShopOrder(ctx, 71, 3, input)
	require.NoError(t, err)
	require.Equal(t, 12.34, result.PayAmount)
	require.NotEmpty(t, result.PayURL)
	again, err := svc.CreateShopOrder(ctx, 71, 3, input)
	require.NoError(t, err)
	require.Equal(t, result.OrderID, again.OrderID)
	_, err = svc.CreateShopOrder(ctx, 71, 4, input)
	require.ErrorIs(t, err, ErrIdempotencyKeyConflict)
	mu.Lock()
	require.Equal(t, []string{"prepare", "bind", "bind", "bind", "bind", "bind"}, calls)
	require.Equal(t, result.OrderID, boundID)
	mu.Unlock()
	_, _, remoteOrders = central.postSnapshot()
	require.Equal(t, 1, remoteOrders)
	stored := client.PaymentOrder.GetX(ctx, result.OrderID)
	want := map[string]any{"schema_version": float64(1), "kind": payment.OrderTypeManualShop, "name": "frozen product", "description": "public summary", "product_id": float64(71), "price": 12.34, "pay_amount": 12.34, "currency": "CNY", "credited_amount": float64(0), "duration_value": float64(7), "duration_unit": "day", "fulfillment_mode": ShopAccountDelivery, "concurrency": float64(2), "base_price": float64(6)}
	require.Equal(t, want, stored.ProductSnapshot)

	core := NewShopService(client, shopPGCipher{}, &config.Config{Totp: config.TotpConfig{EncryptionKeyConfigured: true}}, nil, nil)
	product, err := core.SaveProduct(ctx, 0, ShopProduct{Name: "still in Core", Price: 1, Enabled: true, FulfillmentMode: ShopAccountDelivery})
	require.NoError(t, err)
	makePaid := func(name string, withFulfillment bool) *dbent.PaymentOrder {
		o := createPaymentInvoicePostgresOrder(t, ctx, client, user, name)
		o = client.PaymentOrder.UpdateOne(o).SetOrderType(payment.OrderTypeManualShop).SetStatus(OrderStatusPaid).ClearCompletedAt().SaveX(ctx)
		if withFulfillment {
			require.NoError(t, createShopFulfillmentTx(ctx, client, o, *product))
		}
		return o
	}
	for _, tc := range []struct {
		name     string
		local    bool
		expected string
	}{{"core", true, ShopQueued}, {"frozen", true, ShopQueued}, {"frozen", false, ""}, {"ext", true, ShopWaitingPayment}, {"ext", false, ""}} {
		t.Run(fmt.Sprintf("OnPaidTx_%s_local_%t", tc.name, tc.local), func(t *testing.T) {
			o := makePaid(tc.name, tc.local)
			shop := NewShopService(client, nil, shopExtTestConfig(srv.URL, tc.name), nil, nil)
			paySvc := &PaymentService{entClient: client, shopService: shop}
			tx, err := client.Tx(ctx)
			require.NoError(t, err)
			require.NoError(t, paySvc.runForkOnPaidTx(ctx, tx.Client(), o))
			require.NoError(t, tx.Commit())
			f, err := client.ShopFulfillment.Query().Where(shopfulfillment.OrderIDEQ(o.ID)).Only(ctx)
			if tc.local {
				require.NoError(t, err)
				require.Equal(t, tc.expected, f.Status)
			} else {
				require.True(t, dbent.IsNotFound(err))
			}
			if tc.name == "ext" && !tc.local {
				fulfiller, ok := paySvc.forkFulfillers().Lookup(o.OrderType)
				require.True(t, ok)
				notifyCtx, cancel := context.WithCancel(ctx)
				cancel()
				require.NoError(t, fulfiller.Fulfill(notifyCtx, o, nil))
				select {
				case id := <-notifyIDs:
					require.Equal(t, o.ID, id)
				case <-time.After(3 * time.Second):
					t.Fatal("missing post-commit notification")
				}
			}
		})
	}
	mail, feishu := &extShopMailFixture{}, &extShopFeishuFixture{}
	remote.email, remote.feishu = mail, feishu
	email := ExtShopEmailRequest{OrderID: stored.ID, IdempotencyKey: "email-1", Subject: "Shop notification", HTMLBody: "<p>test</p>"}
	msg := ExtShopFeishuRequest{OrderID: stored.ID, IdempotencyKey: "feishu-1", Message: "test manual shop order"}
	for range 2 {
		receipt, err := remote.SendExtShopEmail(ctx, "sub2-ext", email)
		require.NoError(t, err)
		require.True(t, receipt.Sent)
		sent, err := remote.SendExtShopFeishu(ctx, "sub2-ext", msg)
		require.NoError(t, err)
		require.True(t, sent.Sent)
	}
	require.Equal(t, []string{stored.UserEmail}, mail.recipients)
	require.Equal(t, []string{msg.Message}, feishu.messages)
	email.Subject = "different"
	_, err = remote.SendExtShopEmail(ctx, "sub2-ext", email)
	require.ErrorIs(t, err, ErrIdempotencyKeyConflict)
}
