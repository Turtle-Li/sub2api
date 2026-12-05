package hmacauth

import (
	"bytes"
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/assertion"
	"github.com/Turtle-Li/sub2-ext/internal/config"
	"github.com/Turtle-Li/sub2-ext/internal/migrations"
	"github.com/Turtle-Li/sub2-ext/internal/testpg"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type claimCounter struct {
	attempts int
	store    MemNonceStore
}

func (c *claimCounter) Claim(ctx context.Context, service, nonce string, ttl time.Duration) (bool, error) {
	c.attempts++
	return c.store.Claim(ctx, service, nonce, ttl)
}

func fixture() *http.Request {
	r := httptest.NewRequest("POST", extGoldenURI, strings.NewReader(extGoldenBody))
	r.Header.Set(ServiceHeader, extGoldenService)
	r.Header.Set(TimestampHeader, extGoldenTime)
	r.Header.Set(NonceHeader, extGoldenNonce)
	r.Header.Set(SignatureHeader, extGoldenSig)
	r.Header.Set(ActorHeader, extGoldenActor)
	r.Header.Set(assertion.Header, extGoldenHeader)
	return r
}

func TestVerifierSequence(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		reason string
		edit   func(*http.Request, *Verifier, *Policy)
		claims int
	}{
		{"valid", 204, "", nil, 1},
		{"duplicate", 401, "format", func(r *http.Request, _ *Verifier, _ *Policy) { r.Header.Add(assertion.Header, extGoldenHeader) }, 0},
		{"stale-before-signature", 401, "timestamp", func(r *http.Request, _ *Verifier, _ *Policy) { r.Header.Set(TimestampHeader, "1799999939") }, 0},
		{"future-before-signature", 401, "timestamp", func(r *http.Request, _ *Verifier, _ *Policy) { r.Header.Set(TimestampHeader, "1800000061") }, 0},
		{"upper-boundary-accepted", 204, "", func(r *http.Request, _ *Verifier, _ *Policy) {
			ts := strconv.FormatInt(1800000060, 10)
			r.Header.Set(TimestampHeader, ts)
			r.Header.Set(SignatureHeader, Signature(Canonical(r.Method, r.RequestURI, ts, extGoldenNonce, extGoldenService, extGoldenActor, []byte(extGoldenBody)), extGoldenKey))
		}, 1},
		{"mismatch-before-assertion", 401, "signature", func(r *http.Request, _ *Verifier, _ *Policy) {
			r.Header.Set(SignatureHeader, "v1="+strings.Repeat("0", 64))
			r.Header.Set(assertion.Header, "aaaa")
		}, 0},
		{"digest-mismatch-before-scope", 401, "assertion_binding", func(r *http.Request, _ *Verifier, p *Policy) {
			r.Header.Set(assertion.Header, "aaaa")
			p.Scope = "none:none"
		}, 0},
		{"json-invalid-after-digest", 401, "assertion_payload", func(r *http.Request, _ *Verifier, _ *Policy) {
			value := base64.RawURLEncoding.EncodeToString([]byte(`{"v":1}`))
			actor := assertion.Binding(value)
			r.Header.Set(assertion.Header, value)
			r.Header.Set(ActorHeader, actor)
			r.Header.Set(SignatureHeader, Signature(Canonical(r.Method, r.RequestURI, extGoldenTime, extGoldenNonce, extGoldenService, actor, []byte(extGoldenBody)), extGoldenKey))
		}, 0},
		{"missing-assertion", 401, "assertion_binding", func(r *http.Request, _ *Verifier, _ *Policy) { r.Header.Del(assertion.Header) }, 0},
		{"scope-denied", 403, "scope", func(_ *http.Request, _ *Verifier, p *Policy) { p.Scope = "none:none" }, 0},
		{"service-denied-even-with-scope", 403, "scope", func(_ *http.Request, _ *Verifier, p *Policy) { p.Service = config.WebhookService }, 0},
		{"no-nonce-store", 503, "nonce_store", func(_ *http.Request, v *Verifier, _ *Policy) { v.Nonces = nil }, 0},
		{"rotated-previous", 204, "", func(_ *http.Request, v *Verifier, _ *Policy) {
			v.Credentials = func() (map[string]config.Credential, error) {
				return map[string]config.Credential{extGoldenService: {Keys: config.Keys{Secret: strings.Repeat("a", 32), PreviousSecret: extGoldenKey}, Scopes: []string{"echo:proxy"}}}, nil
			}
		}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &claimCounter{}
			clock := func() time.Time { return time.Unix(1800000000, 0) }
			v := Verifier{Credentials: func() (map[string]config.Credential, error) {
				return map[string]config.Credential{extGoldenService: {Keys: config.Keys{Secret: extGoldenKey}, Scopes: []string{"echo:proxy"}}}, nil
			}, Nonces: store, Window: time.Minute, TTL: 2 * time.Minute, Now: clock}
			p := Policy{Service: extGoldenService, Scope: "echo:proxy", RequireAssertion: true}
			req := fixture()
			if tc.edit != nil {
				tc.edit(req, &v, &p)
			}
			r := gin.New()
			r.POST("/api/v1/ext-echo/user", v.Authenticate(p), func(c *gin.Context) {
				a, ok := assertion.Get(c)
				require.True(t, ok)
				require.EqualValues(t, 42, a.UserID)
				c.Status(204)
			})
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			require.Equal(t, tc.status, w.Code, w.Body.String())
			require.Equal(t, tc.reason, w.Header().Get(RejectedHeader))
			require.Equal(t, tc.claims, store.attempts)
			if tc.name == "valid" {
				w = httptest.NewRecorder()
				r.ServeHTTP(w, fixture())
				require.Equal(t, 401, w.Code)
				require.Equal(t, "replay", w.Header().Get(RejectedHeader))
			}
		})
	}
}

