package handler

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/payment/unifiedpay"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type unifiedWebhookTestInbox struct {
	service.UnifiedWebhookInboxStore
	claims int
}

func (i *unifiedWebhookTestInbox) Claim(context.Context, service.UnifiedWebhookInboxRecord, time.Duration) (string, error) {
	i.claims++
	return service.UnifiedWebhookClaimDuplicate, nil
}

func TestUnifiedPaymentWebhookRuntimeHTTPStatus(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	key := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	const keyID = "webhook.key.sandbox"
	const id = "bbbbbbbb-dddd-4ddd-8ddd-000000000001"
	keys, err := json.Marshal(map[string]any{keyID: key.Public()})
	require.NoError(t, err)
	app := &config.Config{UnifiedPayment: config.UnifiedPaymentConfig{
		Enabled: true, BaseURL: "https://pay.example.test", Environment: "sandbox", PaymentMethods: "alipay",
		OrganizationID: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", ProductID: "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb",
		AppID: "app.sub2.sandbox", RequestKeyID: "request.key.sandbox", WebhookPublicKeysJSON: string(keys),
		ReturnURL: "https://example.test/payment/result", VaultAgentSocket: "/run/sub2api-payment-vault/public.sock",
		RequestPrivateKeyVaultRef: "vault://secret/data/test#key",
	}}
	ready := unifiedpay.NewRuntime(app, unifiedpay.RuntimeOptions{Clock: func() time.Time { return now }})
	cold := unifiedpay.NewRuntime(app, unifiedpay.RuntimeOptions{DeferPublicConfig: true})
	body, err := json.Marshal(unifiedpay.WebhookEvent{
		SchemaVersion: "payment-webhook.v1", EventID: id, EventType: unifiedpay.EventPaymentClosed, OccurredAt: now,
		Environment: unifiedpay.EnvironmentSandbox, OrganizationID: app.UnifiedPayment.OrganizationID, ProductID: app.UnifiedPayment.ProductID,
		ProductCode: "sub2", AppID: app.UnifiedPayment.AppID, Sequence: 1, OriginRequestID: "request.test.00001",
		Resource: unifiedpay.PaymentOrderResource{PaymentOrderID: "11111111-2222-4333-8444-555555555555",
			ProductOrderNo: "sub2_000001", OrderType: "balance", AmountFen: 100, Currency: "CNY", PaymentMethod: "alipay",
			Status: unifiedpay.StatusClosed, ChannelOutTradeNo: "channel_00001"},
	})
	require.NoError(t, err)
	for _, tc := range []struct {
		name string
		want int
	}{
		{"disabled", 503}, {"unavailable", 503}, {"oversize", 400}, {"bad content type", 400}, {"missing event", 400},
		{"bad base64 unknown", 400}, {"short signature", 400}, {"unknown", 503}, {"known bad signature", 400},
		{"stale forged", 400}, {"stale signed", 503}, {"future signed", 503}, {"bad json", 400}, {"wrong scope", 400},
		{"valid without private key", 200}, {"window boundary", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := ready
			payload := body
			ts := now.Unix()
			switch tc.name {
			case "disabled":
				g = nil
			case "unavailable":
				g = cold
			case "oversize":
				payload = make([]byte, maxUnifiedWebhookBodySize+1)
			case "bad json":
				payload = []byte("{")
			case "wrong scope":
				payload = bytes.ReplaceAll(body, []byte("app.sub2.sandbox"), []byte("app.other.sandbox"))
			case "stale signed", "stale forged":
				ts -= 301
			case "future signed":
				ts += 301
			case "window boundary":
				ts -= 300
			}
			inbox := &unifiedWebhookTestInbox{}
			svc := &service.PaymentService{}
			svc.SetUnifiedPayment(g, inbox)
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(payload))
			h := c.Request.Header
			h.Set("Content-Type", "application/json")
			h.Set(unifiedpay.HeaderWebhookEventID, id)
			h.Set(unifiedpay.HeaderWebhookKeyID, keyID)
			h.Set(unifiedpay.HeaderWebhookTimestamp, strconv.FormatInt(ts, 10))
			sig := ed25519.Sign(key, []byte(unifiedpay.WebhookSignaturePayload(keyID, ts, id, payload)))
			h.Set(unifiedpay.HeaderWebhookSignature, base64.StdEncoding.EncodeToString(sig))
			switch tc.name {
			case "missing event":
				h.Del(unifiedpay.HeaderWebhookEventID)
			case "bad content type":
				h.Set("Content-Type", "text/plain")
			case "unknown", "bad base64 unknown":
				h.Set(unifiedpay.HeaderWebhookKeyID, "unrecognized.key")
				if tc.name == "bad base64 unknown" {
					h.Set(unifiedpay.HeaderWebhookSignature, "@")
				}
			case "short signature":
				h.Set(unifiedpay.HeaderWebhookSignature, "QQ==")
			case "stale forged", "known bad signature":
				h.Set(unifiedpay.HeaderWebhookSignature, base64.StdEncoding.EncodeToString(make([]byte, 64)))
			}
			NewPaymentWebhookHandler(svc, nil).UnifiedPaymentWebhook(c)
			require.Equal(t, tc.want, w.Code)
			if tc.want == 200 {
				require.Equal(t, 1, inbox.claims)
			} else {
				require.Zero(t, inbox.claims)
			}
			require.False(t, ready.RuntimeStatus().RequestClientReady)
		})
	}
}
