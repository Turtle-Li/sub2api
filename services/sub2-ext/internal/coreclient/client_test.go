package coreclient

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/config"
	"github.com/Turtle-Li/sub2-ext/internal/hmacauth"
	"github.com/stretchr/testify/require"
)

func TestIntrospectSignsExactWireAndReloads(t *testing.T) {
	calls := make(chan *http.Request, 2)
	bodies := make(chan []byte, 2)
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		calls <- r.Clone(context.Background())
		bodies <- b
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"active":true,"role":"user","user_id":42,"session_id":"fixture","membership_level":3}`)
	}))
	defer endpoint.Close()
	path := filepath.Join(t.TempDir(), "outbound.json")
	client, err := New(config.Config{CoreBaseURL: endpoint.URL, OutboundFile: path})
	require.NoError(t, err)
	for _, key := range []string{strings.Repeat("a", 32), strings.Repeat("b", 32)} {
		require.NoError(t, os.WriteFile(path, []byte(`{"secret":"`+key+`"}`), 0600))
		data, err := client.Introspect(context.Background(), "decoded-token", "203.0.113.10", "test-ua")
		require.NoError(t, err)
		require.True(t, data.Active)
		require.EqualValues(t, 42, data.UserID)
		req, b := <-calls, <-bodies
		require.Equal(t, "/internal/v1/auth/introspect", req.RequestURI)
		require.JSONEq(t, `{"token":"decoded-token","client_ip":"203.0.113.10","user_agent":"test-ua"}`, string(b))
		h := req.Header
		require.Equal(t, config.OutboundService, h.Get(hmacauth.ServiceHeader))
		require.Equal(t, hmacauth.Signature(hmacauth.Canonical("POST", req.RequestURI, h.Get(hmacauth.TimestampHeader), h.Get(hmacauth.NonceHeader), config.OutboundService, "", b), key), h.Get(hmacauth.SignatureHeader))
	}
	require.NoError(t, os.WriteFile(path, []byte(`{}`), 0600))
	_, err = client.Introspect(context.Background(), "t", "ip", "ua")
	require.Error(t, err)
	require.Empty(t, calls)
}

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTimeoutTiersAndHTTPError(t *testing.T) {
	client, err := New(config.Config{CoreBaseURL: "http://localhost:9876", Outbound: config.Keys{Secret: strings.Repeat("a", 32)}})
	require.NoError(t, err)
	var got []time.Duration
	client.http.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		d, _ := r.Context().Deadline()
		got = append(got, time.Until(d))
		if r.URL.Path == "/internal/v1/grant" {
			require.Equal(t, "same-key", r.Header.Get("Idempotency-Key"))
		}
		return &http.Response{StatusCode: 429, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"error":{"code":"RATE_LIMIT"}}`))}, nil
	})
	ctx := context.Background()
	_, err = client.Introspect(ctx, "t", "ip", "ua")
	var httpErr *HTTPError
	require.ErrorAs(t, err, &httpErr)
	require.Equal(t, "RATE_LIMIT", httpErr.Code)
	status, raw, err := client.Grant(ctx, "/internal/v1/grant", "same-key", []byte(`{}`))
	require.NoError(t, err)
	require.Equal(t, 429, status)
	require.True(t, json.Valid(raw))
	_, _, err = client.Sync(ctx, "/internal/v1/sync", []byte(`{}`))
	require.NoError(t, err)
	require.Len(t, got, 3)
	for i, want := range []time.Duration{3 * time.Second, 8 * time.Second, 10 * time.Second} {
		require.LessOrEqual(t, got[i], want)
		require.Greater(t, got[i], want-time.Second)
	}
	_, _, err = client.Sync(ctx, "http://external.invalid/internal/v1/sync", nil)
	require.Error(t, err)
	_, _, err = client.Grant(ctx, "/internal/v1/grant", "", nil)
	require.Error(t, err)
}

