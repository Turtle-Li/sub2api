package unifiedpay

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/stretchr/testify/require"
)

func runtimeConfig(t *testing.T) *config.Config {
	t.Helper()
	keys, err := json.Marshal(map[string]ed25519.PublicKey{testWebhookKeyID: testPublicKey(t, testPrivateKey())})
	require.NoError(t, err)
	return &config.Config{UnifiedPayment: config.UnifiedPaymentConfig{Enabled: true, BaseURL: "https://pay.example.test", Environment: "sandbox", OrganizationID: testOrganizationID, ProductID: testProductID, AppID: testAppID, RequestKeyID: testRequestKeyID, VaultAgentSocket: vaultAgentSocketPath, RequestPrivateKeyVaultRef: testRequestPrivateKeyVaultRef, ReturnURL: "https://example.test/payment/result", PaymentMethods: "alipay", WebhookPublicKeysJSON: string(keys)}}
}

func TestUnifiedRuntimeSingleFlightAndBackoff(t *testing.T) {
	var calls, sent atomic.Int32
	now := time.Now()
	raw := testPrivateKey()
	started, release := make(chan struct{}), make(chan struct{})
	g := NewRuntime(runtimeConfig(t), RuntimeOptions{Clock: func() time.Time { return now }, Loader: func(ctx context.Context) (ed25519.PrivateKey, error) {
		switch calls.Add(1) {
		case 1:
			close(started)
			<-release
			return nil, errors.New("do not disclose")
		case 2:
			return nil, errors.New("still down")
		default:
			return raw, nil
		}
	}, HTTPClient: &http.Client{Transport: vaultAgentRoundTripFunc(func(*http.Request) (*http.Response, error) { sent.Add(1); return nil, errors.New("timeout") })}})
	require.True(t, g.PublicReady())
	require.Zero(t, calls.Load())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- g.EnsureReady(ctx) }()
	<-started
	cancel()
	require.ErrorIs(t, <-done, ErrUnavailable)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if !errors.Is(g.RemoteReady(context.Background()), ErrUnavailable) {
				t.Error("expected unavailable")
			}
		})
	}
	close(release)
	wg.Wait()
	require.Equal(t, int32(1), calls.Load())
	require.Equal(t, RuntimeStateUnavailableVault, g.RuntimeStatus().State)
	require.ErrorIs(t, g.CancelPayment(context.Background(), testPaymentOrderID), ErrUnavailable)
	_, err := g.LookupPaymentOrderByProductOrderNo(context.Background(), "sub2_20260902abcd1234")
	require.ErrorIs(t, err, ErrUnavailable)
	require.Zero(t, sent.Load())
	now = now.Add(5 * time.Second)
	require.ErrorIs(t, g.RemoteReady(context.Background()), ErrUnavailable)
	now = now.Add(9 * time.Second)
	require.ErrorIs(t, g.RemoteReady(context.Background()), ErrUnavailable)
	require.Equal(t, int32(2), calls.Load())
	now = now.Add(time.Second)
	require.NoError(t, g.RemoteReady(context.Background()))
	require.Equal(t, make(ed25519.PrivateKey, ed25519.PrivateKeySize), raw)
	require.ErrorIs(t, g.CancelPayment(context.Background(), testPaymentOrderID), payment.ErrUpstreamStateUnconfirmed)
	require.Equal(t, int32(1), sent.Load())
	g.Close()
	require.ErrorIs(t, g.EnsureReady(context.Background()), ErrUnavailable)
}

func TestUnifiedWebhookVerificationOrdering(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	g := NewRuntime(runtimeConfig(t), RuntimeOptions{Clock: func() time.Time { return now }})
	body := []byte("{}")
	ts := now.Unix() - 301
	h := http.Header{"Content-Type": {"application/json"}}
	h.Set(HeaderWebhookTimestamp, strconv.FormatInt(ts, 10))
	h.Set(HeaderWebhookEventID, testEventID)
	h.Set(HeaderWebhookKeyID, "unknown.key")
	h.Set(HeaderWebhookSignature, "broken")
	_, err := g.VerifyWebhook(h, body)
	require.ErrorIs(t, err, ErrInvalidWebhookSignature)
	sig := ed25519.Sign(testPrivateKey(), []byte(WebhookSignaturePayload(testWebhookKeyID, ts, testEventID, body)))
	h.Set(HeaderWebhookSignature, base64.StdEncoding.EncodeToString(sig))
	_, err = g.VerifyWebhook(h, body)
	require.ErrorIs(t, err, ErrWebhookUnknownKeyID)
	require.True(t, ShouldRefreshWebhookKeys(err))
	h.Set(HeaderWebhookKeyID, testWebhookKeyID)
	_, err = g.VerifyWebhook(h, []byte("changed"))
	require.ErrorIs(t, err, ErrInvalidWebhookSignature)
	_, err = g.VerifyWebhook(h, body)
	require.ErrorIs(t, err, ErrWebhookTimestampWindow)
	require.True(t, IsRetryableWebhookError(err))
	require.False(t, ShouldRefreshWebhookKeys(err))
}