func TestVerifierRequestBodyBoundary(t *testing.T) {
	const path = "/ext-internal/v1/fixture"
	now := time.Unix(1800000000, 0)
	store := &claimCounter{}
	v := Verifier{Credentials: func() (map[string]config.Credential, error) {
		return map[string]config.Credential{config.WebhookService: {Keys: config.Keys{Secret: extGoldenKey}, Scopes: []string{"fixture:write"}}}, nil
	}, Nonces: store, Window: time.Minute, TTL: 2 * time.Minute, Now: func() time.Time { return now }}
	r := gin.New()
	r.POST(path, v.Authenticate(Policy{Service: config.WebhookService, Scope: "fixture:write", ForbidActor: true}), func(c *gin.Context) {
		body, err := c.GetRawData()
		require.NoError(t, err)
		require.Len(t, body, (1<<20)-1)
		c.Status(204)
	})
	for _, tc := range []struct{ size, status int }{{(1 << 20) - 1, 204}, {1 << 20, 413}} {
		body := bytes.Repeat([]byte("a"), tc.size)
		req := httptest.NewRequest("POST", path, bytes.NewReader(body))
		if tc.status == http.StatusRequestEntityTooLarge {
			require.Error(t, Sign(req, body, config.WebhookService, "", "", extGoldenKey, now))
			require.NoError(t, Sign(req, nil, config.WebhookService, "", "", extGoldenKey, now))
			wire := Canonical(req.Method, path, req.Header.Get(TimestampHeader), req.Header.Get(NonceHeader), config.WebhookService, "", body)
			req.Header.Set(SignatureHeader, Signature(wire, extGoldenKey))
		} else {
			require.NoError(t, Sign(req, body, config.WebhookService, "", "", extGoldenKey, now))
		}
		res := httptest.NewRecorder()
		r.ServeHTTP(res, req)
		require.Equal(t, tc.status, res.Code)
	}
	require.Equal(t, 1, store.attempts)
}

func TestMemNonceStore(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	store := &MemNonceStore{Now: func() time.Time { return now }}
	test := func(service string, want bool) {
		t.Helper()
		ok, err := store.Claim(ctx, service, "nonce", time.Second)
		require.NoError(t, err)
		require.Equal(t, want, ok)
	}
	test("service-a", true)
	test("service-a", false)
	test("service-b", true)
	now = now.Add(time.Second)
	test("service-a", true)
	_, err := store.Claim(ctx, "service-a", "nonce", 0)
	require.Error(t, err)
}

func TestPGNonceStoreRestartAndCleanup(t *testing.T) {
	ctx := context.Background()
	pool := testpg.Open(t)
	require.NoError(t, migrations.Apply(ctx, pool))
	initial := PGNonceStore{Pool: pool}
	service, nonce := "core-bridge", "phase1a_pg_nonce"
	ok, err := initial.Claim(ctx, service, nonce, time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	restarted := PGNonceStore{Pool: pool}
	ok, err = restarted.Claim(ctx, service, nonce, time.Minute)
	require.NoError(t, err)
	require.False(t, ok)
	ok, err = restarted.Claim(ctx, "core-webhook", nonce, time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	_, err = pool.Exec(ctx, `UPDATE ext_internal_nonces SET expires_at=now()-interval '1 second' WHERE service=$1`, service)
	require.NoError(t, err)
	ok, err = restarted.Claim(ctx, service, nonce, time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	_, err = pool.Exec(ctx, `UPDATE ext_internal_nonces SET expires_at=now()-interval '1 second'`)
	require.NoError(t, err)
	n, err := restarted.Clean(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 2, n)
}
