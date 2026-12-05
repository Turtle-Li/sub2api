package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/internalrequest"
	"github.com/stretchr/testify/require"
)

func shopExtTestConfig(origin, state string) *config.Config {
	return &config.Config{ExtBridge: config.ExtBridgeConfig{Enabled: true, TargetBaseURL: origin, BridgeServiceName: "core-bridge", BridgeSecret: strings.Repeat("b", 32), WebhookServiceName: "core-webhook", WebhookSecret: strings.Repeat("w", 32), TimeoutSec: 2, CircuitFailureThreshold: 3, CircuitOpenSec: 2, Modules: map[string]config.ExtBridgeModuleConfig{"shop": {State: state}}}}
}

func checkShopExtTestSignature(r *http.Request, body []byte) bool {
	sig := internalrequest.Signature(internalrequest.Canonical(r.Method, r.URL.RequestURI(), r.Header.Get("X-Sub2-Timestamp"), r.Header.Get("X-Sub2-Nonce"), "core-webhook", "", body), strings.Repeat("w", 32))
	return r.Header.Get("X-Sub2-Service") == "core-webhook" && r.Header.Get("X-Sub2-On-Behalf-Of") == "" && r.Header.Get("X-Sub2-Signature") == sig
}

func TestShopExtClientSignsAndPreservesTypedResponses(t *testing.T) {
	var count atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		body, err := io.ReadAll(r.Body)
		if err != nil || !checkShopExtTestSignature(r, body) {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case shopExtPrefix + "/checkout/prepare":
			var req shopExtPrepareRequest
			if r.Method != "POST" || json.Unmarshal(body, &req) != nil || req.ProductID != 12 || req.PaymentType != "alipay" || req.SKU.ID != "pro" {
				w.WriteHeader(400)
				return
			}
			_, _ = io.WriteString(w, `{"price_fen":1234,"public_product":{"id":12,"revision":3,"name":"fixture","summary":"buyer text","duration_value":1,"duration_unit":"day","fulfillment_mode":"account_delivery","concurrency":2,"payment_actions":[{"secret":"must-not-copy"}]}}`)
		case shopExtPrefix + "/checkout/bind":
			var req shopExtBindRequest
			if r.Method != "POST" || json.Unmarshal(body, &req) != nil {
				w.WriteHeader(400)
				return
			}
			code, reason := 409, "IDEMPOTENCY_KEY_CONFLICT"
			switch req.OrderID {
			case 400:
				code, reason = 400, "SHOP_DAYPASS_CARD_UNAVAILABLE"
			case 404:
				code, reason = 404, "NOT_FOUND"
			case 410:
				reason = "SHOP_REVISION_CHANGED"
			case 503:
				code, reason = 503, "SHOP_AUTOMATION_UNAVAILABLE"
			}
			w.WriteHeader(code)
			_, _ = fmt.Fprintf(w, `{"error":{"code":%q,"message":"typed fixture"}}`, reason)
		case shopExtPrefix + "/orders/notify":
			if r.Method != "POST" || string(body) != `{"order_id":7}` {
				w.WriteHeader(400)
				return
			}
			w.WriteHeader(202)
		case shopExtPrefix + "/orders/fulfillment-availability":
			if r.Method != "POST" || string(body) != `{"order_ids":[7,8]}` {
				w.WriteHeader(400)
				return
			}
			_, _ = io.WriteString(w, `{"available":{"7":true,"8":false}}`)
		case shopExtPrefix + "/orders/7/refund-review":
			if r.Method != "GET" || len(body) != 0 {
				w.WriteHeader(400)
				return
			}
			_, _ = io.WriteString(w, `{"revoke_required":false}`)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	ctx := context.Background()
	c := newShopExtClient(shopExtTestConfig(srv.URL, "ext").ExtBridge)
	sel := shopExtCheckoutSelection{ProductID: 12, ProductRevision: 3, SKU: shopExtSKU{ID: "pro"}}
	p, err := c.PrepareCheckout(ctx, shopExtPrepareRequest{sel, "alipay"})
	require.NoError(t, err)
	require.Equal(t, 12.34, p.Price)
	require.Equal(t, 2, p.Concurrency)
	for _, tc := range []struct {
		id     int64
		status int
		reason string
	}{{400, 400, "SHOP_DAYPASS_CARD_UNAVAILABLE"}, {404, 404, "NOT_FOUND"}, {409, 409, "IDEMPOTENCY_KEY_CONFLICT"}, {410, 409, "SHOP_REVISION_CHANGED"}, {503, 503, "SHOP_AUTOMATION_UNAVAILABLE"}} {
		_, err := c.BindCheckout(ctx, shopExtBindRequest{sel, tc.id})
		require.Equal(t, tc.status, infraerrors.Code(err))
		require.Equal(t, tc.reason, infraerrors.Reason(err))
	}
	require.NoError(t, c.NotifyOrderChanged(ctx, 7))
	available, err := c.FulfillmentAvailability(ctx, []int64{7, 8})
	require.NoError(t, err)
	require.Equal(t, map[int64]bool{7: true, 8: false}, available)
	revoke, err := c.RefundReview(ctx, 7)
	require.NoError(t, err)
	require.False(t, revoke)
	require.EqualValues(t, 9, count.Load())
}

func TestShopExtRefundReviewFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name, body, reason string
		code               int
	}{
		{"revoke", `{"revoke_required":true}`, "SHOP_REFUND_REVOKE_REQUIRED", 200},
		{"clear", `{"revoke_required":false}`, "SHOP_REFUND_MANUAL_ONLY", 200},
		{"missing", `{}`, "SHOP_REFUND_REVOKE_REQUIRED", 200},
		{"unavailable", `{"error":{"code":"unavailable"}}`, "SHOP_REFUND_REVOKE_REQUIRED", 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.code)
				_, _ = io.WriteString(w, tc.body)
			}))
			t.Cleanup(srv.Close)
			s := NewShopService(nil, shopExtTestConfig(srv.URL, "ext"), nil, nil)
			order := &dbent.PaymentOrder{ID: 7, OrderType: payment.OrderTypeManualShop}
			got := s.extShopManualRefundReview(context.Background(), order, time.Now())
			require.Equal(t, tc.reason, got.ReasonCode)
			if tc.name == "revoke" {
				require.Equal(t, shopRefundRevokeReason, got.Reason)
			}
			if tc.name == "missing" || tc.name == "unavailable" {
				require.Contains(t, got.Reason, "暂时无法确认")
			}
		})
	}
	for _, state := range []string{"core", "frozen"} {
		t.Run("retired_"+state+"_fails_closed", func(t *testing.T) {
			s := NewShopService(nil, shopExtTestConfig("http://127.0.0.1:1", state), nil, nil)
			order := &dbent.PaymentOrder{ID: 7, OrderType: payment.OrderTypeManualShop}
			got := s.extShopManualRefundReview(context.Background(), order, time.Now())
			require.Equal(t, "SHOP_REFUND_REVOKE_REQUIRED", got.ReasonCode)
			require.Contains(t, got.Reason, "暂时无法确认")
		})
	}
}
