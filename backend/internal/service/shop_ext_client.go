package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/internalrequest"
	"github.com/shopspring/decimal"
)

const shopExtPrefix = "/ext-internal/v1/shop"

var errShopExtUnavailable = infraerrors.ServiceUnavailable("SHOP_EXT_UNAVAILABLE", "商城服务暂时不可用，请稍后重试")

type shopExtClient struct {
	cfg    config.ExtBridgeConfig
	origin *url.URL
	http   *http.Client
}

func newShopExtClient(cfg config.ExtBridgeConfig) *shopExtClient {
	origin, _ := cfg.TargetOrigin()
	transport := &http.Transport{}
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		transport = base.Clone()
	}
	transport.Proxy = nil
	return &shopExtClient{cfg: cfg, origin: origin, http: &http.Client{
		Transport: transport, Timeout: time.Duration(cfg.TimeoutSec) * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

type shopExtSKU struct {
	ID           string `json:"id,omitempty"`
	Concurrency  int    `json:"concurrency,omitempty"`
	DurationDays int    `json:"duration_days,omitempty"`
}

type shopExtCheckoutSelection struct {
	OutTradeNo      string                    `json:"out_trade_no"`
	UserID          int64                     `json:"user_id"`
	ProductID       int64                     `json:"product_id"`
	ProductRevision int                       `json:"product_revision"`
	SKU             shopExtSKU                `json:"sku"`
	Daypass         *ShopDaypassCardSelection `json:"daypass,omitempty"`
}

type shopExtPrepareRequest struct {
	shopExtCheckoutSelection
	PaymentType string `json:"payment_type"`
}

type shopExtBindRequest struct {
	shopExtCheckoutSelection
	OrderID int64 `json:"order_id"`
}

// A deliberately narrow allowlist; no automation configuration or customer
// input can make it into Core's payment snapshot from a checkout response.
type shopExtPublicProduct struct {
	ID              int64  `json:"id"`
	Revision        int    `json:"revision"`
	Name            string `json:"name"`
	Summary         string `json:"summary"`
	DurationValue   int    `json:"duration_value"`
	DurationUnit    string `json:"duration_unit"`
	FulfillmentMode string `json:"fulfillment_mode"`
	Concurrency     int    `json:"concurrency,omitempty"`
}

type shopExtCheckoutResponse struct {
	PriceFen      int64                `json:"price_fen"`
	PublicProduct shopExtPublicProduct `json:"public_product"`
}

func (r shopExtCheckoutResponse) product(sel shopExtCheckoutSelection) (*ShopProduct, error) {
	p := r.PublicProduct
	price := decimal.New(r.PriceFen, -2).InexactFloat64()
	if p.ID != sel.ProductID || p.Revision != sel.ProductRevision || r.PriceFen <= 0 || !decimal.NewFromFloat(price).Equal(decimal.New(r.PriceFen, -2)) ||
		(p.FulfillmentMode != ShopSessionTopup && p.FulfillmentMode != ShopAccountDelivery) || p.Name == "" || p.Concurrency < 0 {
		return nil, errShopExtUnavailable
	}
	return &ShopProduct{ID: p.ID, Revision: p.Revision, Name: p.Name, Summary: p.Summary, Price: price, Enabled: true,
		Currency: "CNY", DurationValue: p.DurationValue, DurationUnit: p.DurationUnit, FulfillmentMode: p.FulfillmentMode, Concurrency: p.Concurrency}, nil
}

func (c *shopExtClient) PrepareCheckout(ctx context.Context, req shopExtPrepareRequest) (*ShopProduct, error) {
	var out shopExtCheckoutResponse
	if err := c.call(ctx, http.MethodPost, "/checkout/prepare", req, &out); err != nil {
		return nil, err
	}
	return out.product(req.shopExtCheckoutSelection)
}

func (c *shopExtClient) BindCheckout(ctx context.Context, req shopExtBindRequest) (*ShopProduct, error) {
	var out shopExtCheckoutResponse
	if err := c.call(ctx, http.MethodPost, "/checkout/bind", req, &out); err != nil {
		return nil, err
	}
	return out.product(req.shopExtCheckoutSelection)
}

func (c *shopExtClient) NotifyOrderChanged(ctx context.Context, orderID int64) error {
	return c.call(ctx, http.MethodPost, "/orders/notify", struct {
		OrderID int64 `json:"order_id"`
	}{orderID}, nil)
}

func (c *shopExtClient) FulfillmentAvailability(ctx context.Context, ids []int64) (map[int64]bool, error) {
	var out struct {
		Available map[int64]bool `json:"available"`
	}
	err := c.call(ctx, http.MethodPost, "/orders/fulfillment-availability", struct {
		OrderIDs []int64 `json:"order_ids"`
	}{ids}, &out)
	if err == nil && out.Available == nil {
		err = errShopExtUnavailable
	}
	return out.Available, err
}

func (c *shopExtClient) RefundReview(ctx context.Context, id int64) (bool, error) {
	var out struct {
		RevokeRequired *bool `json:"revoke_required"`
	}
	if err := c.call(ctx, http.MethodGet, "/orders/"+strconv.FormatInt(id, 10)+"/refund-review", nil, &out); err != nil {
		return false, err
	}
	if out.RevokeRequired == nil {
		return false, errShopExtUnavailable
	}
	return *out.RevokeRequired, nil
}

func (c *shopExtClient) call(ctx context.Context, method, path string, payload, out any) error {
	if c == nil || c.origin == nil || c.cfg.WebhookServiceName == c.cfg.BridgeServiceName {
		return errShopExtUnavailable
	}
	keys, err := c.cfg.ReadWebhookSigningKeys()
	if err != nil {
		return errShopExtUnavailable.WithCause(err)
	}
	var body []byte
	if payload != nil {
		body, err = json.Marshal(payload)
		if err != nil {
			return errShopExtUnavailable.WithCause(err)
		}
	}
	u := *c.origin
	u.Path = shopExtPrefix + path
	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
	if err != nil {
		return errShopExtUnavailable.WithCause(err)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if err := internalrequest.Sign(req, body, c.cfg.WebhookServiceName, keys.Secret, "", time.Now()); err != nil {
		return errShopExtUnavailable.WithCause(err)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return errShopExtUnavailable.WithCause(err)
	}
	defer func() { _ = resp.Body.Close() }()
	const maxResponse = 1 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse))
	if err != nil || len(data) >= maxResponse {
		return errShopExtUnavailable.WithCause(err)
	}
	if resp.StatusCode >= 400 && resp.StatusCode <= 599 {
		var failure struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(data, &failure) == nil && failure.Error.Code != "" {
			return infraerrors.New(resp.StatusCode, failure.Error.Code, failure.Error.Message)
		}
		return errShopExtUnavailable
	}
	if resp.StatusCode != http.StatusOK && (out != nil || resp.StatusCode != http.StatusAccepted) {
		return errShopExtUnavailable
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return errShopExtUnavailable.WithCause(err)
		}
	}
	return nil
}

