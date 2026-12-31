package unifiedpay

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/stretchr/testify/require"
)

const (
	testOrganizationID = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	testProductID      = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	testPaymentOrderID = "11111111-2222-4333-8444-555555555555"
	testEventID        = "cccccccc-dddd-4eee-8fff-000000000001"
	testAppID          = "app.sub2.sandbox"
	testRequestKeyID   = "request.key.sandbox"
	testWebhookKeyID   = "webhook.key.sandbox"
)

func testAlipayEmbeddedCheckoutFrameURL(host string) string {
	return testAlipayEmbeddedCheckoutFrameURLWith(host, "alipay.trade.page.pay", "RSA2", "test-sign", "4", "224")
}

func testAlipayEmbeddedCheckoutFrameURLWith(host, method, signType, sign, mode, width string) string {
	query := url.Values{
		"method":      {method},
		"sign_type":   {signType},
		"sign":        {sign},
		"biz_content": {`{"qr_pay_mode":"` + mode + `","qrcode_width":"` + width + `"}`},
	}
	return "https://" + host + "/gateway.do?" + query.Encode()
}

func TestCanonicalPayloadSignatureVector(t *testing.T) {
	seed, err := hex.DecodeString("9d61b19deffd5a60ba844af492ec2cc44449c5697b326919703bac031cae7f60")
	require.NoError(t, err)
	privateKey := ed25519.NewKeyFromSeed(seed)
	apiClient, err := newClient(testConfig(privateKey, "https://pay.example.test"))
	require.NoError(t, err)
	apiClient.now = func() time.Time { return time.Unix(1788120000, 0).UTC() }
	apiClient.nonceSource = func() (string, error) { return "nonce.sdk.vector.0001", nil }
	body := []byte(`{"amount_fen":1200}`)
	request, err := apiClient.newSignedRequest(context.Background(), http.MethodPost, "/v1/payment-orders?source=backend", body, "idem.sdk.request.0001")
	require.NoError(t, err)
	bodyHash := sha256.Sum256(body)
	payload := CanonicalPayload(http.MethodPost, AudienceSandbox, "/v1/payment-orders?source=backend", hex.EncodeToString(bodyHash[:]), testAppID, testRequestKeyID, "1788120000", "nonce.sdk.vector.0001", "idem.sdk.request.0001")
	require.True(t, ed25519.Verify(testPublicKey(t, privateKey), payload, mustBase64(t, request.Header.Get(HeaderSignature))))
}

func TestGatewayCreatesScopedAlipayOrderAndRejectsRedirects(t *testing.T) {
	privateKey := testPrivateKey()
	foreignCheckout := false
	expiresAt := time.Date(2099, time.January, 2, 3, 4, 5, 6000, time.UTC)
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, err := io.ReadAll(request.Body)
		require.NoError(t, err)
		require.Equal(t, "/v1/payment-orders", request.RequestURI)
		verifySignedRequest(t, request, body, testPublicKey(t, privateKey))
		var input createPaymentOrderRequest
		require.NoError(t, json.Unmarshal(body, &input))
		require.Equal(t, "sub2:create:"+input.ProductOrderNo, request.Header.Get(HeaderIdempotencyKey))
		require.Equal(t, int64(1234), input.AmountFen)
		require.Equal(t, "balance", input.OrderType)
		require.Equal(t, "sub2", input.Metadata["source"])
		require.Equal(t, "embedded_qr", input.Metadata["checkout_presentation"])
		checkout := server.URL + "/checkout/token"
		checkoutFrame := testAlipayEmbeddedCheckoutFrameURL("openapi.alipay.com")
		if foreignCheckout {
			checkout = "https://checkout.attacker.example/checkout/token"
		}
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(writer).Encode(paymentOrderResponse{
			Environment: EnvironmentSandbox, OrganizationID: testOrganizationID, ProductID: testProductID,
			AppID: testAppID, PaymentOrderID: testPaymentOrderID, ProductOrderNo: input.ProductOrderNo,
			OrderType: input.OrderType, AmountFen: input.AmountFen, Currency: "CNY", PaymentMethod: PaymentMethodAlipay,
			Status: StatusPendingPayment, CheckoutURL: &checkout, CheckoutFrameURL: &checkoutFrame, CreatedAt: time.Now(), ExpiresAt: expiresAt,
		})
	}))
	defer server.Close()
	gateway, err := New(testConfig(privateKey, server.URL))
	require.NoError(t, err)
	result, err := gateway.CreatePayment(context.Background(), payment.CreatePaymentRequest{
		OrderID: "sub2_20260902abcd1234", Amount: "12.34", PaymentType: payment.TypeAlipay,
		OrderType: "balance", Subject: "Sub2API 12.34 CNY", ReturnURL: gateway.ReturnURL(), ExpiresInSeconds: 1800,
	})
	require.NoError(t, err)
	require.Equal(t, testPaymentOrderID, result.TradeNo)
	require.Contains(t, result.PayURL, "/checkout/token")
	require.Equal(t, testAlipayEmbeddedCheckoutFrameURL("openapi.alipay.com"), result.CheckoutFrameURL)
	require.True(t, result.ExpiresAt.Equal(expiresAt))

	foreignCheckout = true
	_, err = gateway.CreatePayment(context.Background(), payment.CreatePaymentRequest{
		OrderID: "sub2_20260902wxyz5678", Amount: "12.34", PaymentType: payment.TypeAlipay,
		OrderType: "balance", Subject: "Sub2API 12.34 CNY", ReturnURL: gateway.ReturnURL(), ExpiresInSeconds: 1800,
	})
	require.ErrorIs(t, err, ErrInvalidResponse)
	require.ErrorIs(t, err, ErrCreateStateUnconfirmed, "the remote order may already exist")
}

