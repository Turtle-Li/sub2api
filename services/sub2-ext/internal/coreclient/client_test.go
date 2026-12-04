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
