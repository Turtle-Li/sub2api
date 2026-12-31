package service

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/Wei-Shaw/sub2api/internal/payment/unifiedpay"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/runtimegate"
	"github.com/stretchr/testify/require"
)

func testUnifiedRuntime(t *testing.T, live, available bool, sent *atomic.Int32) *unifiedpay.Gateway {
	return testUnifiedRuntimeWithClock(t, live, available, sent, nil)
}

func testUnifiedRuntimeWithClock(t *testing.T, live, available bool, sent *atomic.Int32, onSign func(*unifiedpay.Gateway)) *unifiedpay.Gateway {
	t.Helper()
	s, _, _ := bindingServiceFixture(t)
	raw := &s.cfg.UnifiedPayment
	raw.Enabled = true
	raw.OrganizationID = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	raw.ProductID = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	if live {
		raw.Environment, raw.OrganizationID, raw.ProductID = ownerTestEnvironment, ownerTestOrganizationID, ownerTestProductID
		raw.AppID, raw.RequestKeyID, raw.ReturnURL = ownerTestAppID, ownerTestRequestKeyID, ownerTestReturnURL
	}
	var g *unifiedpay.Gateway
	var clockCalls atomic.Int32
	g = unifiedpay.NewRuntime(s.cfg, unifiedpay.RuntimeOptions{
		Clock: func() time.Time {
			if onSign != nil && clockCalls.Add(1) >= 2 && g != nil {
				onSign(g)
			}
			return time.Now()
		},
		Loader: func(context.Context) (ed25519.PrivateKey, error) {
			if !available {
				return nil, errors.New("agent down")
			}
			return ed25519.NewKeyFromSeed(make([]byte, 32)), nil
		},
		HTTPClient: &http.Client{Transport: unifiedTestRoundTrip(func(*http.Request) (*http.Response, error) {
			sent.Add(1)
			return nil, errors.New("lost transport")
		})},
	})
	require.True(t, g.PublicReady())
	return g
}

func assertUnifiedUnavailable(t *testing.T, err error, admin bool) {
	t.Helper()
	require.ErrorIs(t, err, ErrUnifiedPaymentUnavailable)
	code, status := infraerrors.ToHTTP(err)
	require.Equal(t, 503, code)
	require.Equal(t, "UNIFIED_PAYMENT_UNAVAILABLE", status.Reason)
	if admin {
		require.NotEmpty(t, status.Metadata["reason"])
	} else {
		require.Empty(t, status.Metadata)
	}
}

func countUnifiedRefundAction(t *testing.T, svc *PaymentService, orderID int64, action string) int {
	t.Helper()
	var n int
	require.NoError(t, scanTeamPaymentRow(t.Context(), svc.entClient, &n, "SELECT COUNT(*) FROM unified_payment_refund_events WHERE order_id=$1 AND action=$2", orderID, action))
	return n
}

func TestUnifiedRefundUnavailableBeforeReserveAndAdvanceNotSent(t *testing.T) {
	ctx := t.Context()
	svc, order, plan := newUnifiedRefundFixture(t, newUnifiedRefundSQLiteClient(t), payment.TypeWxpay)
	var sent atomic.Int32
	svc.SetUnifiedPayment(testUnifiedRuntime(t, false, false, &sent), nil)
	_, err := svc.ExecuteRefund(ctx, plan)
	assertUnifiedUnavailable(t, err, true)
	assertUnifiedRefundBalance(t, svc, order, OrderStatusCompleted, 10)
	_, err = loadUnifiedRefundAttempt(ctx, svc.entClient, order.ID, "")
	require.ErrorIs(t, err, sql.ErrNoRows)

	svc.SetUnifiedPayment(newUnifiedServiceTestGateway(t, "https://pay.example.test"), nil)
	attempt, err := svc.reserveUnifiedRefundAttempt(ctx, plan)
	require.NoError(t, err)
	svc.SetUnifiedPayment(testUnifiedRuntime(t, false, false, &sent), nil)
	for _, id := range []string{"", "cccccccc-cccc-4ccc-8ccc-cccccccccccc"} {
		if id != "" {
			attempt.RefundRequestID = id
			attempt.ChannelOutRefundNo = "sandbox_sub2_refund_001"
			require.NoError(t, saveUnifiedRefundAttempt(ctx, svc.entClient, attempt))
		}
		before, err := loadUnifiedRefundAttempt(ctx, svc.entClient, order.ID, "")
		require.NoError(t, err)
		for range 3 {
			_, err = svc.advanceUnifiedRefund(ctx, before)
			assertUnifiedUnavailable(t, err, true)
		}
		after, err := loadUnifiedRefundAttempt(ctx, svc.entClient, order.ID, "")
		require.NoError(t, err)
		require.Equal(t, before, after)
		assertUnifiedRefundBalance(t, svc, order, OrderStatusRefundPending, 10)
	}
	require.Equal(t, 1, countUnifiedRefundAction(t, svc, order.ID, "UNIFIED_REFUND_NOT_SENT"))
	require.Zero(t, countUnifiedRefundAction(t, svc, order.ID, "UNIFIED_REFUND_UNCONFIRMED"))
	require.Zero(t, sent.Load())
	svc.SetUnifiedPayment(testUnifiedRuntime(t, false, true, &sent), nil)
	result, err := svc.advanceUnifiedRefund(ctx, attempt)
	require.NoError(t, err)
	require.False(t, result.Success)
	require.Equal(t, int32(1), sent.Load())
	require.Equal(t, 1, countUnifiedRefundAction(t, svc, order.ID, "UNIFIED_REFUND_UNCONFIRMED"))
}