func TestGatewayMobileAlipayPreservesHostedCheckoutPresentation(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input createPaymentOrderRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&input))
		require.NotContains(t, input.Metadata, "checkout_presentation", "mobile page-pay must keep its existing full checkout presentation")
		checkout := server.URL + "/checkout/mobile-token"
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(paymentOrderResponse{
			Environment: EnvironmentSandbox, OrganizationID: testOrganizationID, ProductID: testProductID,
			AppID: testAppID, PaymentOrderID: testPaymentOrderID, ProductOrderNo: input.ProductOrderNo,
			OrderType: input.OrderType, AmountFen: input.AmountFen, Currency: "CNY", PaymentMethod: PaymentMethodAlipay,
			Status: StatusPendingPayment, CheckoutURL: &checkout, CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour),
		}))
	}))
	defer server.Close()
	gateway, err := New(testConfig(testPrivateKey(), server.URL))
	require.NoError(t, err)
	result, err := gateway.CreatePayment(context.Background(), payment.CreatePaymentRequest{
		OrderID: "sub2_mobile_20260920", Amount: "12.34", PaymentType: payment.TypeAlipay,
		OrderType: "balance", Subject: "余额充值", ReturnURL: gateway.ReturnURL(), ExpiresInSeconds: 1800, IsMobile: true,
	})
	require.NoError(t, err)
	require.Empty(t, result.CheckoutFrameURL)
	require.Equal(t, server.URL+"/checkout/mobile-token", result.PayURL)
}

func TestGatewayCreatesNativeWechatOrderAndReturnsCodeURL(t *testing.T) {
	privateKey := testPrivateKey()
	code := "weixin://wxpay/bizpayurl?pr=native-token"
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, err := io.ReadAll(request.Body)
		require.NoError(t, err)
		verifySignedRequest(t, request, body, testPublicKey(t, privateKey))
		var input createPaymentOrderRequest
		require.NoError(t, json.Unmarshal(body, &input))
		require.Equal(t, PaymentMethodWechatPay, input.PaymentMethod)
		require.Equal(t, "sub2", input.Metadata["source"])
		require.NotContains(t, input.Metadata, "checkout_presentation")
		checkout := server.URL + "/checkout/token"
		checkoutFrame := testAlipayEmbeddedCheckoutFrameURL("openapi.alipay.com")
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(writer).Encode(paymentOrderResponse{
			Environment: EnvironmentSandbox, OrganizationID: testOrganizationID, ProductID: testProductID,
			AppID: testAppID, PaymentOrderID: testPaymentOrderID, ProductOrderNo: input.ProductOrderNo,
			OrderType: input.OrderType, AmountFen: input.AmountFen, Currency: "CNY", PaymentMethod: PaymentMethodWechatPay,
			Status: StatusPendingPayment, CheckoutURL: &checkout, CheckoutFrameURL: &checkoutFrame, CheckoutCodeURL: &code,
			CreatedAt: time.Now(), ExpiresAt: time.Now().Add(30 * time.Minute),
		})
	}))
	defer server.Close()
	gateway, err := New(testConfig(privateKey, server.URL))
	require.NoError(t, err)
	result, err := gateway.CreatePayment(context.Background(), payment.CreatePaymentRequest{
		OrderID: "sub2_20260902wechat001", Amount: "12.34", PaymentType: payment.TypeWxpay,
		OrderType: "balance", Subject: "Sub2API 12.34 CNY", ReturnURL: gateway.ReturnURL(), ExpiresInSeconds: 1800,
	})
	require.NoError(t, err)
	require.Equal(t, testPaymentOrderID, result.TradeNo)
	require.Equal(t, code, result.QRCode)
	require.Empty(t, result.CheckoutFrameURL)
	require.Equal(t, "qrcode", gateway.Selection(payment.TypeWxpay).PaymentMode)
}

