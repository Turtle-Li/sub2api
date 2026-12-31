package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/paymentorder"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/Wei-Shaw/sub2api/internal/payment/unifiedpay"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

func shopOrderOutTradeNo(userID int64, keyHash string) string {
	digest := sha256.Sum256([]byte("sub2-shop-v1\n" + strconv.FormatInt(userID, 10) + "\n" + keyHash))
	return "sub2_shop_" + hex.EncodeToString(digest[:24])
}

// CreateShopOrder deliberately exposes no amount or entitlement fields. The
// existing public CreateOrder entry continues to reject this private type.
func (s *PaymentService) CreateShopOrder(ctx context.Context, productID int64, productRevision int, req CreateOrderRequest) (*CreateOrderResponse, error) {
	state := s.shopService.ModuleState()
	if state == "frozen" {
		return nil, infraerrors.ServiceUnavailable("MAINTENANCE_WINDOW", "服务正在维护切换中，请稍后重试")
	}
	if state != "ext" {
		return nil, infraerrors.ServiceUnavailable("MODULE_MOVED_TO_EXT", "Shop is served by the extension service")
	}
	if req.PaymentType != payment.TypeAlipay && req.PaymentType != payment.TypeWxpay {
		return nil, infraerrors.BadRequest("SHOP_PAYMENT_METHOD_INVALID", "请选择支付宝或微信支付")
	}
	key, err := NormalizeIdempotencyKey(req.IdempotencyKey)
	if err != nil {
		return nil, err
	}
	req.IdempotencyKey = ""
	req.IdempotencyKeyHash = HashIdempotencyKey(key)
	req.OrderType = payment.OrderTypeManualShop
	if s.unifiedPayment != nil {
		req.ReturnURL = resolveUnifiedShopReturnURL(s.unifiedPayment, req, "", "")
	}
	// Never bind secret customer input or short-lived OAuth credentials to checkout.
	req.OpenID = ""
	req.IsWeChatBrowser = false
	req.CouponCode = ""
	req.PlanID = 0
	req.shopProduct = &ShopProduct{ID: productID, Revision: productRevision}
	existing, err := s.entClient.PaymentOrder.Query().Where(paymentorder.OutTradeNoEQ(shopOrderOutTradeNo(req.UserID, req.IdempotencyKeyHash))).Only(ctx)
	if err == nil {
		return s.replayShopOrderRecord(ctx, existing, req)
	}
	if !dbent.IsNotFound(err) {
		return nil, fmt.Errorf("lookup shop checkout: %w", err)
	}
	req.shopProduct, err = s.shopService.ext.PrepareCheckout(ctx, shopExtPrepareRequest{shopCheckoutSelection(req), req.PaymentType})
	if err != nil {
		return nil, err
	}
	req.Amount = req.shopProduct.Price
	return s.createValidatedShopCheckout(ctx, req)
}

func (s *PaymentService) createValidatedShopCheckout(ctx context.Context, req CreateOrderRequest) (*CreateOrderResponse, error) {
	cfg, err := s.configService.GetPaymentConfig(ctx)
	if err != nil {
		return nil, fmt.Errorf("get shop payment config: %w", err)
	}
	if !cfg.Enabled {
		return nil, infraerrors.Forbidden("PAYMENT_DISABLED", "payment system is disabled")
	}
	return s.createOrderWithConfig(ctx, req, cfg, nil)
}

func (s *PaymentService) replayShopOrder(ctx context.Context, req CreateOrderRequest) (*CreateOrderResponse, error) {
	o, err := s.entClient.PaymentOrder.Query().Where(paymentorder.OutTradeNoEQ(shopOrderOutTradeNo(req.UserID, req.IdempotencyKeyHash))).Only(ctx)
	if err != nil {
		return nil, fmt.Errorf("reload shop checkout: %w", err)
	}
	return s.replayShopOrderRecord(ctx, o, req)
}

func (s *PaymentService) replayShopOrderRecord(ctx context.Context, o *dbent.PaymentOrder, req CreateOrderRequest) (*CreateOrderResponse, error) {
	if o.UserID != req.UserID || o.OrderType != payment.OrderTypeManualShop || o.PaymentType != req.PaymentType || req.shopProduct == nil {
		return nil, ErrIdempotencyKeyConflict
	}
	p, err := s.bindExtShopCheckout(ctx, o.ID, req)
	if err != nil {
		return nil, err
	}
	if p.Price != o.PayAmount {
		return nil, ErrIdempotencyKeyConflict
	}
	return s.resumeShopCheckout(ctx, o, req, *p)
}

