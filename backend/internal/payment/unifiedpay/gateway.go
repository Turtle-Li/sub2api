package unifiedpay

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/payment"
)

// Gateway adapts the pay-v1 product API to Sub2's existing payment.Provider
// seam. It exposes the configured native Alipay and WeChat methods without
// creating local provider credential rows.
type Gateway struct {
	enabled         bool
	client          *client
	snapshot        atomic.Pointer[publicSnapshot]
	deploymentTypes []string
	staticConfigErr error
	clock           func() time.Time
	loader          func(context.Context) (ed25519.PrivateKey, error)
	backoff         func(int) time.Duration

	mu           sync.Mutex
	configState  RuntimeState
	configReason string
	inFlight     chan struct{}
	nextTry      time.Time
	failures     int
	closed       bool
}

func NewFromAppConfig(appConfig *config.Config) (*Gateway, error) {
	if appConfig == nil || !appConfig.UnifiedPayment.Enabled {
		return &Gateway{}, nil
	}
	raw := appConfig.UnifiedPayment
	loadContext, cancel := context.WithTimeout(context.Background(), defaultVaultAgentTimeout)
	defer cancel()
	privateKeyBytes, err := loadVaultEd25519PrivateKey(
		loadContext,
		strings.TrimSpace(raw.VaultAgentSocket),
		strings.TrimSpace(raw.RequestPrivateKeyVaultRef),
		nil,
	)
	if err != nil {
		return nil, fmt.Errorf("unified payment request private key: %w", ErrInvalidConfiguration)
	}
	defer clear(privateKeyBytes)
	cfg, err := publicConfig(raw)
	if err != nil {
		return nil, err
	}
	cfg.RequestPrivateKey = privateKeyBytes
	return New(cfg)
}

func parseAllowedReturnURLs(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	urls := make([]string, 0, len(parts))
	for _, part := range parts {
		candidate := strings.TrimSpace(part)
		if candidate == "" {
			return nil, ErrInvalidConfiguration
		}
		urls = append(urls, candidate)
	}
	return urls, nil
}

func parseSupportedMethods(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return []string{PaymentMethodAlipay, PaymentMethodWechatPay}, nil
	}
	seen := map[string]struct{}{}
	methods := make([]string, 0, 2)
	for _, candidate := range strings.Split(raw, ",") {
		method, ok := PaymentMethodForPaymentType(candidate)
		if !ok {
			return nil, ErrInvalidConfiguration
		}
		if _, exists := seen[method]; exists {
			continue
		}
		seen[method] = struct{}{}
		methods = append(methods, method)
	}
	if len(methods) == 0 {
		return nil, ErrInvalidConfiguration
	}
	return methods, nil
}

func decodePublicKeys(raw string) (map[string]ed25519.PublicKey, error) {
	var encoded map[string]string
	if err := strictUnmarshalObject([]byte(strings.TrimSpace(raw)), &encoded, false); err != nil || len(encoded) == 0 || len(encoded) > MaximumWebhookPublicKeys {
		return nil, fmt.Errorf("unified payment webhook public keys: %w", ErrInvalidConfiguration)
	}
	result := make(map[string]ed25519.PublicKey, len(encoded))
	for keyID, value := range encoded {
		decoded, err := base64.StdEncoding.Strict().DecodeString(value)
		if err != nil || len(decoded) != ed25519.PublicKeySize || len(value) != base64.StdEncoding.EncodedLen(ed25519.PublicKeySize) {
			return nil, fmt.Errorf("unified payment webhook public key %q: %w", keyID, ErrInvalidConfiguration)
		}
		result[keyID] = ed25519.PublicKey(decoded)
	}
	return result, nil
}

func New(gatewayConfig Config) (*Gateway, error) {
	if !gatewayConfig.Enabled {
		return &Gateway{}, nil
	}
	snap, err := buildSnapshot(gatewayConfig)
	if err != nil {
		return nil, err
	}
	apiClient, err := newClient(gatewayConfig)
	if err != nil {
		return nil, err
	}
	g := &Gateway{enabled: true, client: apiClient, clock: apiClient.now}
	snap.appliedAt = g.clock()
	g.snapshot.Store(snap)
	return g, nil
}