func TestUnifiedPaymentSnapshotAtomicityAndValidation(t *testing.T) {
	app := runtimeConfig(t)
	base := app.UnifiedPayment
	g := NewRuntime(app, RuntimeOptions{DeferPublicConfig: true})
	require.False(t, g.PublicReady())
	require.Equal(t, []string{payment.TypeAlipay}, g.OwnedPaymentTypes())
	other := base
	other.PaymentMethods = "wechat_pay"
	other.AllowedReturnURLs = "https://second.test/payment/result"
	other.WebhookPublicKeysJSON = `{"webhook.second":"` + base64.StdEncoding.EncodeToString(testPublicKey(t, testPrivateKey())) + `"}`
	require.NoError(t, g.ApplyPublicConfig(base, RuntimeConfigMeta{Source: "binding", Revision: 1, Digest: "a"}))
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 700 {
				s := g.RuntimeStatus()
				if s.AppliedRevision%2 == 0 {
					if s.AppliedDigest != "b" || len(s.AllowedReturnURLs) != 2 || s.WebhookKeyIDs[0] != "webhook.second" || s.PaymentMethods[0] != payment.TypeWxpay {
						t.Error("torn even snapshot")
						return
					}
				} else if s.AppliedDigest != "a" || len(s.AllowedReturnURLs) != 1 || s.WebhookKeyIDs[0] != testWebhookKeyID || s.PaymentMethods[0] != payment.TypeAlipay {
					t.Error("torn odd snapshot")
					return
				}
				s.AllowedReturnURLs[0] = "mutated"
				if g.ReturnURL() != base.ReturnURL {
					t.Error("mutable snapshot")
					return
				}
			}
		})
	}
	for revision := uint64(2); revision <= 101; revision++ {
		cfg, digest := base, "a"
		if revision%2 == 0 {
			cfg, digest = other, "b"
		}
		require.NoError(t, g.ApplyPublicConfig(cfg, RuntimeConfigMeta{Source: "binding", Revision: revision, Digest: digest}))
	}
	wg.Wait()
	for _, change := range []func(*config.UnifiedPaymentConfig){
		func(c *config.UnifiedPaymentConfig) { c.BaseURL = "https://elsewhere.example.test" },
		func(c *config.UnifiedPaymentConfig) { c.Environment = "live" },
		func(c *config.UnifiedPaymentConfig) { c.OrganizationID = testProductID },
		func(c *config.UnifiedPaymentConfig) { c.ProductID = testOrganizationID },
		func(c *config.UnifiedPaymentConfig) { c.AppID = "app.other.sandbox" },
		func(c *config.UnifiedPaymentConfig) { c.RequestKeyID = "other.test.key" },
		func(c *config.UnifiedPaymentConfig) { c.PaymentMethods = "unknown" },
		func(c *config.UnifiedPaymentConfig) { c.ReturnURL = "http://example.test" },
		func(c *config.UnifiedPaymentConfig) { c.AllowedReturnURLs = "https://example.test/result,invalid" },
		func(c *config.UnifiedPaymentConfig) { c.WebhookPublicKeysJSON = `{}` },
		func(c *config.UnifiedPaymentConfig) { c.WebhookPublicKeysJSON = `{"webhook.first":"Zg=="}` },
	} {
		cfg := base
		change(&cfg)
		require.ErrorIs(t, g.ValidatePublicConfig(cfg), ErrInvalidConfiguration)
		require.ErrorIs(t, g.ApplyPublicConfig(cfg, RuntimeConfigMeta{Source: "binding", Revision: 102}), ErrInvalidConfiguration)
		require.Equal(t, "a", g.RuntimeStatus().AppliedDigest)
	}
	require.ErrorIs(t, g.ApplyPublicConfig(other, RuntimeConfigMeta{Source: "binding", Revision: 99}), ErrInvalidConfiguration)
	require.ErrorIs(t, g.ApplyPublicConfig(other, RuntimeConfigMeta{Source: "manual", Revision: 100}), ErrInvalidConfiguration)
	keys := map[string]ed25519.PublicKey{}
	for i := 1; i <= 6; i++ {
		keys[fmt.Sprintf("webhook.key.%d", i)] = testPublicKey(t, testPrivateKey())
		encoded, err := json.Marshal(keys)
		require.NoError(t, err)
		other.WebhookPublicKeysJSON = string(encoded)
		if i <= 5 {
			require.NoError(t, g.ValidatePublicConfig(other))
		} else {
			require.ErrorIs(t, g.ValidatePublicConfig(other), ErrInvalidConfiguration)
		}
	}
	// Manual configuration omitting UNIFIED_PAYMENT_PAYMENT_METHODS defaults to alipay + wechat_pay.
	manualDefault := base
	manualDefault.PaymentMethods = ""
	manualGateway := NewRuntime(&config.Config{UnifiedPayment: manualDefault}, RuntimeOptions{})
	require.True(t, manualGateway.PublicReady())
	require.Equal(t, []string{payment.TypeAlipay, payment.TypeWxpay}, manualGateway.SupportedTypes())

	base.BaseURL = "invalid"
	base.PaymentMethods = "unknown"
	g = NewRuntime(&config.Config{UnifiedPayment: base}, RuntimeOptions{})
	require.Equal(t, ReasonDeploymentConfigInvalid, g.RuntimeStatus().Reason)
	require.Equal(t, []string{payment.TypeAlipay, payment.TypeWxpay}, g.OwnedPaymentTypes())
	require.False(t, NewRuntime(nil, RuntimeOptions{}).Configured())
}