func TestAlipayEmbeddedCheckoutFrameURLValidation(t *testing.T) {
	valid := testAlipayEmbeddedCheckoutFrameURL("openapi.alipay.com")
	for _, testCase := range []struct {
		name  string
		raw   string
		valid bool
	}{
		{name: "live gateway", raw: valid, valid: true},
		{name: "sandbox gateway", raw: testAlipayEmbeddedCheckoutFrameURL("openapi-sandbox.dl.alipaydev.com"), valid: true},
		{name: "host suffix", raw: strings.Replace(valid, "openapi.alipay.com", "openapi.alipay.com.attacker.test", 1), valid: false},
		{name: "custom port", raw: strings.Replace(valid, "openapi.alipay.com", "openapi.alipay.com:443", 1), valid: false},
		{name: "non https", raw: strings.Replace(valid, "https://", "http://", 1), valid: false},
		{name: "credentials", raw: strings.Replace(valid, "https://", "https://merchant@", 1), valid: false},
		{name: "fragment", raw: valid + "#payment", valid: false},
		{name: "wrong endpoint", raw: strings.Replace(valid, "/gateway.do", "/other", 1), valid: false},
		{name: "wrong method", raw: testAlipayEmbeddedCheckoutFrameURLWith("openapi.alipay.com", "alipay.trade.wap.pay", "RSA2", "test-sign", "4", "224"), valid: false},
		{name: "wrong signature type", raw: testAlipayEmbeddedCheckoutFrameURLWith("openapi.alipay.com", "alipay.trade.page.pay", "RSA", "test-sign", "4", "224"), valid: false},
		{name: "missing signature", raw: testAlipayEmbeddedCheckoutFrameURLWith("openapi.alipay.com", "alipay.trade.page.pay", "RSA2", "", "4", "224"), valid: false},
		{name: "wrong QR mode", raw: testAlipayEmbeddedCheckoutFrameURLWith("openapi.alipay.com", "alipay.trade.page.pay", "RSA2", "test-sign", "2", "224"), valid: false},
		{name: "wrong QR width", raw: testAlipayEmbeddedCheckoutFrameURLWith("openapi.alipay.com", "alipay.trade.page.pay", "RSA2", "test-sign", "4", "200"), valid: false},
		{name: "duplicate signature", raw: valid + "&sign=duplicate", valid: false},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if testCase.valid {
				require.Equal(t, testCase.raw, AlipayEmbeddedCheckoutFrameURL(testCase.raw))
				return
			}
			require.Empty(t, AlipayEmbeddedCheckoutFrameURL(testCase.raw))
		})
	}
}

func TestGatewayDropsUntrustedOrNonPendingAlipayCheckoutFrame(t *testing.T) {
	for _, testCase := range []struct {
		name, status, frame string
	}{
		{name: "untrusted URL", status: StatusPendingPayment, frame: "https://checkout.attacker.test/frame"},
		{name: "created state", status: StatusCreated, frame: testAlipayEmbeddedCheckoutFrameURL("openapi.alipay.com")},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			privateKey := testPrivateKey()
			var server *httptest.Server
			server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				body, err := io.ReadAll(request.Body)
				require.NoError(t, err)
				verifySignedRequest(t, request, body, testPublicKey(t, privateKey))
				var input createPaymentOrderRequest
				require.NoError(t, json.Unmarshal(body, &input))
				checkout := server.URL + "/checkout/token"
				writer.Header().Set("Content-Type", "application/json")
				writer.WriteHeader(http.StatusCreated)
				require.NoError(t, json.NewEncoder(writer).Encode(paymentOrderResponse{
					Environment: EnvironmentSandbox, OrganizationID: testOrganizationID, ProductID: testProductID,
					AppID: testAppID, PaymentOrderID: testPaymentOrderID, ProductOrderNo: input.ProductOrderNo,
					OrderType: input.OrderType, AmountFen: input.AmountFen, Currency: "CNY", PaymentMethod: PaymentMethodAlipay,
					Status: testCase.status, CheckoutURL: &checkout, CheckoutFrameURL: &testCase.frame,
					CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour),
				}))
			}))
			defer server.Close()

			gateway, err := New(testConfig(privateKey, server.URL))
			require.NoError(t, err)
			response, err := gateway.CreatePayment(context.Background(), payment.CreatePaymentRequest{
				OrderID: "sub2_20260920frame" + strings.ReplaceAll(testCase.status, "_", ""), Amount: "12.34", PaymentType: payment.TypeAlipay,
				OrderType: "balance", Subject: "Sub2API 12.34 CNY", ReturnURL: gateway.ReturnURL(), ExpiresInSeconds: 1800,
			})
			require.NoError(t, err)
			require.Empty(t, response.CheckoutFrameURL)
		})
	}
}