func TestUnifiedRefundRecoveryNotSent(t *testing.T) {
	runtimegate.SetProcessActive(true)
	ctx := t.Context()
	svc, order, plan := newUnifiedRefundFixture(t, newUnifiedRefundSQLiteClient(t), payment.TypeWxpay)
	a, err := svc.reserveUnifiedRefundAttempt(ctx, plan)
	require.NoError(t, err)
	a.RefundRequestID = "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
	a.ChannelOutRefundNo = "sandbox_sub2_refund_001"
	a.ProviderStatus = unifiedRefundBalanceInsufficientProviderStatus
	a.FailureCode = unifiedRefundProviderRejectedFailureCode
	ts := time.Now().UTC().Truncate(time.Second)
	a.ProviderUpdatedAt = &ts
	a.NeedsManualReview = true
	a.EntitlementReserved = true
	require.NoError(t, saveUnifiedRefundAttempt(ctx, svc.entClient, a))
	before, err := loadUnifiedRefundAttempt(ctx, svc.entClient, order.ID, "")
	require.NoError(t, err)
	var sent atomic.Int32
	for _, op := range []string{"UNIFIED_REFUND_RETRY", "UNIFIED_REFUND_EXTERNAL_CONFIRMATION"} {
		invoke := func() error {
			if op == "UNIFIED_REFUND_RETRY" {
				_, err := svc.ResumeUnifiedRefund(ctx, order.ID, 71)
				return err
			}
			_, err := svc.ConfirmExternalUnifiedRefund(ctx, order.ID, 71, ExternalRefundConfirmationInput{MethodCode: "wechat_transfer", ExternalReference: "wx-transfer-20260916-1", RefundedAt: time.Now().UTC().Add(-time.Minute), EvidenceDetail: "verified transfer"})
			return err
		}
		svc.SetUnifiedPayment(testUnifiedRuntime(t, false, false, &sent), nil)
		assertUnifiedUnavailable(t, invoke(), true)
		require.Zero(t, countUnifiedRefundAction(t, svc, order.ID, op+"_REQUESTED"))
		// Simulate losing the signer right after preflight + REQUESTED audit,
		// immediately before signing the outgoing request.
		for range 2 {
			svc.SetUnifiedPayment(testUnifiedRuntimeWithClock(t, false, true, &sent, func(g *unifiedpay.Gateway) { g.Close() }), nil)
			assertUnifiedUnavailable(t, invoke(), true)
		}
		require.Equal(t, 1, countUnifiedRefundAction(t, svc, order.ID, op+"_NOT_SENT"))
		require.Zero(t, countUnifiedRefundAction(t, svc, order.ID, op+"_UNCONFIRMED"))
		after, err := loadUnifiedRefundAttempt(ctx, svc.entClient, order.ID, "")
		require.NoError(t, err)
		require.Equal(t, before, after)
	}
	require.Zero(t, sent.Load())
}

func TestUnifiedRoutingDegradedOwnershipAndLegacyOverride(t *testing.T) {
	var sent atomic.Int32
	balancer := &unifiedRoutingRecordingBalancer{}
	repo := &paymentConfigSettingRepoStub{values: map[string]string{SettingPaymentVisibleMethodAlipayEnabled: "false"}}
	svc := &PaymentService{configService: &PaymentConfigService{settingRepo: repo}, loadBalancer: balancer}
	svc.SetUnifiedPayment(testUnifiedRuntime(t, false, false, &sent), nil)
	req := CreateOrderRequest{PaymentType: payment.TypeAlipay}
	ctx := t.Context()
	for _, source := range []string{"", VisibleMethodSourceUnifiedAlipay} {
		repo.values[SettingPaymentVisibleMethodAlipaySource] = source
		cfg := &PaymentConfig{Enabled: true}
		require.NoError(t, svc.ApplyUnifiedPaymentPresentation(ctx, cfg, nil))
		require.Contains(t, cfg.EnabledTypes, payment.TypeAlipay)
		sel, err := svc.selectCreateOrderInstance(ctx, req, cfg, 1)
		require.Nil(t, sel)
		assertUnifiedUnavailable(t, err, false)
		require.Empty(t, balancer.providerKey)
	}
	delete(repo.values, SettingPaymentVisibleMethodAlipaySource)
	legacy := &dbent.PaymentProviderInstance{ProviderKey: payment.TypeEasyPay, SupportedTypes: payment.TypeAlipay, Enabled: true}
	filtered := svc.configService.pcApplyEnabledVisibleMethodInstances(ctx, map[string][]*dbent.PaymentProviderInstance{payment.TypeAlipay: {legacy}}, []*dbent.PaymentProviderInstance{legacy})
	require.Empty(t, filtered[payment.TypeAlipay], "automatic routing must not inherit a legacy instance's currency or limits")
	repo.values[SettingPaymentVisibleMethodAlipaySource] = VisibleMethodSourceEasyPayAlipay
	sel, err := svc.selectCreateOrderInstance(ctx, req, &PaymentConfig{}, 1)
	require.NoError(t, err)
	require.Equal(t, payment.TypeEasyPay, sel.ProviderKey)
	delete(repo.values, SettingPaymentVisibleMethodAlipaySource)
	svc.SetUnifiedPayment(testUnifiedRuntime(t, false, true, &sent), nil)
	sel, err = svc.selectCreateOrderInstance(ctx, req, &PaymentConfig{}, 1)
	require.NoError(t, err)
	require.Equal(t, payment.TypeUnifiedPay, sel.ProviderKey)
	require.Zero(t, sent.Load())
}