func TestUnifiedPaymentNotSentVersusUnconfirmed(t *testing.T) {
	var calls atomic.Int32
	client := &http.Client{Transport: vaultAgentRoundTripFunc(func(*http.Request) (*http.Response, error) { calls.Add(1); return nil, errors.New("response lost") })}
	ctx := context.Background()
	for _, available := range []bool{false, true} {
		g := NewRuntime(runtimeConfig(t), RuntimeOptions{HTTPClient: client, Loader: func(context.Context) (ed25519.PrivateKey, error) {
			if available {
				return testPrivateKey(), nil
			}
			return nil, errors.New("not loaded")
		}})
		summary := "test"
		_, refundErr := g.CreateUnifiedRefund(ctx, payment.UnifiedRefundRequest{PaymentOrderID: testPaymentOrderID, ProductRefundNo: testProductRefundNo, IdempotencyKey: "sub2:refund:attempt-000001", AmountFen: 1234, ReasonCode: "other", ReasonSummary: &summary})
		_, createErr := g.CreatePayment(ctx, payment.CreatePaymentRequest{OrderID: "sub2_20260902abcd1234", OrderType: "balance", PaymentType: payment.TypeAlipay, Amount: "12.34", Subject: "test", ReturnURL: g.ReturnURL(), ExpiresInSeconds: 600})
		if available {
			require.ErrorIs(t, refundErr, ErrRefundStateUnconfirmed)
			require.ErrorIs(t, createErr, ErrCreateStateUnconfirmed)
			require.Equal(t, int32(3), calls.Load(), "refund POST, payment POST and recovery GET")
		} else {
			require.ErrorIs(t, refundErr, ErrUnavailable)
			require.ErrorIs(t, createErr, ErrUnavailable)
			require.NotErrorIs(t, refundErr, ErrRefundStateUnconfirmed)
			require.NotErrorIs(t, createErr, ErrCreateStateUnconfirmed)
			require.Zero(t, calls.Load())
		}
	}
}

func TestUnifiedBindingBootstrapRequiresSignerButNoVerifier(t *testing.T) {
	app := runtimeConfig(t)
	var loads atomic.Int32
	g := NewRuntime(app, RuntimeOptions{DeferPublicConfig: true, Loader: func(context.Context) (ed25519.PrivateKey, error) {
		loads.Add(1)
		return nil, errors.New("sensitive details")
	}})
	for range 2 {
		_, err := g.SynchronizeIntegration(t.Context(), app.UnifiedPayment, app.UnifiedPayment.BaseURL, "", "binding.test.0001")
		require.ErrorIs(t, err, ErrUnavailable)
		require.NotContains(t, err.Error(), "sensitive")
	}
	require.Equal(t, int32(1), loads.Load())
	require.False(t, g.PublicReady())
}