func TestGatewayRecoversOnlyTrustedPendingAlipayCheckoutFrame(t *testing.T) {
	for _, testCase := range []struct {
		name, status, frame, want string
		manual                    bool
	}{
		{name: "pending trusted", status: StatusPendingPayment, frame: testAlipayEmbeddedCheckoutFrameURL("openapi.alipay.com"), want: testAlipayEmbeddedCheckoutFrameURL("openapi.alipay.com")},
		{name: "pending malicious", status: StatusPendingPayment, frame: "https://attacker.test/frame"},
		{name: "created", status: StatusCreated, frame: testAlipayEmbeddedCheckoutFrameURL("openapi.alipay.com")},
		{name: "closed", status: StatusClosed, frame: testAlipayEmbeddedCheckoutFrameURL("openapi.alipay.com")},
		{name: "manual review", status: StatusPendingPayment, frame: testAlipayEmbeddedCheckoutFrameURL("openapi.alipay.com"), manual: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			privateKey := testPrivateKey()
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				require.Equal(t, http.MethodGet, request.Method)
				require.Equal(t, "/v1/payment-orders/"+testPaymentOrderID, request.URL.Path)
				verifySignedRequest(t, request, nil, testPublicKey(t, privateKey))
				writer.Header().Set("Content-Type", "application/json")
				require.NoError(t, json.NewEncoder(writer).Encode(paymentOrderResponse{
					Environment: EnvironmentSandbox, OrganizationID: testOrganizationID, ProductID: testProductID,
					AppID: testAppID, PaymentOrderID: testPaymentOrderID, ProductOrderNo: "sub2_20260920recover",
					OrderType: "balance", AmountFen: 1234, Currency: "CNY", PaymentMethod: PaymentMethodAlipay,
					Status: testCase.status, CheckoutFrameURL: &testCase.frame, NeedsManualReview: testCase.manual,
					CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour),
				}))
			}))
			defer server.Close()

			gateway, err := New(testConfig(privateKey, server.URL))
			require.NoError(t, err)
			frame, err := gateway.RecoverAlipayCheckoutFrameURL(context.Background(), testPaymentOrderID, "sub2_20260920recover")
			require.NoError(t, err)
			require.Equal(t, testCase.want, frame)
		})
	}
}

func TestGatewayRejectsMismatchedRecoveredAlipayCheckoutFrame(t *testing.T) {
	for _, testCase := range []struct {
		name, productOrderNo, paymentMethod, organizationID string
	}{
		{name: "foreign product order", productOrderNo: "sub2_20260920other", paymentMethod: PaymentMethodAlipay, organizationID: testOrganizationID},
		{name: "wrong payment method", productOrderNo: "sub2_20260920recover", paymentMethod: PaymentMethodWechatPay, organizationID: testOrganizationID},
		{name: "foreign scope", productOrderNo: "sub2_20260920recover", paymentMethod: PaymentMethodAlipay, organizationID: "foreign-organization"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			privateKey := testPrivateKey()
			checkoutFrame := testAlipayEmbeddedCheckoutFrameURL("openapi.alipay.com")
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				require.Equal(t, http.MethodGet, request.Method)
				require.Equal(t, "/v1/payment-orders/"+testPaymentOrderID, request.URL.Path)
				verifySignedRequest(t, request, nil, testPublicKey(t, privateKey))
				writer.Header().Set("Content-Type", "application/json")
				require.NoError(t, json.NewEncoder(writer).Encode(paymentOrderResponse{
					Environment: EnvironmentSandbox, OrganizationID: testCase.organizationID, ProductID: testProductID,
					AppID: testAppID, PaymentOrderID: testPaymentOrderID, ProductOrderNo: testCase.productOrderNo,
					OrderType: "balance", AmountFen: 1234, Currency: "CNY", PaymentMethod: testCase.paymentMethod,
					Status: StatusPendingPayment, CheckoutFrameURL: &checkoutFrame,
					CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour),
				}))
			}))
			defer server.Close()

			gateway, err := New(testConfig(privateKey, server.URL))
			require.NoError(t, err)
			frame, err := gateway.RecoverAlipayCheckoutFrameURL(context.Background(), testPaymentOrderID, "sub2_20260920recover")
			require.ErrorIs(t, err, ErrInvalidResponse)
			require.Empty(t, frame)
		})
	}
}