func buildSnapshot(gatewayConfig Config) (*publicSnapshot, error) {
	returnURL, err := validateReturnURL(gatewayConfig.ReturnURL, gatewayConfig.Environment)
	if err != nil {
		return nil, err
	}
	allowedReturnURLSet := map[string]struct{}{returnURL: {}}
	allowedReturnURLList := []string{returnURL}
	for _, candidate := range gatewayConfig.AllowedReturnURLs {
		validated, err := validateReturnURL(candidate, gatewayConfig.Environment)
		if err != nil {
			return nil, err
		}
		if _, exists := allowedReturnURLSet[validated]; exists {
			continue
		}
		allowedReturnURLSet[validated] = struct{}{}
		allowedReturnURLList = append(allowedReturnURLList, validated)
	}
	verifier, err := newWebhookVerifier(gatewayConfig)
	if err != nil {
		return nil, err
	}
	supportedMethods, err := parseSupportedMethods(strings.Join(gatewayConfig.SupportedMethods, ","))
	if err != nil {
		return nil, err
	}
	supported := make(map[string]struct{}, len(supportedMethods))
	for _, method := range supportedMethods {
		if canonical, ok := PaymentMethodForPaymentType(method); ok {
			supported[canonical] = struct{}{}
		}
	}
	if len(supported) == 0 {
		return nil, ErrInvalidConfiguration
	}
	return &publicSnapshot{
		verifier: verifier, supportedTypes: supported,
		returnURL: returnURL, allowedReturnURLs: allowedReturnURLSet, allowedReturnURLList: allowedReturnURLList,
	}, nil
}

