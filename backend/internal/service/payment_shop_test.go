//go:build unit

package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/Wei-Shaw/sub2api/internal/payment/unifiedpay"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestShopCheckoutExtUsesServerPriceAndIdempotentGatewayRecovery(t *testing.T) {
	for _, lost := range []bool{false, true} {
		name := "normal"
		if lost {
			name = "lost provider response"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			f := newOwnerTestOrderFixture(t)
			var mu sync.Mutex
			var prepared, bound []string
			var lastPrepare shopExtPrepareRequest
			var lastBind shopExtBindRequest
			extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, err := io.ReadAll(r.Body)
				if err != nil || !checkShopExtTestSignature(r, raw) {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				mu.Lock()
				defer mu.Unlock()
				switch r.URL.Path {
				case shopExtPrefix + "/checkout/prepare":
					var req shopExtPrepareRequest
					if json.Unmarshal(raw, &req) != nil {
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					lastPrepare = req
					prepared = append(prepared, req.OutTradeNo)
				case shopExtPrefix + "/checkout/bind":
					var req shopExtBindRequest
					if json.Unmarshal(raw, &req) != nil {
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					lastBind = req
					if req.ProductRevision != 2 {
						w.WriteHeader(http.StatusConflict)
						_, _ = io.WriteString(w, `{"error":{"code":"IDEMPOTENCY_KEY_CONFLICT","message":"revision mismatch"}}`)
						return
					}
					bound = append(bound, req.OutTradeNo)
				default:
					w.WriteHeader(http.StatusNotFound)
					return
				}
				_, _ = io.WriteString(w, `{"price_fen":1234,"public_product":{"id":7,"revision":2,"name":"独立商城商品","summary":"buyer summary","duration_value":7,"duration_unit":"day","fulfillment_mode":"account_delivery","concurrency":3}}`)
			}))
			t.Cleanup(extSrv.Close)

			f.service.shopService = NewShopService(f.client, shopExtTestConfig(extSrv.URL, "ext"), nil, nil)
			f.settings.values[SettingPaymentEnabled] = "true"
			f.settings.values[SettingRechargeFeeRate] = "10"
			f.settings.values[SettingBalancePayDisabled] = "true"
			f.settings.values[SettingPaymentVisibleMethodAlipaySource] = VisibleMethodSourceUnifiedAlipay
			f.central.loseFirstResponse = lost

			req := CreateOrderRequest{
				UserID:         f.userID,
				PaymentType:    payment.TypeAlipay,
				IdempotencyKey: "shop-checkout-test-123456",
				ShopSKU:        ShopSKUSelection{ID: "week", Concurrency: 3, DurationDays: 7},
				ShopDaypass:    ShopDaypassCardSelection{Action: ShopDaypassNewCard},
				SrcHost:        "www.turtleligpt.com",
				SrcURL:         ownerTestReturnURL,
			}
			first, err := f.service.CreateShopOrder(ctx, 7, 2, req)
			if lost {
				require.ErrorIs(t, err, unifiedpay.ErrCreateStateUnconfirmed)
			} else {
				require.NoError(t, err)
				require.NotNil(t, first)
			}
			replayed, err := f.service.CreateShopOrder(ctx, 7, 2, req)
			require.NoError(t, err)
			require.Equal(t, 12.34, replayed.PayAmount)
			require.Zero(t, replayed.Amount)
			require.Zero(t, replayed.FeeRate)
			require.NotEmpty(t, replayed.PayURL)
			require.Equal(t, 1, f.client.PaymentOrder.Query().CountX(ctx))

			f.central.mu.Lock()
			posts := append([]string{}, f.central.posts...)
			count := len(f.central.orders)
			f.central.mu.Unlock()
			require.Equal(t, 1, count)
			for _, body := range posts {
				var command struct {
					AmountFen int64  `json:"amount_fen"`
					OrderType string `json:"order_type"`
				}
				require.NoError(t, json.Unmarshal([]byte(body), &command))
				require.Equal(t, int64(1234), command.AmountFen)
				require.Equal(t, payment.OrderTypeManualShop, command.OrderType)
			}

			o := f.client.PaymentOrder.GetX(ctx, replayed.OrderID)
			require.Zero(t, o.BonusAmount)
			require.Equal(t, payment.OrderTypeManualShop, o.OrderType)
			require.EqualValues(t, 3, o.ProductSnapshot["concurrency"])
			require.EqualValues(t, 7, o.ProductSnapshot["duration_value"])

			mu.Lock()
			require.Len(t, prepared, 1)
			require.Len(t, bound, 2)
			require.Equal(t, shopExtSKU{ID: "week", Concurrency: 3, DurationDays: 7}, lastPrepare.SKU)
			require.Equal(t, &ShopDaypassCardSelection{Action: ShopDaypassNewCard}, lastPrepare.Daypass)
			require.Equal(t, replayed.OrderID, lastBind.OrderID)
			mu.Unlock()

			// Replaying with a mismatched revision must fail with idempotency conflict.
			_, err = f.service.CreateShopOrder(ctx, 7, 3, req)
			require.ErrorIs(t, err, ErrIdempotencyKeyConflict)
			// Public CreateOrder continues to reject manual_shop.
			_, err = f.service.CreateOrder(ctx, CreateOrderRequest{UserID: f.userID, OrderType: payment.OrderTypeManualShop, Amount: 0.01})
			require.Equal(t, "INVALID_ORDER_TYPE", infraerrors.Reason(err))
		})
	}
}