func TestGatewayRejectsUnsupportedConfiguredMethod(t *testing.T) {
	privateKey := testPrivateKey()
	config := testConfig(privateKey, "https://pay.example.test")
	config.SupportedMethods = []string{PaymentMethodAlipay}
	gateway, err := New(config)
	require.NoError(t, err)
	require.True(t, gateway.SupportsPaymentType(payment.TypeAlipay))
	require.False(t, gateway.SupportsPaymentType(payment.TypeWxpay))
	_, err = gateway.CreatePayment(context.Background(), payment.CreatePaymentRequest{
		OrderID: "sub2_20260902wechat002", Amount: "12.34", PaymentType: payment.TypeWxpay,
		OrderType: "balance", Subject: "Sub2API 12.34 CNY", ReturnURL: gateway.ReturnURL(), ExpiresInSeconds: 1800,
	})
	require.ErrorIs(t, err, ErrInvalidRequest)
}

func TestValidCheckoutCodeURLMatchesWechatNativeShape(t *testing.T) {
	for _, testCase := range []struct {
		name  string
		raw   string
		valid bool
	}{
		{name: "native", raw: "weixin://wxpay/bizpayurl?pr=native-token", valid: true},
		{name: "wrong host", raw: "weixin://attacker.example/bizpayurl?pr=token", valid: false},
		{name: "wrong path", raw: "weixin://wxpay/pay?pr=token", valid: false},
		{name: "fragment", raw: "weixin://wxpay/bizpayurl?pr=token#x", valid: false},
		{name: "space", raw: "weixin://wxpay/bizpayurl?pr=token with-space", valid: false},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			require.Equal(t, testCase.valid, validCheckoutCodeURL(testCase.raw))
		})
	}
}

func TestValidCheckoutCodeURLMatchesAlipayNativeShape(t *testing.T) {
	for _, testCase := range []struct {
		name  string
		raw   string
		valid bool
	}{
		{name: "live QR host", raw: "https://qr.alipay.com/bax-native-token", valid: true},
		{name: "sandbox QR host", raw: "https://qr.alipaydev.com/bax-native-token", valid: true},
		{name: "host is case insensitive", raw: "https://QR.ALIPAY.COM/bax-native-token", valid: true},
		{name: "wrong host", raw: "https://qr.alipay.com.attacker.test/code", valid: false},
		{name: "custom port", raw: "https://qr.alipay.com:443/code", valid: false},
		{name: "credentials", raw: "https://merchant@qr.alipay.com/code", valid: false},
		{name: "fragment", raw: "https://qr.alipay.com/code#payment", valid: false},
		{name: "missing path", raw: "https://qr.alipay.com", valid: false},
		{name: "non https", raw: "http://qr.alipay.com/code", valid: false},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			require.Equal(t, testCase.valid, validCheckoutCodeURLForMethod(testCase.raw, PaymentMethodAlipay))
		})
	}
}

func TestGatewayDoesNotFulfillManualReviewOrderFromActiveQuery(t *testing.T) {
	privateKey := testPrivateKey()
	transactionID := "alipay_trade_001"
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		require.Equal(t, "/v1/payment-orders/"+testPaymentOrderID, request.RequestURI)
		verifySignedRequest(t, request, nil, testPublicKey(t, privateKey))
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(paymentOrderResponse{
			Environment: EnvironmentSandbox, OrganizationID: testOrganizationID, ProductID: testProductID,
			AppID: testAppID, PaymentOrderID: testPaymentOrderID, ProductOrderNo: "sub2_20260902abcd1234",
			OrderType: "balance", AmountFen: 1234, PaidAmountFen: 1234, RefundableAmountFen: 1234,
			Currency: "CNY", PaymentMethod: PaymentMethodAlipay, Status: StatusPaid,
			ChannelTransactionID: &transactionID, NeedsManualReview: true,
			CreatedAt: time.Now(), ExpiresAt: time.Now().Add(30 * time.Minute),
		})
	}))
	defer server.Close()
	gateway, err := New(testConfig(privateKey, server.URL))
	require.NoError(t, err)

	result, err := gateway.QueryOrder(context.Background(), testPaymentOrderID)
	require.NoError(t, err)
	require.Equal(t, payment.ProviderStatusPending, result.Status)
	require.Equal(t, "true", result.Metadata["needs_manual_review"])
}