func validateReturnURL(raw string, environment Environment) (string, error) {
	if raw == "" || strings.TrimSpace(raw) != raw {
		return "", ErrInvalidConfiguration
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed == nil || parsed.Opaque != "" || parsed.Hostname() == "" || parsed.User != nil ||
		parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" || parsed.RawFragment != "" {
		return "", ErrInvalidConfiguration
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	if parsed.Scheme != "https" {
		loopback := environment == EnvironmentSandbox && parsed.Scheme == "http" &&
			(parsed.Hostname() == "127.0.0.1" || parsed.Hostname() == "localhost" || parsed.Hostname() == "::1")
		if !loopback {
			return "", ErrInvalidConfiguration
		}
	}
	return parsed.String(), nil
}

func (g *Gateway) ReturnURL() string {
	if snap := g.loadSnapshot(); snap != nil {
		return snap.returnURL
	}
	return ""
}

func (g *Gateway) AllowsReturnURL(raw string) bool {
	snap := g.loadSnapshot()
	if snap == nil {
		return false
	}
	_, ok := snap.allowedReturnURLs[raw]
	return ok
}

func (g *Gateway) AllowedReturnURLs() []string {
	snap := g.loadSnapshot()
	if snap == nil {
		return nil
	}
	return append([]string(nil), snap.allowedReturnURLList...)
}

func (g *Gateway) ScopeMetadata() map[string]string {
	if !g.Configured() || g.client == nil {
		return nil
	}
	c := g.client
	return map[string]string{
		"environment": c.environment.String(), "organization_id": c.organizationID,
		"product_id": c.productID, "app_id": c.appID,
		"base_url": c.baseURL.String(), "request_key_id": c.keyID,
	}
}

func (e Environment) String() string { return string(e) }

func (g *Gateway) Selection(paymentType ...string) *payment.InstanceSelection {
	snap := g.loadSnapshot()
	if snap == nil {
		return nil
	}
	supportedTypes := snap.types()
	if len(paymentType) > 0 {
		if visible := payment.GetBasePaymentType(strings.TrimSpace(paymentType[0])); visible != "" && snap.supports(visible) {
			supportedTypes = []string{visible}
		}
	}
	paymentMode := "popup"
	if len(paymentType) > 0 {
		method, _ := PaymentMethodForPaymentType(paymentType[0])
		if method == PaymentMethodAlipay || method == PaymentMethodWechatPay {
			// Unified WeChat Native returns a display-only weixin:// code URL. The
			// product should render provider-native code URLs as QR data instead of
			// attempting to navigate a browser popup to them.
			paymentMode = "qrcode"
		}
	}
	return &payment.InstanceSelection{
		ProviderKey: payment.TypeUnifiedPay, SupportedTypes: strings.Join(supportedTypes, ","),
		PaymentMode: paymentMode, Config: g.ScopeMetadata(),
	}
}

func (g *Gateway) Name() string        { return "Unified Payment" }
func (g *Gateway) ProviderKey() string { return payment.TypeUnifiedPay }
func (g *Gateway) SupportedTypes() []string {
	return g.loadSnapshot().types()
}

func (g *publicSnapshot) types() []string {
	if g == nil || len(g.supportedTypes) == 0 {
		return nil
	}
	result := make([]string, 0, len(g.supportedTypes))
	for _, method := range []string{PaymentMethodAlipay, PaymentMethodWechatPay} {
		if _, ok := g.supportedTypes[method]; !ok {
			continue
		}
		if method == PaymentMethodAlipay {
			result = append(result, payment.TypeAlipay)
		} else {
			result = append(result, payment.TypeWxpay)
		}
	}
	return result
}

func (g *Gateway) SupportsPaymentType(paymentType string) bool {
	return g.loadSnapshot().supports(paymentType)
}

func (g *publicSnapshot) supports(paymentType string) bool {
	method, ok := PaymentMethodForPaymentType(paymentType)
	if !ok || g == nil {
		return false
	}
	_, supported := g.supportedTypes[method]
	return supported
}

func (g *Gateway) CreatePayment(ctx context.Context, req payment.CreatePaymentRequest) (*payment.CreatePaymentResponse, error) {
	snap := g.loadSnapshot()
	if err := g.publicError(snap); err != nil {
		return nil, err
	}
	_, allowed := snap.allowedReturnURLs[req.ReturnURL]
	paymentMethod, supported := PaymentMethodForPaymentType(req.PaymentType)
	if !supported || !snap.supports(req.PaymentType) || !allowed ||
		!validIdentifier(req.OrderID, 6, 64) || !validLowerIdentifier(strings.TrimSpace(req.OrderType), 3, 64) ||
		req.ExpiresInSeconds < 300 || req.ExpiresInSeconds > 7200 {
		return nil, ErrInvalidRequest
	}
	amountFen, err := payment.AmountToMinorUnit(req.Amount, payment.DefaultPaymentCurrency)
	if err != nil || amountFen < 1 {
		return nil, ErrInvalidRequest
	}
	returnURL := req.ReturnURL
	metadata := map[string]string{"source": "sub2"}
	if paymentMethod == PaymentMethodAlipay && !req.IsMobile {
		metadata["checkout_presentation"] = "embedded_qr"
	}
	input := createPaymentOrderRequest{
		ProductOrderNo: req.OrderID, OrderType: strings.TrimSpace(req.OrderType), AmountFen: amountFen,
		Currency: payment.DefaultPaymentCurrency, Subject: strings.TrimSpace(req.Subject),
		PaymentMethod: paymentMethod, ExpiresInSeconds: req.ExpiresInSeconds,
		ReturnURL: &returnURL, Metadata: metadata,
	}
	if input.Subject == "" || !utf8.ValidString(input.Subject) || utf8.RuneCountInString(input.Subject) > 120 {
		return nil, ErrInvalidRequest
	}
	idempotencyKey := "sub2:create:" + req.OrderID
	if err := g.signer(ctx); err != nil {
		return nil, err
	}
	result, createErr := g.client.createPaymentOrder(ctx, idempotencyKey, input)
	if createErr != nil && ambiguousCreateError(createErr) {
		// A transport failure may happen after the server committed. Reconcile by
		// the product order number before reporting failure and risking a second
		// business order.
		result, err = g.client.getPaymentOrderByProductOrderNo(ctx, req.OrderID)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrCreateStateUnconfirmed, createErr)
		}
	} else if createErr != nil {
		return nil, createErr
	}
	// A successful POST may already have created the remote order even if
	// its checkout material or correlation cannot be trusted.
	if validateCreatedOrder(result, input) != nil || !g.client.validCheckoutURL(strings.TrimSpace(*result.CheckoutURL)) {
		return nil, fmt.Errorf("%w: %w", ErrCreateStateUnconfirmed, ErrInvalidResponse)
	}
	response := &payment.CreatePaymentResponse{
		TradeNo: result.PaymentOrderID, PayURL: strings.TrimSpace(*result.CheckoutURL),
		ExpiresAt: result.ExpiresAt.UTC(), Currency: payment.DefaultPaymentCurrency,
		ResultType: payment.CreatePaymentResultOrderCreated,
	}
	if result.CheckoutCodeURL != nil {
		if !validCheckoutCodeURLForMethod(*result.CheckoutCodeURL, paymentMethod) {
			return nil, fmt.Errorf("%w: %w", ErrCreateStateUnconfirmed, ErrInvalidResponse)
		}
		response.QRCode = strings.TrimSpace(*result.CheckoutCodeURL)
	}
	if paymentMethod == PaymentMethodAlipay && result.Status == StatusPendingPayment && result.CheckoutFrameURL != nil {
		response.CheckoutFrameURL = AlipayEmbeddedCheckoutFrameURL(*result.CheckoutFrameURL)
	}
	return response, nil
}