func shopCheckoutSelection(req CreateOrderRequest) shopExtCheckoutSelection {
	sel := shopExtCheckoutSelection{OutTradeNo: shopOrderOutTradeNo(req.UserID, req.IdempotencyKeyHash), UserID: req.UserID,
		ProductID: req.shopProduct.ID, ProductRevision: req.shopProduct.Revision, SKU: shopExtSKU(req.ShopSKU)}
	if req.ShopDaypass != (ShopDaypassCardSelection{}) {
		sel.Daypass = &req.ShopDaypass
	}
	return sel
}

const shopRefundRevokeReason = "此订单的自动授权尚未确认撤销。请先打开商城订单撤销授权，确认显示“授权已撤销”后再人工核对退款。撤销不会自动退款。"

func (s *ShopService) extShopManualRefundReview(ctx context.Context, order *dbent.PaymentOrder, now time.Time) *RefundReview {
	if s == nil || s.ext == nil {
		return manualRefundReview(order, now, "SHOP_REFUND_REVOKE_REQUIRED", "暂时无法确认此订单是否存在未撤销的自动授权，请先打开商城订单确认后再人工核对退款")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	revoke, err := s.ext.RefundReview(ctx, order.ID)
	switch {
	case err != nil:
		slog.Warn("shop extension refund review unavailable", "order_id", order.ID)
		return manualRefundReview(order, now, "SHOP_REFUND_REVOKE_REQUIRED", "暂时无法确认此订单是否存在未撤销的自动授权，请先打开商城订单确认后再人工核对退款")
	case revoke:
		return manualRefundReview(order, now, "SHOP_REFUND_REVOKE_REQUIRED", shopRefundRevokeReason)
	default:
		return manualRefundReview(order, now, "SHOP_REFUND_MANUAL_ONLY", "商城订单需要人工售后核对交付，不能使用余额或订阅退款")
	}
}

func (s *PaymentService) bindExtShopCheckout(ctx context.Context, orderID int64, req CreateOrderRequest) (*ShopProduct, error) {
	bind := shopExtBindRequest{shopExtCheckoutSelection: shopCheckoutSelection(req), OrderID: orderID}
	attempt := func() (*ShopProduct, error) {
		attemptCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		return s.shopService.ext.BindCheckout(attemptCtx, bind)
	}
	p, err := attempt()
	if err != nil && (errors.Is(err, errShopExtUnavailable) || infraerrors.Code(err) >= 500) && ctx.Err() == nil {
		// A fresh HMAC nonce with the same application identity safely repairs a lost ACK.
		timer := time.NewTimer(100 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return nil, errShopExtUnavailable.WithCause(ctx.Err())
		case <-timer.C:
			p, err = attempt()
		}
	}
	return p, err
}