func TestGatewayClassifiesAmbiguousCreateWhenReconciliationAlsoFails(t *testing.T) {
	privateKey := testPrivateKey()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(http.StatusServiceUnavailable)
		_, _ = writer.Write([]byte(`{"error":"temporarily_unavailable","retryable":true}`))
	}))
	defer server.Close()
	gateway, err := New(testConfig(privateKey, server.URL))
	require.NoError(t, err)

	_, err = gateway.CreatePayment(context.Background(), payment.CreatePaymentRequest{
		OrderID: "sub2_20260902uncertain", Amount: "12.34", PaymentType: payment.TypeAlipay,
		OrderType: "balance", Subject: "Sub2API 12.34 CNY", ReturnURL: gateway.ReturnURL(), ExpiresInSeconds: 1800,
	})
	require.ErrorIs(t, err, ErrCreateStateUnconfirmed)
}

func TestPaymentOrderResponseRejectsPaidStateWithoutFundsEvidence(t *testing.T) {
	result := paymentOrderResponse{
		PaymentOrderID: testPaymentOrderID, ProductOrderNo: "sub2_20260902abcd1234",
		OrderType: "balance", AmountFen: 1234, PaidAmountFen: 1234, RefundableAmountFen: 1234,
		Currency: "CNY", PaymentMethod: PaymentMethodAlipay, Status: StatusPaid,
		CreatedAt: time.Now(), ExpiresAt: time.Now().Add(30 * time.Minute),
	}
	require.False(t, validPaymentOrderResponse(result))

	transactionID := "alipay_trade_001"
	result.ChannelTransactionID = &transactionID
	require.True(t, validPaymentOrderResponse(result))
}

func TestWebhookVerifierUsesExactBodyAndRejectsDuplicateHeader(t *testing.T) {
	privateKey := testPrivateKey()
	now := time.Unix(1788120000, 0).UTC()
	config := testConfig(privateKey, "https://pay.example.test")
	config.Clock = func() time.Time { return now }
	gateway, err := New(config)
	require.NoError(t, err)
	body := []byte(`{"schema_version":"payment-webhook.v1","event_id":"` + testEventID + `","event_type":"payment.order.paid","occurred_at":"2026-08-31T00:00:00Z","environment":"sandbox","organization_id":"` + testOrganizationID + `","product_id":"` + testProductID + `","product_code":"sub2","app_id":"` + testAppID + `","sequence":7,"origin_request_id":"request.sdk.000001","resource":{"payment_order_id":"` + testPaymentOrderID + `","product_order_no":"sub2_20260902abcd1234","order_type":"balance","amount_fen":1200,"paid_amount_fen":1200,"refunded_amount_fen":0,"reserved_refund_amount_fen":0,"refundable_amount_fen":1200,"currency":"CNY","payment_method":"alipay","status":"PAID","channel_out_trade_no":"sub2_channel_0001","channel_transaction_id":"txn_001","paid_at":"2026-08-31T00:00:00Z","closed_at":null}}`)
	headers := http.Header{"Content-Type": []string{"application/json"}}
	headers.Set(HeaderWebhookKeyID, testWebhookKeyID)
	headers.Set(HeaderWebhookTimestamp, strconv.FormatInt(now.Unix(), 10))
	headers.Set(HeaderWebhookEventID, testEventID)
	headers.Set(HeaderWebhookSignature, base64.StdEncoding.EncodeToString(ed25519.Sign(privateKey, []byte(WebhookSignaturePayload(testWebhookKeyID, now.Unix(), testEventID, body)))))
	verified, err := gateway.VerifyWebhook(headers, body)
	require.NoError(t, err)
	require.Equal(t, int64(7), verified.Sequence)

	headers["x-pay-webhook-key-id"] = []string{testWebhookKeyID}
	_, err = gateway.VerifyWebhook(headers, body)
	require.ErrorIs(t, err, ErrDuplicateWebhookHeader)
}

func testPrivateKey() ed25519.PrivateKey {
	seed := make([]byte, ed25519.SeedSize)
	for i := range seed {
		seed[i] = byte(i + 1)
	}
	return ed25519.NewKeyFromSeed(seed)
}