func TestShopCheckoutModuleStatesAndErrorPaths(t *testing.T) {
	ctx := context.Background()
	f := newOwnerTestOrderFixture(t)
	f.settings.values[SettingPaymentEnabled] = "true"
	f.settings.values[SettingPaymentVisibleMethodAlipaySource] = VisibleMethodSourceUnifiedAlipay

	baseReq := CreateOrderRequest{
		UserID:         f.userID,
		PaymentType:    payment.TypeAlipay,
		IdempotencyKey: "shop-state-error-123456",
		SrcHost:        "www.turtleligpt.com",
		SrcURL:         ownerTestReturnURL,
	}

	// Default disabled ext_bridge / core state returns MODULE_MOVED_TO_EXT.
	f.service.shopService = NewShopService(f.client, &config.Config{}, nil, nil)
	_, err := f.service.CreateShopOrder(ctx, 1, 1, baseReq)
	require.Equal(t, http.StatusServiceUnavailable, infraerrors.Code(err))
	require.Equal(t, "MODULE_MOVED_TO_EXT", infraerrors.Reason(err))

	f.service.shopService = NewShopService(f.client, shopExtTestConfig("http://127.0.0.1:1", "core"), nil, nil)
	_, err = f.service.CreateShopOrder(ctx, 1, 1, baseReq)
	require.Equal(t, http.StatusServiceUnavailable, infraerrors.Code(err))
	require.Equal(t, "MODULE_MOVED_TO_EXT", infraerrors.Reason(err))

	// Frozen maintenance window blocks checkout cleanly.
	f.service.shopService = NewShopService(f.client, shopExtTestConfig("http://127.0.0.1:1", "frozen"), nil, nil)
	_, err = f.service.CreateShopOrder(ctx, 1, 1, baseReq)
	require.Equal(t, http.StatusServiceUnavailable, infraerrors.Code(err))
	require.Equal(t, "MAINTENANCE_WINDOW", infraerrors.Reason(err))

	// Ext mode validates payment method and preserves typed Ext prepare errors without creating an order.
	extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":{"code":"SHOP_DAYPASS_CARD_UNAVAILABLE","message":"所选卡片不可续费"}}`)
	}))
	t.Cleanup(extSrv.Close)
	f.service.shopService = NewShopService(f.client, shopExtTestConfig(extSrv.URL, "ext"), nil, nil)

	badMethod := baseReq
	badMethod.PaymentType = "stripe"
	_, err = f.service.CreateShopOrder(ctx, 1, 1, badMethod)
	require.Equal(t, "SHOP_PAYMENT_METHOD_INVALID", infraerrors.Reason(err))

	_, err = f.service.CreateShopOrder(ctx, 1, 1, baseReq)
	require.Equal(t, http.StatusBadRequest, infraerrors.Code(err))
	require.Equal(t, "SHOP_DAYPASS_CARD_UNAVAILABLE", infraerrors.Reason(err))
	require.Zero(t, f.client.PaymentOrder.Query().CountX(ctx))
}