func (s *PaymentService) resumeShopCheckout(ctx context.Context, o *dbent.PaymentOrder, req CreateOrderRequest, p ShopProduct) (*CreateOrderResponse, error) {
	if o.Status != OrderStatusPending || o.PaidAt != nil || !o.ExpiresAt.After(time.Now()) || psStringValue(o.PayURL) != "" || psStringValue(o.QrCode) != "" {
		resp := buildResetCardOrderResponse(o)
		s.hydrateCheckoutFrameURL(ctx, o, resp)
		return resp, nil
	}
	if paymentOrderExpiresInSeconds(o.ExpiresAt, time.Now()) < 300 {
		return nil, infraerrors.Conflict("SHOP_CHECKOUT_RECOVERY_REQUIRED", "请从我的订单恢复付款；当前订单不能重新创建收银台")
	}
	// The central gateway deduplicates creation by the deterministic product
	// order number. Repeating after a lost response cannot create a second charge.
	if err := s.requireUnifiedRemote(ctx, false); err != nil {
		return nil, err
	}
	if !missingUnifiedPaymentOrderScopeMatchesGateway(psOrderProviderSnapshot(o), s.unifiedPayment) {
		return nil, infraerrors.ServiceUnavailable("SHOP_PAYMENT_BINDING_CHANGED", "原支付通道暂不可用，请稍后重试")
	}
	cfg, err := s.configService.GetPaymentConfig(ctx)
	if err != nil {
		return nil, fmt.Errorf("get shop checkout config: %w", err)
	}
	if !cfg.Enabled {
		return nil, infraerrors.Forbidden("PAYMENT_DISABLED", "payment system is disabled")
	}
	req.shopProduct = &p
	req.Amount = p.Price
	if strings.TrimSpace(req.SrcHost) == "" && strings.TrimSpace(req.SrcURL) == "" {
		req.SrcHost = o.SrcHost
		req.SrcURL = psStringValue(o.SrcURL)
	}
	req.ReturnURL = resolveUnifiedShopReturnURL(s.unifiedPayment, req, o.SrcHost, psStringValue(o.SrcURL))
	sel := s.unifiedPayment.Selection(o.PaymentType)
	if sel == nil {
		return nil, infraerrors.ServiceUnavailable("SHOP_PAYMENT_UNAVAILABLE", "支付通道暂不可用")
	}
	return s.invokeProvider(ctx, o, req, cfg, p.Price, payment.FormatAmountForCurrency(o.PayAmount, "CNY"), o.PayAmount, nil, sel)
}

func resolveUnifiedShopReturnURL(gw *unifiedpay.Gateway, req CreateOrderRequest, fallbackHost, fallbackURL string) string {
	if gw == nil {
		return ""
	}
	if strings.TrimSpace(req.ReturnURL) != "" {
		if canonical, err := CanonicalizeReturnURL(req.ReturnURL, req.SrcHost, req.SrcURL); err == nil && gw.AllowsReturnURL(canonical) {
			return canonical
		}
	}
	for _, pair := range [][2]string{{req.SrcURL, req.SrcHost}, {fallbackURL, fallbackHost}} {
		if candidate := matchAllowedUnifiedReturnURLFromOrigin(gw, pair[0], pair[1]); candidate != "" {
			return candidate
		}
	}
	return gw.ReturnURL()
}

func matchAllowedUnifiedReturnURLFromOrigin(gw *unifiedpay.Gateway, srcURL, srcHost string) string {
	if gw == nil {
		return ""
	}
	if trimmed := strings.TrimSpace(srcURL); trimmed != "" {
		if parsed, err := url.Parse(trimmed); err == nil && (parsed.Scheme == "https" || parsed.Scheme == "http") && parsed.Host != "" {
			candidate := strings.ToLower(parsed.Scheme) + "://" + parsed.Host + paymentResultReturnPath
			if gw.AllowsReturnURL(candidate) {
				return candidate
			}
		}
	}
	if host := strings.TrimSpace(srcHost); host != "" {
		for _, scheme := range []string{"https", "http"} {
			candidate := scheme + "://" + host + paymentResultReturnPath
			if gw.AllowsReturnURL(candidate) {
				return candidate
			}
		}
	}
	return ""
}