func testPublicKey(t *testing.T, privateKey ed25519.PrivateKey) ed25519.PublicKey {
	t.Helper()
	publicKey, ok := privateKey.Public().(ed25519.PublicKey)
	require.True(t, ok)
	return publicKey
}

func testConfig(privateKey ed25519.PrivateKey, baseURL string) Config {
	publicKey := ed25519.PublicKey(privateKey[ed25519.SeedSize:])
	return Config{
		Enabled: true, BaseURL: baseURL, Environment: EnvironmentSandbox,
		OrganizationID: testOrganizationID, ProductID: testProductID, AppID: testAppID,
		RequestKeyID: testRequestKeyID, RequestPrivateKey: privateKey,
		WebhookPublicKeys: map[string]ed25519.PublicKey{testWebhookKeyID: publicKey},
		ReturnURL:         "http://127.0.0.1:3000/payment/result",
	}
}

func verifySignedRequest(t *testing.T, request *http.Request, body []byte, publicKey ed25519.PublicKey) {
	t.Helper()
	bodyHash := sha256.Sum256(body)
	payload := CanonicalPayload(request.Method, request.Header.Get(HeaderAudience), request.RequestURI,
		hex.EncodeToString(bodyHash[:]), request.Header.Get(HeaderAppID), request.Header.Get(HeaderKeyID),
		request.Header.Get(HeaderTimestamp), request.Header.Get(HeaderNonce), request.Header.Get(HeaderIdempotencyKey))
	require.True(t, ed25519.Verify(publicKey, payload, mustBase64(t, request.Header.Get(HeaderSignature))))
}

func mustBase64(t *testing.T, value string) []byte {
	t.Helper()
	decoded, err := base64.StdEncoding.Strict().DecodeString(value)
	require.NoError(t, err)
	return decoded
}

func TestGatewayCancellationDistinguishesAcceptedFromUnknown(t *testing.T) {
	for _, tc := range []struct {
		name, status        string
		review, unavailable bool
		want                error
	}{
		{name: "accepted", status: StatusConfirmationPending, want: payment.ErrCancellationPending},
		{name: "closed", status: StatusClosed},
		{name: "expired", status: StatusExpired},
		{name: "still pending", status: StatusPendingPayment, want: payment.ErrUpstreamStateUnconfirmed},
		{name: "manual review", status: StatusConfirmationPending, review: true, want: payment.ErrUpstreamStateUnconfirmed},
		{name: "network rejected", unavailable: true, want: payment.ErrUpstreamStateUnconfirmed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, http.MethodPost, r.Method)
				require.Equal(t, "/v1/payment-orders/"+testPaymentOrderID+"/close", r.URL.Path)
				if tc.unavailable {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				require.NoError(t, json.NewEncoder(w).Encode(paymentOrderResponse{Environment: EnvironmentSandbox, OrganizationID: testOrganizationID, ProductID: testProductID, AppID: testAppID, PaymentOrderID: testPaymentOrderID, ProductOrderNo: "sub2_cancel_test", OrderType: "balance", AmountFen: 12000, Currency: "CNY", PaymentMethod: PaymentMethodAlipay, Status: tc.status, NeedsManualReview: tc.review, CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour)}))
			}))
			defer server.Close()
			gateway, err := New(testConfig(testPrivateKey(), server.URL))
			require.NoError(t, err)
			err = gateway.CancelPayment(context.Background(), testPaymentOrderID)
			if tc.want == nil {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, tc.want)
			}
		})
	}
}