func TestRewardsMethodsSignCoreWire(t *testing.T) {
	key := strings.Repeat("r", 32)
	client, err := New(config.Config{CoreBaseURL: "http://localhost:9876", Outbound: config.Keys{Secret: key}})
	require.NoError(t, err)
	ctx := context.Background()
	expires := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	const grantResponse = `{"items":[{"item_key":"checkin_daily","requested":2.5,"granted":0,"clipped":true,"bucket_key":"2026-W49","expires_at":"2026-12-14T00:00:00Z"}],"active_total":10,"reserved_total":1,"current_bucket_key":"2026-W49","current_bucket_expires_at":"2026-12-14T00:00:00Z"}`
	tests := []struct {
		method, uri, body, response, idem string
		timeout                           time.Duration
		call                              func(*testing.T)
	}{
		{"POST", "/internal/v1/wallet/bonus-credits/grant", `{"user_id":42,"cap_policy":"clip","max_balance":11,"items":[{"item_key":"checkin_daily","source_type":"checkin_daily","source_ref":"2026-12-04","amount":2.5,"bucket_key":"2026-W49","expires_at":"2026-12-14T00:00:00Z","description":"签到"}]}`, grantResponse, "checkin:42:2026-12-04", GrantTimeout, func(t *testing.T) {
			r, err := client.GrantBonusCredits(ctx, "checkin:42:2026-12-04", BonusGrantRequest{UserID: 42, CapPolicy: "clip", MaxBalance: 11, Items: []BonusGrantItem{{ItemKey: "checkin_daily", SourceType: "checkin_daily", SourceRef: "2026-12-04", Amount: 2.5, BucketKey: "2026-W49", ExpiresAt: expires, Description: "签到"}}})
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, r.HTTPStatus)
			require.Equal(t, grantResponse, string(r.Body))
		}},
		{"GET", "/internal/v1/wallet/bonus-credits/user/42?event_type=grant&page=2&page_size=30", "", `{"active_buckets":[],"total_remaining":1.5,"reserved_total":0,"ledger_items":[],"ledger_total":0,"page":2,"page_size":30,"retention_days":30}`, "", IntrospectTimeout, func(t *testing.T) {
			r, err := client.GetBonusCredits(ctx, 42, 2, 30, "grant")
			require.NoError(t, err)
			require.Equal(t, 1.5, r.TotalRemaining)
			require.NotNil(t, r.LedgerItems)
		}},
		{"POST", "/internal/v1/auth/verify-captcha", `{"client_ip":"203.0.113.8","tencent_randstr":"rand","tencent_ticket":"ticket","token":"proof"}`, `{"verified":true}`, "", IntrospectTimeout, func(t *testing.T) {
			require.NoError(t, client.VerifyCaptcha(ctx, CaptchaProof{Token: "proof", TencentTicket: "ticket", TencentRandstr: "rand"}, "203.0.113.8"))
		}},
		{"GET", "/internal/v1/auth/captcha-status", "", `{"enabled":true,"configured":true,"provider_configured":true,"active_provider":"turnstile","site_key":"site","turnstile_enabled":true}`, "", IntrospectTimeout, func(t *testing.T) {
			r, err := client.GetCaptchaStatus(ctx)
			require.NoError(t, err)
			require.True(t, r.Configured)
			require.Equal(t, "site", r.SiteKey)
		}},
		{"POST", "/internal/v1/users/lookup", `{"user_ids":[42,43]}`, `{"users":[{"id":42,"email":"user@example.invalid","username":"fixture","active":false}]}`, "", IntrospectTimeout, func(t *testing.T) {
			r, err := client.LookupUsers(ctx, []int64{42, 43})
			require.NoError(t, err)
			require.Equal(t, []RewardUser{{ID: 42, Email: "user@example.invalid", Username: "fixture"}}, r)
		}},
		{"PUT", "/internal/v1/rewards/policy-sync", `{"revision":3,"updated_at":"2026-12-14T00:00:00Z","timezone":"Asia/Shanghai","ledger_retention_days":30,"cards":{"enabled":true}}`, `{"revision":3}`, "", SyncTimeout, func(t *testing.T) {
			require.NoError(t, client.SyncRewardsPolicy(ctx, RewardsPolicySync{Revision: 3, UpdatedAt: expires, Timezone: "Asia/Shanghai", LedgerRetentionDays: 30, Cards: json.RawMessage(`{"enabled":true}`)}))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.uri, func(t *testing.T) {
			calls := 0
			client.http.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				b, err := io.ReadAll(r.Body)
				require.NoError(t, err)
				require.Equal(t, tt.method, r.Method)
				require.Equal(t, tt.uri, r.URL.RequestURI())
				if tt.body == "" {
					require.Empty(t, b)
				} else {
					require.JSONEq(t, tt.body, string(b))
				}
				h := r.Header
				require.Equal(t, tt.idem, h.Get("Idempotency-Key"))
				require.Equal(t, config.OutboundService, h.Get(hmacauth.ServiceHeader))
				require.Equal(t, hmacauth.Signature(hmacauth.Canonical(tt.method, tt.uri, h.Get(hmacauth.TimestampHeader), h.Get(hmacauth.NonceHeader), config.OutboundService, "", b), key), h.Get(hmacauth.SignatureHeader))
				d, ok := r.Context().Deadline()
				require.True(t, ok)
				remaining := time.Until(d)
				require.LessOrEqual(t, remaining, tt.timeout)
				require.Greater(t, remaining, tt.timeout-time.Second)
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tt.response))}, nil
			})
			tt.call(t)
			require.Equal(t, 1, calls)
		})
	}
}
