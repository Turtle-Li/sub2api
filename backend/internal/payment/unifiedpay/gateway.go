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
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/payment"
)

// Gateway adapts the pay-v1 product API to Sub2's existing payment.Provider
// seam. It exposes the configured native Alipay and WeChat methods without
// creating local provider credential rows.
type Gateway struct {
	enabled              bool
	client               *client
	verifier             *webhookVerifier
	returnURL            string
	allowedReturnURLs    map[string]struct{}
	allowedReturnURLList []string
	environment          Environment
	organizationID       string
	productID            string
	appID                string
	baseURL              string
	requestKeyID         string
	supportedTypes       map[string]struct{}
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
	publicKeys, err := decodePublicKeys(raw.WebhookPublicKeysJSON)
	if err != nil {
		return nil, err
	}
	supportedMethods, err := parseSupportedMethods(raw.PaymentMethods)
	if err != nil {
		return nil, err
	}
	allowedReturnURLs, err := parseAllowedReturnURLs(raw.AllowedReturnURLs)
	if err != nil {
		return nil, err
	}
	return New(Config{
		Enabled: true, BaseURL: strings.TrimSpace(raw.BaseURL), Environment: Environment(strings.TrimSpace(raw.Environment)),
		SupportedMethods: supportedMethods,
		OrganizationID:   strings.TrimSpace(raw.OrganizationID), ProductID: strings.TrimSpace(raw.ProductID),
		AppID: strings.TrimSpace(raw.AppID), RequestKeyID: strings.TrimSpace(raw.RequestKeyID),
		RequestPrivateKey: ed25519.PrivateKey(privateKeyBytes), WebhookPublicKeys: publicKeys,
		ReturnURL: strings.TrimSpace(raw.ReturnURL), AllowedReturnURLs: allowedReturnURLs,
	})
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
	if err := strictUnmarshalObject([]byte(strings.TrimSpace(raw)), &encoded, false); err != nil || len(encoded) == 0 {
		return nil, fmt.Errorf("unified payment webhook public keys: %w", ErrInvalidConfiguration)
	}
	result := make(map[string]ed25519.PublicKey, len(encoded))
	for keyID, value := range encoded {
		decoded, err := base64.StdEncoding.Strict().DecodeString(value)
		if err != nil || len(decoded) != ed25519.PublicKeySize {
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
	apiClient, err := newClient(gatewayConfig)
	if err != nil {
		return nil, err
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
	return &Gateway{
		enabled: true, client: apiClient, verifier: verifier,
		returnURL: returnURL, allowedReturnURLs: allowedReturnURLSet, allowedReturnURLList: allowedReturnURLList,
		environment: gatewayConfig.Environment, organizationID: gatewayConfig.OrganizationID,
		productID: gatewayConfig.ProductID, appID: gatewayConfig.AppID,
		baseURL: apiClient.baseURL.String(), requestKeyID: gatewayConfig.RequestKeyID,
		supportedTypes: supported,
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

func (g *Gateway) Enabled() bool { return g != nil && g.enabled }

func (g *Gateway) ReturnURL() string {
	if g == nil {
		return ""
	}
	return g.returnURL
}

func (g *Gateway) AllowsReturnURL(raw string) bool {
	if !g.Enabled() || raw == "" {
		return false
	}
	_, ok := g.allowedReturnURLs[raw]
	return ok
}

func (g *Gateway) AllowedReturnURLs() []string {
	if !g.Enabled() || len(g.allowedReturnURLList) == 0 {
		return nil
	}
	out := make([]string, len(g.allowedReturnURLList))
	copy(out, g.allowedReturnURLList)
	return out
}

func (g *Gateway) ScopeMetadata() map[string]string {
	if !g.Enabled() {
		return nil
	}
	return map[string]string{
		"environment": g.environment.String(), "organization_id": g.organizationID,
		"product_id": g.productID, "app_id": g.appID,
		"base_url": g.baseURL, "request_key_id": g.requestKeyID,
	}
}

func (e Environment) String() string { return string(e) }

func (g *Gateway) Selection(paymentType ...string) *payment.InstanceSelection {
	if !g.Enabled() {
		return nil
	}
	supportedTypes := g.SupportedTypes()
	if len(paymentType) > 0 {
		if visible := payment.GetBasePaymentType(strings.TrimSpace(paymentType[0])); visible != "" && g.SupportsPaymentType(visible) {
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
	method, ok := PaymentMethodForPaymentType(paymentType)
	if !ok || g == nil || !g.Enabled() {
		return false
	}
	_, supported := g.supportedTypes[method]
	return supported
}

func (g *Gateway) CreatePayment(ctx context.Context, req payment.CreatePaymentRequest) (*payment.CreatePaymentResponse, error) {
	if !g.Enabled() {
		return nil, ErrDisabled
	}
	paymentMethod, supported := PaymentMethodForPaymentType(req.PaymentType)
	if !supported || !g.SupportsPaymentType(req.PaymentType) || !g.AllowsReturnURL(req.ReturnURL) ||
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
	if err := validateCreatedOrder(result, input); err != nil || result.CheckoutURL == nil || !g.client.validCheckoutURL(strings.TrimSpace(*result.CheckoutURL)) {
		if err != nil {
			return nil, err
		}
		return nil, ErrInvalidResponse
	}
	response := &payment.CreatePaymentResponse{
		TradeNo: result.PaymentOrderID, PayURL: strings.TrimSpace(*result.CheckoutURL),
		ExpiresAt: result.ExpiresAt.UTC(), Currency: payment.DefaultPaymentCurrency,
		ResultType: payment.CreatePaymentResultOrderCreated,
	}
	if result.CheckoutCodeURL != nil {
		if !validCheckoutCodeURLForMethod(*result.CheckoutCodeURL, paymentMethod) {
			return nil, ErrInvalidResponse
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
	if !g.Enabled() {
		return "", ErrDisabled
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
	if !g.Enabled() {
		return nil, ErrDisabled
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
	if !g.Enabled() {
		return ErrDisabled
	}
	result, err := g.client.closePaymentOrder(ctx, paymentOrderID, "sub2:close:"+paymentOrderID)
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
	if !g.Enabled() {
		return VerifiedWebhook{}, ErrDisabled
	}
	return g.verifier.verify(headers, rawBody)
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