func TestGatewayAllowsMultipleReturnURLsAndForwardsMatchedURL(t *testing.T) {
	privateKey := testPrivateKey()
	primaryReturnURL := "https://legacy.example.test/payment/result"
	secondaryReturnURL := "https://primary.example.test/payment/result"
	unlistedReturnURL := "https://unlisted.example.test/payment/result"
	var receivedReturnURLs []string
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, err := io.ReadAll(request.Body)
		require.NoError(t, err)
		verifySignedRequest(t, request, body, testPublicKey(t, privateKey))
		var input createPaymentOrderRequest
		require.NoError(t, json.Unmarshal(body, &input))
		require.NotNil(t, input.ReturnURL)
		receivedReturnURLs = append(receivedReturnURLs, *input.ReturnURL)
		checkout := server.URL + "/checkout/token"
		code := "weixin://wxpay/bizpayurl?pr=multi-domain-token"
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(writer).Encode(paymentOrderResponse{
			Environment: EnvironmentSandbox, OrganizationID: testOrganizationID, ProductID: testProductID,
			AppID: testAppID, PaymentOrderID: testPaymentOrderID, ProductOrderNo: input.ProductOrderNo,
			OrderType: input.OrderType, AmountFen: input.AmountFen, Currency: "CNY", PaymentMethod: input.PaymentMethod,
			Status: StatusPendingPayment, CheckoutURL: &checkout, CheckoutCodeURL: &code, CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour),
		})
	}))
	defer server.Close()

	cfg := testConfig(privateKey, server.URL)
	cfg.ReturnURL = primaryReturnURL
	cfg.AllowedReturnURLs = []string{secondaryReturnURL, primaryReturnURL}
	gateway, err := New(cfg)
	require.NoError(t, err)
	require.Equal(t, primaryReturnURL, gateway.ReturnURL())
	require.Equal(t, []string{primaryReturnURL, secondaryReturnURL}, gateway.AllowedReturnURLs())
	require.True(t, gateway.AllowsReturnURL(primaryReturnURL))
	require.True(t, gateway.AllowsReturnURL(secondaryReturnURL))
	require.False(t, gateway.AllowsReturnURL(unlistedReturnURL))
	require.False(t, gateway.AllowsReturnURL(secondaryReturnURL+"?extra=1"))
	require.False(t, gateway.AllowsReturnURL(""))

	// Secondary (new primary brand domain) succeeds and forwards exact return_url.
	result, err := gateway.CreatePayment(context.Background(), payment.CreatePaymentRequest{
		OrderID: "sub2_20261224newdom01", Amount: "50.00", PaymentType: payment.TypeWxpay,
		OrderType: "balance", Subject: "Balance recharge", ReturnURL: secondaryReturnURL, ExpiresInSeconds: 1800,
	})
	require.NoError(t, err)
	require.Equal(t, "weixin://wxpay/bizpayurl?pr=multi-domain-token", result.QRCode)

	// Legacy primary domain continues to succeed and forwards its own return_url.
	_, err = gateway.CreatePayment(context.Background(), payment.CreatePaymentRequest{
		OrderID: "sub2_20261224olddom01", Amount: "10.00", PaymentType: payment.TypeWxpay,
		OrderType: "balance", Subject: "Balance recharge", ReturnURL: primaryReturnURL, ExpiresInSeconds: 1800,
	})
	require.NoError(t, err)

	// Unlisted domain is rejected locally without sending any remote request.
	_, err = gateway.CreatePayment(context.Background(), payment.CreatePaymentRequest{
		OrderID: "sub2_20261224baddom01", Amount: "50.00", PaymentType: payment.TypeWxpay,
		OrderType: "balance", Subject: "Balance recharge", ReturnURL: unlistedReturnURL, ExpiresInSeconds: 1800,
	})
	require.ErrorIs(t, err, ErrInvalidRequest)
	require.Equal(t, []string{secondaryReturnURL, primaryReturnURL}, receivedReturnURLs)
}

func TestGatewayRejectsInvalidAllowedReturnURLs(t *testing.T) {
	privateKey := testPrivateKey()
	for _, tc := range []struct {
		name string
		urls []string
		env  Environment
	}{
		{name: "live http url", urls: []string{"http://primary.example.test/payment/result"}, env: EnvironmentLive},
		{name: "query string", urls: []string{"https://primary.example.test/payment/result?a=1"}, env: EnvironmentSandbox},
		{name: "fragment", urls: []string{"https://primary.example.test/payment/result#x"}, env: EnvironmentSandbox},
		{name: "empty entry", urls: []string{""}, env: EnvironmentSandbox},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testConfig(privateKey, "https://pay.example.test")
			cfg.Environment = tc.env
			cfg.ReturnURL = "https://legacy.example.test/payment/result"
			cfg.AllowedReturnURLs = tc.urls
			_, err := New(cfg)
			require.ErrorIs(t, err, ErrInvalidConfiguration)
		})
	}

	parsed, err := parseAllowedReturnURLs("https://a.example.test/payment/result, https://b.example.test/payment/result")
	require.NoError(t, err)
	require.Equal(t, []string{"https://a.example.test/payment/result", "https://b.example.test/payment/result"}, parsed)

	_, err = parseAllowedReturnURLs("https://a.example.test/payment/result,")
	require.ErrorIs(t, err, ErrInvalidConfiguration)
	_, err = parseAllowedReturnURLs("https://a.example.test/payment/result,,https://b.example.test/payment/result")
	require.ErrorIs(t, err, ErrInvalidConfiguration)
}