func validCheckoutCodeURL(raw string) bool {
	if raw == "" || len(raw) > 2048 || raw != strings.TrimSpace(raw) || strings.ContainsAny(raw, "\x00\r\n\t ") || strings.ContainsRune(raw, '#') {
		return false
	}
	parsed, err := url.ParseRequestURI(raw)
	if err != nil || parsed == nil || parsed.Opaque != "" || parsed.User != nil ||
		!strings.EqualFold(parsed.Scheme, "weixin") || !strings.EqualFold(parsed.Hostname(), "wxpay") ||
		parsed.Port() != "" || parsed.EscapedPath() != "/bizpayurl" || parsed.RawQuery == "" ||
		parsed.Fragment != "" || parsed.RawFragment != "" || parsed.RawPath != "" {
		return false
	}
	return true
}

func validCheckoutCodeURLForMethod(raw, method string) bool {
	if method == PaymentMethodAlipay {
		if raw == "" || len(raw) > 2048 || raw != strings.TrimSpace(raw) || strings.ContainsAny(raw, "\x00\r\n\t ") || strings.ContainsRune(raw, '#') {
			return false
		}
		parsed, err := url.ParseRequestURI(raw)
		return err == nil && parsed != nil && strings.EqualFold(parsed.Scheme, "https") &&
			(strings.EqualFold(parsed.Hostname(), "qr.alipay.com") || strings.EqualFold(parsed.Hostname(), "qr.alipaydev.com")) &&
			parsed.User == nil && parsed.Port() == "" && parsed.Fragment == "" && parsed.RawFragment == "" && parsed.EscapedPath() != ""
	}
	return validCheckoutCodeURL(raw)
}

func validateCreatedOrder(result *paymentOrderResponse, input createPaymentOrderRequest) error {
	if result == nil || result.ProductOrderNo != input.ProductOrderNo || result.OrderType != input.OrderType ||
		result.AmountFen != input.AmountFen || result.Currency != input.Currency || result.PaymentMethod != input.PaymentMethod ||
		result.CheckoutURL == nil || result.ExpiresAt.IsZero() || result.NeedsManualReview {
		return ErrInvalidResponse
	}
	switch result.Status {
	case StatusCreated, StatusPendingPayment:
		return nil
	default:
		return ErrInvalidResponse
	}
}

func (c *client) validCheckoutURL(raw string) bool {
	if c == nil || c.baseURL == nil {
		return false
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed == nil || parsed.Opaque != "" || parsed.Hostname() == "" || parsed.User != nil ||
		parsed.RawFragment != "" || parsed.Fragment != "" || parsed.RawPath != "" ||
		!strings.HasPrefix(parsed.EscapedPath(), "/checkout/") {
		return false
	}
	return strings.EqualFold(parsed.Scheme, c.baseURL.Scheme) && strings.EqualFold(parsed.Host, c.baseURL.Host)
}

// RecoverAlipayCheckoutFrameURL obtains a current, display-only embedded QR
// presentation from the authenticated payment API. It does not create, close,
// or otherwise mutate a payment order. Empty means no currently valid frame is
// available, including a terminal or manual-review order.
func (g *Gateway) RecoverAlipayCheckoutFrameURL(ctx context.Context, paymentOrderID, productOrderNo string) (string, error) {
	if err := g.EnsureReady(ctx); err != nil {
		return "", err
	}
	if !validUUID(paymentOrderID) || !validIdentifier(productOrderNo, 6, 64) {
		return "", ErrInvalidRequest
	}
	result, err := g.client.getPaymentOrder(ctx, paymentOrderID)
	if err != nil {
		return "", err
	}
	if result.ProductOrderNo != productOrderNo || result.PaymentMethod != PaymentMethodAlipay {
		return "", ErrInvalidResponse
	}
	if result.Status != StatusPendingPayment || result.NeedsManualReview || result.CheckoutFrameURL == nil {
		return "", nil
	}
	return AlipayEmbeddedCheckoutFrameURL(*result.CheckoutFrameURL), nil
}

func (g *Gateway) QueryOrder(ctx context.Context, paymentOrderID string) (*payment.QueryOrderResponse, error) {
	if err := g.EnsureReady(ctx); err != nil {
		return nil, err
	}
	result, err := g.client.getPaymentOrder(ctx, paymentOrderID)
	if err != nil {
		return nil, err
	}
	status := payment.ProviderStatusPending
	switch result.Status {
	case StatusPaid:
		status = payment.ProviderStatusPaid
	case StatusPartiallyRefunded, StatusRefunded:
		status = payment.ProviderStatusRefunded
	case StatusPaidAfterClose:
		// The caller must retain its local cancellation fence and create the
		// dedicated no-entitlement refund attempt. Mapping this as paid keeps
		// the trusted amount and channel reference available to that path.
		status = payment.ProviderStatusPaid
	case StatusClosed, StatusExpired:
		status = payment.ProviderStatusFailed
	}
	if result.NeedsManualReview {
		status = payment.ProviderStatusPending
	}
	tradeNo := result.PaymentOrderID
	channelTransactionID := ""
	if result.ChannelTransactionID != nil && strings.TrimSpace(*result.ChannelTransactionID) != "" {
		channelTransactionID = strings.TrimSpace(*result.ChannelTransactionID)
		tradeNo = channelTransactionID
	}
	metadata := map[string]string{
		"payment_order_id":       result.PaymentOrderID,
		"status":                 result.Status,
		"paid_after_close":       strconv.FormatBool(result.Status == StatusPaidAfterClose),
		"payment_method":         result.PaymentMethod,
		"needs_manual_review":    strconv.FormatBool(result.NeedsManualReview),
		"channel_transaction_id": channelTransactionID,
	}
	for key, value := range g.ScopeMetadata() {
		metadata[key] = value
	}
	if result.ChannelOutTradeNo != nil {
		metadata["channel_out_trade_no"] = strings.TrimSpace(*result.ChannelOutTradeNo)
	}
	paidAt := ""
	if result.PaidAt != nil {
		paidAt = result.PaidAt.UTC().Format(time.RFC3339)
	}
	return &payment.QueryOrderResponse{
		TradeNo: tradeNo, Status: status, Amount: payment.MinorUnitToAmount(result.PaidAmountFen, payment.DefaultPaymentCurrency),
		PaidAt: paidAt, Metadata: metadata,
	}, nil
}

func (g *Gateway) CancelPayment(ctx context.Context, paymentOrderID string) error {
	if err := g.EnsureReady(ctx); err != nil {
		return err
	}
	result, err := g.client.closePaymentOrder(ctx, paymentOrderID, "sub2:close:"+paymentOrderID)
	if errors.Is(err, ErrUnavailable) {
		return err
	}
	if err != nil {
		return fmt.Errorf("%w: %v", payment.ErrUpstreamStateUnconfirmed, err)
	}
	if result.NeedsManualReview {
		return fmt.Errorf("%w: manual review", payment.ErrUpstreamStateUnconfirmed)
	}
	switch result.Status {
	case StatusClosed, StatusExpired:
		return nil
	case StatusConfirmationPending:
		return payment.ErrCancellationPending
	default:
		return fmt.Errorf("%w: status=%s", payment.ErrUpstreamStateUnconfirmed, result.Status)
	}
}

func (g *Gateway) VerifyWebhook(headers http.Header, rawBody []byte) (VerifiedWebhook, error) {
	snap := g.loadSnapshot()
	if err := g.publicError(snap); err != nil {
		return VerifiedWebhook{}, err
	}
	return snap.verifier.verify(headers, rawBody)
}

// VerifyNotification is deliberately unsupported: the unified Webhook needs
// the original multi-value HTTP headers and a durable inbox, which the legacy
// provider callback seam cannot supply.
func (g *Gateway) VerifyNotification(context.Context, string, map[string]string) (*payment.PaymentNotification, error) {
	return nil, ErrInvalidRequest
}

func (g *Gateway) Refund(context.Context, payment.RefundRequest) (*payment.RefundResponse, error) {
	return nil, errors.New("unified payment refunds are not enabled for Sub2")
}

func (g *Gateway) MerchantIdentityMetadata() map[string]string { return g.ScopeMetadata() }

var _ payment.Provider = (*Gateway)(nil)
var _ payment.CancelableProvider = (*Gateway)(nil)

// MarshalJSON prevents accidental serialization of Gateway internals if it is
// ever attached to a diagnostic structure.
func (g *Gateway) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]any{"enabled": g.Enabled(), "provider": payment.TypeUnifiedPay})
}
